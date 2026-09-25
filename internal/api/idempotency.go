package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// Replaying a retry instead of doing the work twice.
//
// internal/store/idempotency.go has been here, with ten tests against a real
// database, called by nothing. This is the middleware that was missing.
//
// ─── Why it matters on these routes and not only on payments ─────────────
//
// It was written for double charges, which is the obvious case. The one that
// prompted wiring it up is quieter: POST /v1/admin/routers mints a preshared
// key, a RADIUS secret and a tunnel address. Enrol is idempotent on
// nas_identifier, so a retry converges — but only because somebody took care
// over it, and every future admin write will not have that property for free.
//
// ─── Why the body has to be buffered ─────────────────────────────────────
//
// A key is bound to the request it was used for, by hashing the body. The same
// key arriving with a different body is a client bug that must be refused, not
// replayed — but the handlers decode straight from r.Body, which can be read
// once. So it is read here, hashed, and handed back to the handler as a fresh
// reader.

// IdempotencyStore is the part of store.Idempotency this needs.
//
// An interface so a test can drive the three outcomes without a database, and
// so this file does not decide where the rows live.
type IdempotencyStore interface {
	Begin(ctx context.Context, userID uuid.UUID, key, endpoint string, body []byte) (*store.Stored, error)
	Finish(ctx context.Context, userID uuid.UUID, key string, status int, body []byte) error
	Release(ctx context.Context, userID uuid.UUID, key string) error
}

// maxIdempotentBody is how much of a request will be held in memory to hash.
//
// Every request this protects is a form a person filled in — an operator, a
// package, a router. None of them is large, and an unbounded read here would let
// one caller with a long body and a key use as much memory as they liked.
const maxIdempotentBody = 1 << 20 // 1 MiB

// Idempotent replays a completed request instead of running it again.
//
// Without an Idempotency-Key header it does nothing at all. That is deliberate:
// the header is the client saying "I may retry this", and a caller who does not
// send one has not asked for the guarantee. Requiring it would break every
// existing client for a property they were not using.
func Idempotent(idem IdempotencyStore, m *metrics.Registry,
	log *slog.Logger) func(http.Handler) http.Handler {

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get("Idempotency-Key")
			if key == "" {
				next.ServeHTTP(w, r)
				return
			}
			// Bounded and printable, like X-Request-Id. This value goes into a
			// primary key and into log lines.
			if len(key) > 255 || !printable(key) {
				Fail(w, r, BadRequest, "That Idempotency-Key is not usable.")
				return
			}

			userID := UserIDOf(r.Context())
			if userID == uuid.Nil {
				// Keys are scoped per user, so there is nothing to scope them
				// to. Reaching here means this middleware was put outside
				// Authenticated, which is a wiring mistake rather than a
				// caller's, so it must be loud and not silently unprotected.
				FailInternal(w, r, log,
					errors.New("Idempotent ran outside Authenticated: no user to scope the key to"))
				return
			}

			body, err := io.ReadAll(io.LimitReader(r.Body, maxIdempotentBody+1))
			if err != nil {
				Fail(w, r, BadRequest, "We could not read that request.")
				return
			}
			if len(body) > maxIdempotentBody {
				Fail(w, r, BadRequest, "That request is too large.")
				return
			}
			// Handed back, because the handler still has to read it.
			r.Body = io.NopCloser(bytes.NewReader(body))

			endpoint := endpointOf(r)

			stored, err := idem.Begin(r.Context(), userID, key, endpoint, body)
			switch {
			case errors.Is(err, store.ErrInFlight):
				// The first attempt has not finished. Retry-After rather than a
				// bare conflict: a client that retries immediately makes the
				// queue it is waiting behind longer.
				w.Header().Set("Retry-After", "2")
				Fail(w, r, Conflict,
					"That request is still being processed. Try again in a moment.")
				return

			case errors.Is(err, store.ErrKeyReused):
				// Refusing is the only safe answer. Honouring it would let one
				// key stand for two different actions, and there is no way to
				// tell which of the two was meant.
				Fail(w, r, Conflict,
					"That Idempotency-Key was already used for a different request.")
				return

			case err != nil:
				FailInternal(w, r, log, err)
				return
			}

			if stored != nil {
				m.Inc("netlink_idempotent_replays_total")
				replay(w, *stored)
				return
			}

			rec := &bodyRecorder{ResponseWriter: w}
			next.ServeHTTP(rec, r)

			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}

			// 5xx releases the claim. The work did not happen, or we cannot say
			// that it did, and a stored 500 would answer every retry with the
			// same failure for ever — the customer could never get past it.
			//
			// 4xx is stored. It is a decision about the request, it will not
			// change, and replaying it is cheaper than re-deciding it.
			if status >= 500 {
				if err := idem.Release(r.Context(), userID, key); err != nil {
					log.Error("could not release an idempotency key",
						slog.String("request_id", RequestIDOf(r.Context())),
						slog.Any("err", err))
				}
				return
			}

			if err := idem.Finish(r.Context(), userID, key, status, rec.body.Bytes()); err != nil {
				// Logged, not failed. The work is already done and committed;
				// telling the caller it failed would be worse than the small
				// chance of doing it again on a retry.
				log.Error("could not record a response for replay",
					slog.String("request_id", RequestIDOf(r.Context())),
					slog.Any("err", err))
			}
		})
	}
}

// endpointOf names the route a key was used on.
//
// The registered pattern, not the path: POST /v1/admin/operators/{id}/x would
// otherwise be a different endpoint for every id, and the check that a key is
// not reused across endpoints would never fire. Falls back to method and path
// for a handler reached without a pattern.
func endpointOf(r *http.Request) string {
	if r.Pattern != "" {
		return r.Pattern
	}
	return r.Method + " " + r.URL.Path
}

func replay(w http.ResponseWriter, s store.Stored) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// So a caller can tell a replay from a fresh answer. Without it, a client
	// debugging a double-submit has no way to see which of its two requests did
	// the work.
	w.Header().Set("Idempotent-Replay", "true")
	w.WriteHeader(s.Status)
	if len(s.Body) > 0 {
		_, _ = w.Write(s.Body)
	}
}

// bodyRecorder keeps the response so it can be replayed verbatim.
//
// statusWriter in middleware.go records the status and a byte count, which is
// all the logging and metrics middleware needs. Replay needs the bytes.
type bodyRecorder struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (w *bodyRecorder) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *bodyRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	// Written to the client first. A failure to buffer must not stop the
	// response: the caller getting their answer matters more than being able to
	// replay it later.
	n, err := w.ResponseWriter.Write(b)
	w.body.Write(b[:n])
	return n, err
}

// Flush passes through, so a handler that streams is not silently buffered.
func (w *bodyRecorder) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// jsonBody is a small helper for the handlers below: decode, or fail.
//
// Every handler was repeating this, and each one worded the failure slightly
// differently, so the app saw a different message depending on which route it
// called wrong.
func jsonBody(w http.ResponseWriter, r *http.Request, into any) bool {
	dec := json.NewDecoder(r.Body)
	// Unknown fields are refused. A client sending "revenueShareBps" where the
	// field is "revenueShareBPS" would otherwise be told the request succeeded
	// while the value it sent was dropped on the floor.
	dec.DisallowUnknownFields()

	if err := dec.Decode(into); err != nil {
		Fail(w, r, BadRequest, "We could not read that request.")
		return false
	}
	return true
}
