package jobs

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
	"github.com/MohammedMogeab/NetlinkBackend/internal/sms"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The job that turns a sold voucher into a message.
//
// Without it, Distribute writes rows at 'queued' and nothing moves them: every
// customer who pays a supplier gets nothing, and both the supplier and the
// customer are telling the truth when they disagree about it.
//
// So what is checked here is mostly what happens when a send goes wrong, since
// that is the case that decides whether the rest of the batch is delivered.

// ─── Fakes ───────────────────────────────────────────────────────────────

type fakeQueue struct {
	mu      sync.Mutex
	pending []store.PendingSend

	sent   []uuid.UUID
	failed map[uuid.UUID]string

	readErr error
	markErr error
}

func newFakeQueue(pending ...store.PendingSend) *fakeQueue {
	return &fakeQueue{pending: pending, failed: map[uuid.UUID]string{}}
}

func (f *fakeQueue) PendingSends(_ context.Context, limit int) ([]store.PendingSend, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.pending) > limit {
		return f.pending[:limit], nil
	}
	return f.pending, nil
}

func (f *fakeQueue) MarkSent(_ context.Context, id uuid.UUID, _ time.Time) error {
	if f.markErr != nil {
		return f.markErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, id)
	return nil
}

func (f *fakeQueue) MarkFailed(_ context.Context, id uuid.UUID, reason string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failed[id] = reason
	return nil
}

type fakeSMS struct {
	mu   sync.Mutex
	sent []string // "phone|code|ref"

	// errFor returns the error to give for a phone number, or nil to succeed.
	errFor func(phone string) error
}

func (f *fakeSMS) SendVoucher(_ context.Context, phone, code, ref string) error {
	if f.errFor != nil {
		if err := f.errFor(phone); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, phone+"|"+code+"|"+ref)
	return nil
}

func voucher(phone, code, channel string) store.PendingSend {
	id, err := uuid.NewV7()
	if err != nil {
		panic(err)
	}
	return store.PendingSend{
		ID: id, Phone: phone, Code: code, Channel: channel,
		PackageName: map[string]string{"en": "5 GB"}, Locale: "ar",
	}
}

func checksFor(q VoucherQueue, s VoucherSender) Checks {
	return Checks{Log: quiet(), M: metrics.NewRegistry(), Vouchers: q, Sender: s}
}

// ─── The happy path ──────────────────────────────────────────────────────

func TestEveryQueuedVoucherIsSentAndMarkedSent(t *testing.T) {
	q := newFakeQueue(
		voucher("+967771111111", "NLAAA11111", "sms"),
		voucher("+967772222222", "NLBBB22222", "sms"),
	)
	s := &fakeSMS{}

	if err := checksFor(q, s).SendVouchers(context.Background(), nil); err != nil {
		t.Fatalf("SendVouchers: %v", err)
	}

	if len(s.sent) != 2 {
		t.Fatalf("%d messages sent, want 2", len(s.sent))
	}
	if len(q.sent) != 2 {
		t.Errorf("%d marked sent, want 2", len(q.sent))
	}
	if len(q.failed) != 0 {
		t.Errorf("%v marked failed, want none", q.failed)
	}

	// The reference is the distribution id, which is what makes a retry
	// traceable to the same sale.
	want := q.pending[0].Phone + "|" + q.pending[0].Code + "|" + q.pending[0].ID.String()
	if s.sent[0] != want {
		t.Errorf("first send = %q, want %q", s.sent[0], want)
	}
}

// ─── The one that matters ────────────────────────────────────────────────

// One bad number must not stop the rest of the batch.
//
// If the job returned an error on the first failure, the worker would retry it,
// re-read the same queue, fail on the same number again, and every good message
// behind it would wait for ever.
func TestOneBadNumberDoesNotStopTheRestOfTheBatch(t *testing.T) {
	q := newFakeQueue(
		voucher("+967771111111", "NLAAA11111", "sms"),
		voucher("+967779999999", "NLBAD99999", "sms"), // this one fails
		voucher("+967772222222", "NLBBB22222", "sms"),
	)
	s := &fakeSMS{errFor: func(phone string) error {
		if phone == "+967779999999" {
			return fmt.Errorf("%w: that number is not reachable", sms.ErrRejected)
		}
		return nil
	}}

	if err := checksFor(q, s).SendVouchers(context.Background(), nil); err != nil {
		t.Fatalf("SendVouchers returned %v; one bad recipient must not fail "+
			"the job, or the worker retries the same number for ever and "+
			"everything behind it waits", err)
	}

	if len(s.sent) != 2 {
		t.Errorf("%d messages sent, want 2 (the two good ones)", len(s.sent))
	}
	if len(q.sent) != 2 {
		t.Errorf("%d marked sent, want 2", len(q.sent))
	}

	bad := q.pending[1].ID
	if reason, ok := q.failed[bad]; !ok {
		t.Error("the failing voucher was not marked failed; it would stay " +
			"queued and be retried for ever")
	} else if reason != "number_rejected" {
		t.Errorf("reason = %q, want number_rejected — the supplier's next move "+
			"depends on telling a bad number from a dead gateway", reason)
	}
}

// The reason has to distinguish what the supplier should do next.
func TestTheFailureReasonSaysWhatWentWrong(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%w: bad number", sms.ErrRejected), "number_rejected"},
		{fmt.Errorf("%w", sms.ErrGatewayAuth), "gateway_unauthorised"},
		{fmt.Errorf("%w", sms.ErrNoHeartbeat), "gateway_offline"},
		{errors.New("something else entirely"), "send_failed"},
	} {
		v := voucher("+967771111111", "NLAAA11111", "sms")
		q := newFakeQueue(v)
		s := &fakeSMS{errFor: func(string) error { return tc.err }}

		if err := checksFor(q, s).SendVouchers(context.Background(), nil); err != nil {
			t.Fatalf("SendVouchers: %v", err)
		}
		if got := q.failed[v.ID]; got != tc.want {
			t.Errorf("%v → %q, want %q", tc.err, got, tc.want)
		}
	}
}

