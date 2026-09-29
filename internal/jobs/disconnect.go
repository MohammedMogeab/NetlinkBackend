package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/coa"
	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// Ending sessions that should not still be running.
//
// Two jobs, because the two halves fail for different reasons and neither should
// stop the other:
//
//	session.sweep       decide. Finds open sessions whose card is disabled or
//	                    whose validity has expired — the two cases the accounting
//	                    path cannot see, because nothing sends a packet when a
//	                    date passes.
//	session.disconnect  deliver. Sends the RADIUS Disconnect-Request.
//
// Deliberately not on the accounting hot path. Delivery is a UDP round trip to a
// router across a tunnel, and a router that is switched off would otherwise hold
// up the accounting packet queued behind it — charging nothing while it waited.

// Disconnector is the part of the store these jobs need.
//
// An interface for the same reason Auditor and Reconciler are: this needs four
// methods, and depending on the whole store makes the job harder to test than the
// thing it is checking.
type Disconnector interface {
	PendingDisconnects(ctx context.Context, maxAttempts, limit int) ([]store.PendingDisconnect, error)
	RecordDisconnectResult(ctx context.Context, sessionID uuid.UUID, result string, at time.Time) error
	UndeliverableDisconnects(ctx context.Context, maxAttempts int) (int, error)
	SweepDeadCards(ctx context.Context, now time.Time) (int64, error)
}

// Vault opens a router's sealed RADIUS secret.
//
// Narrow on purpose: this package handles plaintext shared secrets for as long as
// one CoA packet takes and never stores or logs one.
type Vault interface {
	Open(id string, sealed []byte) (string, error)
}

// Sender sends one Disconnect-Request. *coa.Client satisfies it.
type Sender interface {
	Disconnect(ctx context.Context, t coa.Target, acctSessionID string) error
}

// Disconnects holds what the two jobs need.
type Disconnects struct {
	Store Disconnector
	Vault Vault
	Send  Sender
	Log   *slog.Logger
	M     *metrics.Registry

	// MaxAttempts bounds retrying one session. A router that is switched off is
	// not going to answer, and the session ends on its own when the reaper
	// closes it.
	MaxAttempts int

	// Batch caps how many are sent in one run, so one job cannot hold a worker
	// for minutes when a whole site is unreachable.
	Batch int
}

// Register wires both jobs into a worker.
func (d Disconnects) Register(w *Worker) {
	w.Handle(KindSessionSweep, d.Sweep)
	w.Handle(KindSessionDisconnect, d.Drain)
}

func (d Disconnects) attempts() int {
	if d.MaxAttempts > 0 {
		return d.MaxAttempts
	}
	return 5
}

func (d Disconnects) batch() int {
	if d.Batch > 0 {
		return d.Batch
	}
	return 200
}

// ─── session.sweep ───────────────────────────────────────────────────────

// Sweep finds open sessions whose card can no longer be used.
//
// A disabled card and an expired validity both used to mean the customer kept
// browsing until they happened to reconnect — on an unlimited package, up to the
// whole Session-Timeout.
//
// It only marks them. Delivery is Drain's job, so a slow router cannot stop the
// rest of the sweep.
func (d Disconnects) Sweep(ctx context.Context, _ json.RawMessage) error {
	marked, err := d.Store.SweepDeadCards(ctx, time.Now())
	if err != nil {
		return err
	}
	if marked > 0 {
		d.Log.Info("sessions marked to be cut off",
			slog.Int64("sessions", marked))
	}
	return nil
}

// ─── session.disconnect ──────────────────────────────────────────────────

// Drain sends a Disconnect-Request for everything waiting.
//
// ─── Why one failure does not fail the job ───────────────────────────────
//
// Each session is its own router, its own tunnel and its own secret. Returning an
// error on the first unreachable one would abandon every session behind it in the
// batch and retry the whole thing, so one switched-off router would keep every
// other customer online. Each result is recorded and the loop continues; the job
// only fails when it could not read the queue at all.
func (d Disconnects) Drain(ctx context.Context, _ json.RawMessage) error {
	pending, err := d.Store.PendingDisconnects(ctx, d.attempts(), d.batch())
	if err != nil {
		return err
	}

	var acked, refused, failed int
	for _, p := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}

		result := d.one(ctx, p)
		switch result {
		case "acked":
			acked++
		case "refused":
			refused++
		default:
			failed++
		}

		if err := d.Store.RecordDisconnectResult(ctx, p.SessionID, result, time.Now()); err != nil {
			// Worth failing on: without the record this session is retried for
			// ever at the same interval, and the attempt count never rises to
			// stop it.
			return err
		}
	}

	// Published whether or not anything was pending, so the gauge does not keep
	// a stale value from the last run that had work.
	undeliverable, err := d.Store.UndeliverableDisconnects(ctx, d.attempts())
	if err != nil {
		return err
	}
	d.M.Set("netlink_sessions_undeliverable_disconnect", int64(undeliverable))

	if len(pending) > 0 || undeliverable > 0 {
		d.Log.Info("disconnects delivered",
			slog.Int("acked", acked),
			slog.Int("refused", refused),
			slog.Int("failed", failed),
			slog.Int("undeliverable", undeliverable))
	}
	return nil
}

// one sends a single Disconnect-Request and returns what to record.
//
// The returned string goes into sessions.disconnect_result, so it is a short
// vocabulary and not an error message: "acked", "refused", or a reason. A NAK is
// "refused" and is not a failure — it means the router has no such session, which
// is usually the outcome we wanted, reached without us.
func (d Disconnects) one(ctx context.Context, p store.PendingDisconnect) string {
	secret, err := d.Vault.Open(p.RouterID.String(), p.SealedSecret)
	if err != nil {
		// Never logged with the sealed value or any part of the secret. A router
		// whose secret will not open cannot be reached at all, and the name is
		// enough to find it.
		d.Log.Error("a router's shared secret will not decrypt, so its sessions "+
			"cannot be cut off",
			slog.String("router", p.NASIdentifier))
		return "secret_unreadable"
	}

	err = d.Send.Disconnect(ctx, coa.Target{
		Addr:          p.Address,
		NASIdentifier: p.NASIdentifier,
		Secret:        secret,
	}, p.AcctSessionID)

	switch {
	case err == nil:
		d.Log.Info("session cut off",
			slog.String("session", p.SessionID.String()),
			slog.String("router", p.NASIdentifier),
			slog.String("reason", p.Reason))
		return "acked"

	case errors.Is(err, coa.ErrRefused):
		// The router has no such session. Almost always because it already
		// ended, which is the result we were after.
		d.Log.Info("the router has no such session; treating it as gone",
			slog.String("session", p.SessionID.String()),
			slog.String("router", p.NASIdentifier))
		return "refused"

	case errors.Is(err, coa.ErrForged):
		// Either the shared secret is wrong or something else is answering for
		// the router. Both are serious and both look the same from here.
		d.Log.Error("the disconnect reply was not signed with the router's secret",
			slog.String("router", p.NASIdentifier))
		return "reply_unsigned"

	default:
		d.Log.Warn("could not cut off a session",
			slog.String("session", p.SessionID.String()),
			slog.String("router", p.NASIdentifier),
			slog.Int("attempt", p.Attempts+1),
			slog.Any("err", err))
		return "unreachable"
	}
}
