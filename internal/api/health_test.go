package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
)

// GET /v1/meta/health is a deploy gate, not a decoration.
//
// It used to return a hardcoded "ok", which meant it passed with the database
// unreachable and with migrations unapplied. Two things believed it:
//
//   - deploy/ansible/app.yml polls it for 60 seconds after `compose up`
//   - .github/workflows/deploy.yml polls it and rolls back if it fails
//
// So the rollback could only catch a container that failed to start. A broken
// deploy that still listened on 4000 was reported healthy and kept.

type healthyDB struct{}

func (healthyDB) Ping(context.Context) error { return nil }

type brokenDB struct{ err error }

func (b brokenDB) Ping(context.Context) error { return b.err }

// slowDB never answers, which is what a database behind a dead network looks
// like — not an error, just silence.
type slowDB struct{}

func (slowDB) Ping(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func healthRequest(t *testing.T, db Pinger) *httptest.ResponseRecorder {
	t.Helper()

	log := slog.New(slog.NewTextHandler(nopWriter{}, nil))
	srv := NewServer(log, DefaultMetaConfig(), metrics.NewRegistry(), db)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/meta/health", nil))
	return rec
}

func TestHealthIsOKWhenTheDatabaseAnswers(t *testing.T) {
	rec := healthRequest(t, healthyDB{})

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Errorf("body %s does not report ok", rec.Body.String())
	}
}

func TestHealthFailsWhenTheDatabaseIsUnreachable(t *testing.T) {
	rec := healthRequest(t, brokenDB{errors.New("connection refused")})

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503.\n\nThis is the whole point: a deploy that "+
			"cannot reach its database must not be reported as healthy, because "+
			"both deploy paths gate on this endpoint and keep whatever passes it.",
			rec.Code)
	}
}

func TestHealthFailsWhenTheDatabaseNeverAnswers(t *testing.T) {
	// A hanging probe is worse than a failing one: a deploy gate that hangs
	// neither succeeds nor rolls back, it just runs out of retries with no
	// reason recorded.
	rec := healthRequest(t, slowDB{})

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503 — the probe must time out on its own", rec.Code)
	}
}

func TestHealthNeverSaysWhyItFailed(t *testing.T) {
	// The reason goes to the log, not to the response. Whoever can reach this
	// endpoint should not learn the database's state from it, and whoever is on
	// the server already has the log.
	secret := "password authentication failed for user netlink"
	rec := healthRequest(t, brokenDB{errors.New(secret)})

	if body := rec.Body.String(); strings.Contains(body, "password") ||
		strings.Contains(body, "netlink") {
		t.Errorf("the failure reason leaked into the response: %s", body)
	}
}
