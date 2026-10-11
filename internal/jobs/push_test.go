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
	"github.com/MohammedMogeab/NetlinkBackend/internal/push"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// Tapping a closed phone on the shoulder.
//
// The bell is the record and already works. This is the part that reaches
// somebody who is not looking at the app, which is most of the value of "your
// data is nearly finished" — that warning is only useful BEFORE they are cut
// off.
//
// What is worth testing is not "does it send". It is what happens when a send
// goes wrong, because every one of those failures is silent: a push that never
// arrives looks exactly like a push nobody sent.

// ─── Fakes ───────────────────────────────────────────────────────────────

type fakePushQueue struct {
	mu      sync.Mutex
	pending []store.Pushable

	marked  map[uuid.UUID]string
	retired []string

	readErr error
	markErr error
}

func newPushQueue(p ...store.Pushable) *fakePushQueue {
	return &fakePushQueue{pending: p, marked: map[uuid.UUID]string{}}
}

func (f *fakePushQueue) PendingPushes(_ context.Context, _ string, limit int) ([]store.Pushable, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	if len(f.pending) > limit {
		return f.pending[:limit], nil
	}
	return f.pending, nil
}

func (f *fakePushQueue) MarkPushed(_ context.Context, id uuid.UUID, _ time.Time, reason string) error {
	if f.markErr != nil {
		return f.markErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.marked[id] = reason
	return nil
}

func (f *fakePushQueue) RetirePushToken(_ context.Context, token string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retired = append(f.retired, token)
	return nil
}

type fakePusher struct {
	mu   sync.Mutex
	sent []push.Message

	// reply decides the receipt for a token, or nil for accepted.
	reply func(token string) *push.Receipt
	err   error
}

func (f *fakePusher) Send(_ context.Context, msgs []push.Message) ([]push.Receipt, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.mu.Lock()
	f.sent = append(f.sent, msgs...)
	f.mu.Unlock()

	out := make([]push.Receipt, 0, len(msgs))
	for _, m := range msgs {
		if f.reply != nil {
			if r := f.reply(m.To); r != nil {
				out = append(out, *r)
				continue
			}
		}
		out = append(out, push.Receipt{OK: true})
	}
	return out, nil
}

func pushable(tokens ...string) store.Pushable {
	id, err := uuid.NewV7()
	if err != nil {
		panic(err)
	}
	return store.Pushable{
		ID: id, UserID: uuid.New(),
		Title: "You are nearly out of data", Body: "Top up before it runs out.",
		DeepLink: "netlink://cards/abc", Tokens: tokens,
	}
}

func pushChecks(q PushQueue, p Pusher) Checks {
	return Checks{Log: quiet(), M: metrics.NewRegistry(), Pushes: q, Push: p}
}

// ─── The happy path ──────────────────────────────────────────────────────

func TestEveryQueuedNotificationIsPushedAndMarked(t *testing.T) {
	q := newPushQueue(pushable("ExponentPushToken[a]"), pushable("ExponentPushToken[b]"))
	p := &fakePusher{}

	if err := pushChecks(q, p).PushNotifications(context.Background(), nil); err != nil {
		t.Fatalf("PushNotifications: %v", err)
	}

	if len(p.sent) != 2 {
		t.Fatalf("%d messages sent, want 2", len(p.sent))
	}
	if len(q.marked) != 2 {
		t.Errorf("%d marked, want 2", len(q.marked))
	}
	for id, reason := range q.marked {
		if reason != "" {
			t.Errorf("%s marked with reason %q, want none", id, reason)
		}
	}
}

// The deep link rides along, or a tap has nowhere to go.
func TestThePushCarriesWhereToGo(t *testing.T) {
	q := newPushQueue(pushable("ExponentPushToken[a]"))
	p := &fakePusher{}

	if err := pushChecks(q, p).PushNotifications(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if got := p.sent[0].Data["deepLink"]; got != "netlink://cards/abc" {
		t.Errorf("deepLink = %q, want the card link", got)
	}
	if p.sent[0].Data["id"] == "" {
		t.Error("the notification id is missing; the bell and the banner " +
			"cannot be matched up without it")
	}
}

// One customer, two phones, two messages — and one notification.
func TestACustomerWithTwoPhonesGetsItOnBoth(t *testing.T) {
	n := pushable("ExponentPushToken[phone]", "ExponentPushToken[tablet]")
	q := newPushQueue(n)
	p := &fakePusher{}

	if err := pushChecks(q, p).PushNotifications(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if len(p.sent) != 2 {
		t.Errorf("%d messages, want 2 — one per device", len(p.sent))
	}
	if len(q.marked) != 1 {
		t.Errorf("%d notifications marked, want 1", len(q.marked))
	}
}

// ─── The queue must drain ────────────────────────────────────────────────

/**
 * A notification nobody can receive still leaves the queue.
 *
 * A customer who has never installed the app still gets notification ROWS —
 * the bell is right for them the day they install it. If those stayed
 * unpushed they would be re-read on every run for ever, and the queue would
 * grow by every notification for every customer without a phone attached.
 */
func TestANotificationWithNoDeviceIsClosedWithAReason(t *testing.T) {
	n := pushable() // no tokens
	q := newPushQueue(n)
	p := &fakePusher{}

	if err := pushChecks(q, p).PushNotifications(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if len(p.sent) != 0 {
		t.Error("something was sent to a customer with no device")
	}
	if got := q.marked[n.ID]; got != "no_registered_device" {
		t.Errorf("reason = %q, want no_registered_device — otherwise this row "+
			"is read again on every run for ever", got)
	}
}

// ─── Dead tokens ─────────────────────────────────────────────────────────

/**
 * The one error worth acting on automatically.
 *
 * DeviceNotRegistered means the app was uninstalled or its data cleared. The
 * token will never work again, and leaving it means a failure on every
 * notification for that customer for ever — a queue that never drains and a
 * failure counter that climbs for ever with nothing wrong.
 */
func TestADeadTokenIsRetiredSoItIsNeverUsedAgain(t *testing.T) {
	q := newPushQueue(pushable("ExponentPushToken[dead]"))
	p := &fakePusher{reply: func(string) *push.Receipt {
		return &push.Receipt{OK: false, Error: push.DeviceNotRegistered}
	}}

	if err := pushChecks(q, p).PushNotifications(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if len(q.retired) != 1 || q.retired[0] != "ExponentPushToken[dead]" {
		t.Errorf("retired = %v, want the dead token", q.retired)
	}
}

// Any other failure leaves the token alone.
//
// A message too big, or a transient refusal, says nothing about whether the
// phone still exists. Retiring on those would turn one bad notification into
// a customer who never gets another push.
func TestAnOrdinaryFailureDoesNotRetireTheToken(t *testing.T) {
	q := newPushQueue(pushable("ExponentPushToken[fine]"))
	p := &fakePusher{reply: func(string) *push.Receipt {
		return &push.Receipt{OK: false, Error: "MessageTooBig"}
	}}

	if err := pushChecks(q, p).PushNotifications(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if len(q.retired) != 0 {
		t.Errorf("retired %v on a failure that says nothing about the device",
			q.retired)
	}
}

// One phone accepting is enough.
//
// A customer with a working phone and a dead tablet has been reached, and
// marking the notification unpushed would send it to the phone again.
func TestOneDeviceAcceptingIsEnough(t *testing.T) {
	n := pushable("ExponentPushToken[good]", "ExponentPushToken[dead]")
	q := newPushQueue(n)
	p := &fakePusher{reply: func(token string) *push.Receipt {
		if token == "ExponentPushToken[dead]" {
			return &push.Receipt{OK: false, Error: push.DeviceNotRegistered}
		}
		return nil
	}}

	if err := pushChecks(q, p).PushNotifications(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if got, ok := q.marked[n.ID]; !ok || got != "" {
		t.Errorf("marked with %q, want no reason — one device took it", got)
	}
	// And the dead one is still retired.
	if len(q.retired) != 1 {
		t.Errorf("retired = %v, want the dead token", q.retired)
	}
}

// ─── Failures that are the job's own ─────────────────────────────────────

/**
 * A transport failure must NOT mark anything.
 *
 * Nothing was sent, so the worker retries the whole batch — which is only
 * safe because none of these were marked. Marking them would lose every
 * notification in the batch permanently.
 */
func TestATransportFailureMarksNothingAndRetries(t *testing.T) {
	n := pushable("ExponentPushToken[a]")
	q := newPushQueue(n)
	p := &fakePusher{err: fmt.Errorf("%w: timeout", push.ErrUnreachable)}

	err := pushChecks(q, p).PushNotifications(context.Background(), nil)
	if err == nil {
		t.Fatal("a transport failure returned no error; the worker would " +
			"treat it as a successful run and the batch would be lost")
	}
	if len(q.marked) != 0 {
		t.Errorf("marked %v after sending nothing", q.marked)
	}
}

func TestNotBeingAbleToReadThePushQueueFailsTheJob(t *testing.T) {
	q := newPushQueue()
	q.readErr = errors.New("database is down")

	if err := pushChecks(q, &fakePusher{}).PushNotifications(context.Background(), nil); err == nil {
		t.Error("a queue that cannot be read returned no error")
	}
}

func TestAnEmptyPushQueueIsNotAnError(t *testing.T) {
	q := newPushQueue()
	p := &fakePusher{}

	if err := pushChecks(q, p).PushNotifications(context.Background(), nil); err != nil {
		t.Errorf("an empty queue returned %v", err)
	}
	if len(p.sent) != 0 {
		t.Error("something was sent from an empty queue")
	}
}

/**
 * A push that went out and could not be marked does NOT fail the job.
 *
 * The message is already with the service. Failing would retry the batch and
 * send it again to everyone it already reached. The row stays unpushed and
 * goes again next run, which is the right way round: a customer seeing a
 * notification twice beats one marked sent that never went.
 */
func TestAPushThatCouldNotBeMarkedDoesNotFailTheJob(t *testing.T) {
	q := newPushQueue(pushable("ExponentPushToken[a]"))
	q.markErr = errors.New("database went away")
	p := &fakePusher{}

	if err := pushChecks(q, p).PushNotifications(context.Background(), nil); err != nil {
		t.Errorf("returned %v; the message was already sent", err)
	}
	if len(p.sent) != 1 {
		t.Errorf("%d sent, want 1", len(p.sent))
	}
}

// ─── Wiring ──────────────────────────────────────────────────────────────

func TestPushIsNotRegisteredWithoutBothHalves(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    Checks
	}{
		{"neither", Checks{Log: quiet(), M: metrics.NewRegistry()}},
		{"queue but no sender", Checks{Log: quiet(), M: metrics.NewRegistry(),
			Pushes: newPushQueue()}},
		{"sender but no queue", Checks{Log: quiet(), M: metrics.NewRegistry(),
			Push: &fakePusher{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := New(nil, quiet(), metrics.NewRegistry(), Config{})
			tc.c.Register(w)

			if _, ok := w.handlers[KindNotificationPush]; ok {
				t.Error("notification.push was registered with no way to send; " +
					"the handler would nil-panic on the first job")
			}
		})
	}

	w := New(nil, quiet(), metrics.NewRegistry(), Config{})
	pushChecks(newPushQueue(), &fakePusher{}).Register(w)
	if _, ok := w.handlers[KindNotificationPush]; !ok {
		t.Error("notification.push was not registered with both halves present")
	}
}

// The batch is bounded by what the service accepts.
//
// Expo refuses more than 100 messages in one request, and refuses the WHOLE
// batch — so one customer with many devices must not mean nobody is pushed.
func TestTheBatchStaysInsideWhatTheServiceAccepts(t *testing.T) {
	var many []store.Pushable
	for i := 0; i < pushBatch; i++ {
		many = append(many, pushable(
			fmt.Sprintf("ExponentPushToken[a%d]", i),
			fmt.Sprintf("ExponentPushToken[b%d]", i),
			fmt.Sprintf("ExponentPushToken[c%d]", i),
		))
	}

	q := newPushQueue(many...)
	p := &fakePusher{}

	if err := pushChecks(q, p).PushNotifications(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if len(p.sent) > push.MaxBatch {
		t.Errorf("sent %d messages in one request, over the limit of %d — "+
			"the service refuses the whole batch, so nobody would be pushed",
			len(p.sent), push.MaxBatch)
	}
}
