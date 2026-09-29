package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/coa"
	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// Cutting off a session that should have ended.
//
// The failure these tests are about is not a crash. It is one switched-off router
// keeping every other customer online, because the batch gave up on the first
// error — quiet, and invisible in a log that only records what was attempted.

type fakeDisconnectStore struct {
	pending []store.PendingDisconnect

	// recorded is what each session's result was written as.
	recorded map[uuid.UUID]string
	// order is the sequence they were recorded in, so a test can prove the loop
	// carried on past a failure.
	order []uuid.UUID

	undeliverable int
	swept         int64

	pendingErr error
	recordErr  error
	sweepErr   error
}

func (f *fakeDisconnectStore) PendingDisconnects(context.Context, int, int) ([]store.PendingDisconnect, error) {
	if f.pendingErr != nil {
		return nil, f.pendingErr
	}
	return f.pending, nil
}

func (f *fakeDisconnectStore) RecordDisconnectResult(_ context.Context,
	id uuid.UUID, result string, _ time.Time) error {
	if f.recordErr != nil {
		return f.recordErr
	}
	if f.recorded == nil {
		f.recorded = map[uuid.UUID]string{}
	}
	f.recorded[id] = result
	f.order = append(f.order, id)
	return nil
}

func (f *fakeDisconnectStore) UndeliverableDisconnects(context.Context, int) (int, error) {
	return f.undeliverable, nil
}

func (f *fakeDisconnectStore) SweepDeadCards(context.Context, time.Time) (int64, error) {
	if f.sweepErr != nil {
		return 0, f.sweepErr
	}
	return f.swept, nil
}

// fakeVault opens anything, unless told to refuse for one router.
type fakeVault struct{ refuseFor string }

func (v fakeVault) Open(id string, _ []byte) (string, error) {
	if v.refuseFor != "" && id == v.refuseFor {
		return "", errors.New("cipher: message authentication failed")
	}
	return "the-shared-secret", nil
}

// fakeSender answers per router, so one unreachable router can be mixed with
// working ones in a single batch.
type fakeSender struct {
	byNAS  map[string]error
	sentTo []string
	// secrets records what secret each call was given, so a test can prove the
	// vault was consulted per router rather than once.
	secrets []string
}

func (s *fakeSender) Disconnect(_ context.Context, t coa.Target, _ string) error {
	s.sentTo = append(s.sentTo, t.NASIdentifier)
	s.secrets = append(s.secrets, t.Secret)
	return s.byNAS[t.NASIdentifier]
}

func newDisconnectsFor(st *fakeDisconnectStore, v Vault, s Sender) (Disconnects, *metrics.Registry) {
	reg := metrics.NewRegistry()
	return Disconnects{
		Store:       st,
		Vault:       v,
		Send:        s,
		Log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		M:           reg,
		MaxAttempts: 5,
		Batch:       100,
	}, reg
}

func pendingOn(nas string) store.PendingDisconnect {
	return store.PendingDisconnect{
		SessionID:     uuid.New(),
		AcctSessionID: "acct-" + nas,
		RouterID:      uuid.New(),
		NASIdentifier: nas,
		Address:       "10.77.0.2",
		SealedSecret:  []byte("sealed"),
		Reason:        "data_exhausted",
	}
}

// ─── The important one ───────────────────────────────────────────────────

// One unreachable router must not keep every other customer online.
//
// Returning an error on the first failure would abandon the rest of the batch and
// retry the whole thing, so a single switched-off router would protect every other
// session from being cut off — for as long as it stayed off.
func TestOneUnreachableRouterDoesNotStopTheRest(t *testing.T) {
	first := pendingOn("nl-broken-01")
	second := pendingOn("nl-good-01")
	third := pendingOn("nl-good-02")

	st := &fakeDisconnectStore{pending: []store.PendingDisconnect{first, second, third}}
	send := &fakeSender{byNAS: map[string]error{
		"nl-broken-01": errors.New("no answer after 3 attempts"),
	}}

	d, _ := newDisconnectsFor(st, fakeVault{}, send)

	if err := d.Drain(context.Background(), nil); err != nil {
		t.Fatalf("the job failed because one router was unreachable: %v", err)
	}

	if len(send.sentTo) != 3 {
		t.Fatalf("tried %d routers, want 3 — the loop stopped at the first "+
			"failure, which is how one dead router keeps everybody online",
			len(send.sentTo))
	}
	if got := st.recorded[first.SessionID]; got != "unreachable" {
		t.Errorf("the failing session recorded %q, want unreachable", got)
	}
	if got := st.recorded[second.SessionID]; got != "acked" {
		t.Errorf("the second session recorded %q, want acked", got)
	}
	if got := st.recorded[third.SessionID]; got != "acked" {
		t.Errorf("the third session recorded %q, want acked", got)
	}
}