// ─── Things that cannot be sent at all ───────────────────────────────────

// WhatsApp is in the schema's channel CHECK and there is no integration.
//
// Marked failed rather than left queued, because a row that sits at 'queued'
// for ever looks to the supplier like it is about to go out.
func TestAWhatsappVoucherIsFailedRatherThanLeftQueuedForEver(t *testing.T) {
	v := voucher("+967771111111", "NLAAA11111", "whatsapp")
	q := newFakeQueue(v)
	s := &fakeSMS{}

	if err := checksFor(q, s).SendVouchers(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if len(s.sent) != 0 {
		t.Error("a whatsapp voucher was sent over SMS")
	}
	if got := q.failed[v.ID]; got != "channel_unavailable" {
		t.Errorf("reason = %q, want channel_unavailable", got)
	}
}

// A card with no readable code has nothing to send.
//
// Either the encrypted code could not be opened or the card predates migration
// 0008. A message reading "your code is " would be worse than none.
func TestAVoucherWithNoCodeIsFailedAndNotSent(t *testing.T) {
	v := voucher("+967771111111", "", "sms")
	q := newFakeQueue(v)
	s := &fakeSMS{}

	if err := checksFor(q, s).SendVouchers(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if len(s.sent) != 0 {
		t.Errorf("a voucher with no code was sent anyway: %v", s.sent)
	}
	if got := q.failed[v.ID]; got != "code_unavailable" {
		t.Errorf("reason = %q, want code_unavailable", got)
	}
}

// ─── Failures that are the job's own ─────────────────────────────────────

// Not being able to read the queue IS a job failure, so the worker retries it.
//
// The distinction from a bad recipient: nothing can be delivered and there is
// nothing to record against any row, so there is no progress to preserve.
func TestNotBeingAbleToReadTheQueueFailsTheJob(t *testing.T) {
	q := newFakeQueue()
	q.readErr = errors.New("database is down")

	if err := checksFor(q, &fakeSMS{}).SendVouchers(context.Background(), nil); err == nil {
		t.Error("a queue that cannot be read returned no error; the worker " +
			"would treat it as a successful empty run")
	}
}

// A send that worked and a MarkSent that did not must not fail the job.
//
// The message is already gone. Failing here would retry the whole batch and
// resend everything that had already succeeded. The row stays queued and is
// sent again, which is the right way round for this to be wrong: a customer
// getting their code twice beats marking it sent before it was.
func TestASendThatCouldNotBeRecordedDoesNotFailTheJob(t *testing.T) {
	q := newFakeQueue(voucher("+967771111111", "NLAAA11111", "sms"))
	q.markErr = errors.New("database went away")
	s := &fakeSMS{}

	if err := checksFor(q, s).SendVouchers(context.Background(), nil); err != nil {
		t.Errorf("SendVouchers returned %v; the message was already sent and "+
			"retrying the batch would send it again", err)
	}
	if len(s.sent) != 1 {
		t.Errorf("%d sent, want 1", len(s.sent))
	}
}

func TestAnEmptyQueueIsNotAnError(t *testing.T) {
	q := newFakeQueue()
	s := &fakeSMS{}

	if err := checksFor(q, s).SendVouchers(context.Background(), nil); err != nil {
		t.Errorf("an empty queue returned %v", err)
	}
	if len(s.sent) != 0 {
		t.Error("something was sent from an empty queue")
	}
}

// ─── Wiring ──────────────────────────────────────────────────────────────

// Without both halves the kind must not be registered.
//
// The worker claims whatever is in the queue, so a kind with no handler fails
// every minute for ever and buries every real failure in the log. Worse here:
// the handler would nil-panic.
func TestVoucherSendIsNotRegisteredWithoutASender(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    Checks
	}{
		{"neither", Checks{Log: quiet(), M: metrics.NewRegistry()}},
		{"queue but no sender", Checks{Log: quiet(), M: metrics.NewRegistry(),
			Vouchers: newFakeQueue()}},
		{"sender but no queue", Checks{Log: quiet(), M: metrics.NewRegistry(),
			Sender: &fakeSMS{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := New(nil, quiet(), metrics.NewRegistry(), Config{})
			tc.c.Register(w)

			if _, ok := w.handlers[KindVoucherSend]; ok {
				t.Error("voucher.send was registered with no way to send; " +
					"the handler would nil-panic on the first job")
			}
		})
	}

	// And with both, it is.
	w := New(nil, quiet(), metrics.NewRegistry(), Config{})
	checksFor(newFakeQueue(), &fakeSMS{}).Register(w)
	if _, ok := w.handlers[KindVoucherSend]; !ok {
		t.Error("voucher.send was not registered even with both halves present")
	}
}

// The batch is bounded, because the gateway is one phone and the bound is how
// long the job holds its lock.
func TestOnlyOneBatchIsAttemptedPerRun(t *testing.T) {
	var many []store.PendingSend
	for i := 0; i < voucherBatch*3; i++ {
		many = append(many, voucher(fmt.Sprintf("+96777%06d", i), "NLAAA11111", "sms"))
	}

	q := newFakeQueue(many...)
	s := &fakeSMS{}

	if err := checksFor(q, s).SendVouchers(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(s.sent) != voucherBatch {
		t.Errorf("%d sent in one run, want %d — the gateway is a single "+
			"handset and this bound is how long the job holds its lock",
			len(s.sent), voucherBatch)
	}
}