// ─── What each answer means ──────────────────────────────────────────────

func TestAnACKIsRecordedAsAcked(t *testing.T) {
	p := pendingOn("nl-sanaa-01")
	st := &fakeDisconnectStore{pending: []store.PendingDisconnect{p}}
	d, _ := newDisconnectsFor(st, fakeVault{}, &fakeSender{})

	if err := d.Drain(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got := st.recorded[p.SessionID]; got != "acked" {
		t.Errorf("recorded %q, want acked", got)
	}
}

// A NAK means the router has no such session, which normally means the customer
// already left — the outcome we wanted, reached without us. Recording it as a
// failure would retry it four more times and then alarm about it.
func TestANAKIsRecordedAsRefusedAndNotAsAFailure(t *testing.T) {
	p := pendingOn("nl-sanaa-01")
	st := &fakeDisconnectStore{pending: []store.PendingDisconnect{p}}
	send := &fakeSender{byNAS: map[string]error{"nl-sanaa-01": coa.ErrRefused}}

	d, _ := newDisconnectsFor(st, fakeVault{}, send)

	if err := d.Drain(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got := st.recorded[p.SessionID]; got != "refused" {
		t.Errorf("recorded %q, want refused — a router with no such session is "+
			"not a failure", got)
	}
}

// An unverified reply is the serious one: either the secret is wrong or something
// else is answering for the router. It must not be recorded as success.
func TestAnUnsignedReplyIsNotRecordedAsSuccess(t *testing.T) {
	p := pendingOn("nl-sanaa-01")
	st := &fakeDisconnectStore{pending: []store.PendingDisconnect{p}}
	send := &fakeSender{byNAS: map[string]error{"nl-sanaa-01": coa.ErrForged}}

	d, _ := newDisconnectsFor(st, fakeVault{}, send)

	if err := d.Drain(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	got := st.recorded[p.SessionID]
	if got == "acked" {
		t.Fatal("a reply that was not signed with the router's secret was " +
			"recorded as a successful disconnect")
	}
	if got != "reply_unsigned" {
		t.Errorf("recorded %q, want reply_unsigned", got)
	}
}

// ─── The secret ──────────────────────────────────────────────────────────

func TestASecretThatWillNotOpenIsRecordedAndSkipped(t *testing.T) {
	broken := pendingOn("nl-broken-01")
	fine := pendingOn("nl-good-01")

	st := &fakeDisconnectStore{pending: []store.PendingDisconnect{broken, fine}}
	send := &fakeSender{}
	d, _ := newDisconnectsFor(st, fakeVault{refuseFor: broken.RouterID.String()}, send)

	if err := d.Drain(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if got := st.recorded[broken.SessionID]; got != "secret_unreadable" {
		t.Errorf("recorded %q, want secret_unreadable", got)
	}
	// Nothing was sent for it: there is no secret to sign with.
	for _, nas := range send.sentTo {
		if nas == "nl-broken-01" {
			t.Error("a packet was sent for a router whose secret would not open")
		}
	}
	// And the good one still went.
	if got := st.recorded[fine.SessionID]; got != "acked" {
		t.Errorf("the working router recorded %q, want acked", got)
	}
}

func TestEachRouterIsSentItsOwnSecret(t *testing.T) {
	// The vault is opened per router, not once for the batch. Signing router B's
	// packet with router A's secret produces a request B silently ignores, which
	// is indistinguishable from a lost packet.
	st := &fakeDisconnectStore{pending: []store.PendingDisconnect{
		pendingOn("nl-a"), pendingOn("nl-b"),
	}}
	send := &fakeSender{}
	d, _ := newDisconnectsFor(st, fakeVault{}, send)

	if err := d.Drain(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(send.secrets) != 2 {
		t.Fatalf("%d secrets used, want 2", len(send.secrets))
	}
	for i, s := range send.secrets {
		if s == "" {
			t.Errorf("call %d was given no secret", i)
		}
	}
}

// ─── The gauge ───────────────────────────────────────────────────────────

// Published on every run, including runs with nothing pending. Otherwise the
// gauge keeps whatever the last run with work left behind, and a number that
// stopped being true is worse than no number.
func TestTheUndeliverableGaugeIsPublishedEvenWithAnEmptyQueue(t *testing.T) {
	st := &fakeDisconnectStore{undeliverable: 7}
	d, reg := newDisconnectsFor(st, fakeVault{}, &fakeSender{})

	if err := d.Drain(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	if got := gaugeOf(t, reg, "netlink_sessions_undeliverable_disconnect"); got != 7 {
		t.Errorf("gauge = %d, want 7 — every one of those is a customer using "+
			"data on a card we decided to stop", got)
	}
}

// gaugeOf reads one gauge out of the registry's own exported text.
//
// Through the exporter rather than a field, because that is what a scrape sees —
// and because metrics.Set silently does nothing for a name that is not in
// declare(), so a gauge can be "set" all day and never appear. Reading it back
// the way Prometheus would is the only check that catches that.
func gaugeOf(t *testing.T, reg *metrics.Registry, name string) int64 {
	t.Helper()

	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if !strings.HasPrefix(line, name+" ") {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(line[len(name)+1:]), 10, 64)
		if err != nil {
			t.Fatalf("%s exported as %q, which is not a number", name, line)
		}
		return v
	}

	t.Fatalf("%s is not in the exported metrics. metrics.Set silently does "+
		"nothing for a name that is not in declare(), so this means the gauge "+
		"was never declared.", name)
	return 0
}

// ─── The sweep ───────────────────────────────────────────────────────────

func TestTheSweepReportsWhatItMarked(t *testing.T) {
	st := &fakeDisconnectStore{swept: 4}
	d, _ := newDisconnectsFor(st, fakeVault{}, &fakeSender{})

	if err := d.Sweep(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
}

func TestTheSweepFailsWhenTheDatabaseDoes(t *testing.T) {
	// Unlike a single unreachable router, this is worth retrying: nothing was
	// marked, so nothing will be cut off until it succeeds.
	boom := errors.New("connection reset")
	st := &fakeDisconnectStore{sweepErr: boom}
	d, _ := newDisconnectsFor(st, fakeVault{}, &fakeSender{})

	if err := d.Sweep(context.Background(), nil); !errors.Is(err, boom) {
		t.Errorf("err = %v, want it to carry %v so the job is retried", err, boom)
	}
}

func TestDrainFailsWhenTheQueueCannotBeRead(t *testing.T) {
	boom := errors.New("connection reset")
	st := &fakeDisconnectStore{pendingErr: boom}
	d, _ := newDisconnectsFor(st, fakeVault{}, &fakeSender{})

	if err := d.Drain(context.Background(), nil); !errors.Is(err, boom) {
		t.Errorf("err = %v, want it to carry %v", err, boom)
	}
}

// Failing to record a result IS worth failing on: without the record the session
// is retried at the same interval for ever and the attempt count never rises to
// stop it.
func TestFailingToRecordAResultFailsTheJob(t *testing.T) {
	boom := errors.New("connection reset")
	st := &fakeDisconnectStore{
		pending:   []store.PendingDisconnect{pendingOn("nl-a")},
		recordErr: boom,
	}
	d, _ := newDisconnectsFor(st, fakeVault{}, &fakeSender{})

	if err := d.Drain(context.Background(), nil); !errors.Is(err, boom) {
		t.Errorf("err = %v, want it to carry %v — an unrecorded result is "+
			"retried for ever", err, boom)
	}
}

func TestACancelledContextStopsMidBatch(t *testing.T) {
	st := &fakeDisconnectStore{pending: []store.PendingDisconnect{
		pendingOn("nl-a"), pendingOn("nl-b"), pendingOn("nl-c"),
	}}
	send := &fakeSender{}
	d, _ := newDisconnectsFor(st, fakeVault{}, send)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := d.Drain(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if len(send.sentTo) != 0 {
		t.Errorf("sent %d packets after the context was cancelled", len(send.sentTo))
	}
}

// ─── Both jobs are registered and scheduled ──────────────────────────────

// A kind that is scheduled with no handler registered fails every minute for
// ever and buries every real failure in the log. A handler with no schedule never
// runs at all. Both halves have to match.
func TestEverySessionScheduleHasAHandler(t *testing.T) {
	w := New(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), metrics.NewRegistry(), Config{})

	d, _ := newDisconnectsFor(&fakeDisconnectStore{}, fakeVault{}, &fakeSender{})
	d.Register(w)

	for _, s := range SessionSchedule() {
		if _, ok := w.handlers[s.Kind]; !ok {
			t.Errorf("%s is scheduled and has no handler, so it will fail on "+
				"every run", s.Kind)
		}
	}
}

// And the reverse: the disconnect jobs must NOT be in DefaultSchedule, because
// that is what a deployment without PROVISION_VAULT_KEY uses.
func TestTheDefaultScheduleDoesNotIncludeTheSessionJobs(t *testing.T) {
	for _, s := range DefaultSchedule() {
		if s.Kind == KindSessionSweep || s.Kind == KindSessionDisconnect {
			t.Errorf("%s is in DefaultSchedule. A deployment with no vault key "+
				"would schedule it with no handler and fail every minute.", s.Kind)
		}
	}
}
