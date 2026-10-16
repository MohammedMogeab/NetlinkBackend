package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
)

// Discarded: these tests assert on status codes, and the middleware's log
// line is for an operator reading production, not for the test.
func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// The gate between "is staff" and "may do this particular thing".
//
// ─── Why this is worth testing on its own ────────────────────────────────
//
// Until now `staff` meant everything. The newest person hired to answer
// tickets could also enrol a router, and POST /v1/admin/routers answers with
// the RADIUS shared secret and the tunnel preshared key in the clear.
//
// The failure mode of getting this wrong is silent in the worst direction: a
// middleware that lets everybody through looks identical to one that works,
// from every screen, until somebody reads a secret they should not have.
// Nothing in the product surfaces it. So the check is tested directly rather
// than inferred from a route behaving.

type fakePerms struct {
	has map[string]bool
	err error
}

func (f *fakePerms) HasPermission(_ context.Context, userID uuid.UUID,
	perm string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	return f.has[userID.String()+"|"+perm], nil
}

// ran reports whether the wrapped handler was reached.
func ran(t *testing.T, mw func(http.Handler) http.Handler,
	ctx context.Context) (bool, int) {
	t.Helper()

	reached := false
	h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil).WithContext(ctx))
	return reached, rec.Code
}

func staffCtx(id uuid.UUID) context.Context {
	ctx := context.WithValue(context.Background(), ctxUserID, id)
	return context.WithValue(ctx, ctxRole, "staff")
}

func TestAStaffMemberWithoutThePermissionIsRefused(t *testing.T) {
	me := uuid.New()
	mw := RequirePermission(&fakePerms{has: map[string]bool{}}, testLogger(), PermRoutersWrite)

	reached, code := ran(t, mw, staffCtx(me))

	if reached {
		t.Error("the handler ran. A staff member with no grant reached a route " +
			"that hands back the RADIUS shared secret in the clear.")
	}
	if code != http.StatusForbidden {
		t.Errorf("status %d, want 403", code)
	}
}

func TestAStaffMemberWithThePermissionIsLetThrough(t *testing.T) {
	me := uuid.New()
	mw := RequirePermission(&fakePerms{has: map[string]bool{
		me.String() + "|routers.write": true,
	}}, testLogger(), PermRoutersWrite)

	reached, code := ran(t, mw, staffCtx(me))

	if !reached || code != http.StatusOK {
		t.Errorf("reached=%v status=%d, want the handler to run", reached, code)
	}
}

func TestOneGrantDoesNotImplyAnother(t *testing.T) {
	// The mistake that would make the whole feature decorative: a check that
	// passes whenever the user has ANY permission.
	me := uuid.New()
	mw := RequirePermission(&fakePerms{has: map[string]bool{
		me.String() + "|support.read": true,
	}}, testLogger(), PermRoutersWrite)

	reached, _ := ran(t, mw, staffCtx(me))

	if reached {
		t.Error("support.read let somebody through routers.write")
	}
}

func TestAnAdminNeedsNoGrant(t *testing.T) {
	// Deliberate, and the reason is recoverability: if admins held rows, the
	// last admin could be stripped of the permission that grants permissions,
	// and nobody could put it back without a database console.
	ctx := context.WithValue(context.Background(), ctxUserID, uuid.New())
	ctx = context.WithValue(ctx, ctxRole, "admin")

	mw := RequirePermission(&fakePerms{has: map[string]bool{}}, testLogger(), PermRoutersWrite)

	reached, code := ran(t, mw, ctx)

	if !reached || code != http.StatusOK {
		t.Errorf("an admin was refused: reached=%v status=%d", reached, code)
	}
}

func TestADatabaseErrorIsNotReportedAsNoPermission(t *testing.T) {
	// 500, not 403. "You do not have permission" sends somebody to ask an
	// admin for access they already hold, and the admin then cannot reproduce
	// it — the worst kind of support call, caused by us.
	mw := RequirePermission(&fakePerms{err: errors.New("connection refused")},
		testLogger(), PermRoutersWrite)

	reached, code := ran(t, mw, staffCtx(uuid.New()))

	if reached {
		t.Error("the handler ran despite the permission check failing")
	}
	if code != http.StatusInternalServerError {
		t.Errorf("status %d, want 500 — a database error is not a refusal", code)
	}
}

func TestNoTokenIsRefusedEvenIfTheRoleGateWasForgotten(t *testing.T) {
	// RequireAnyRole should already have stopped this. Failing closed again
	// costs nothing and means the order of wrappers cannot create a hole.
	mw := RequirePermission(&fakePerms{has: map[string]bool{}}, testLogger(), PermRoutersWrite)

	reached, code := ran(t, mw, context.Background())

	if reached || code != http.StatusForbidden {
		t.Errorf("reached=%v status=%d, want a closed door", reached, code)
	}
}

// Every key the catalogue offers must be one the server enforces.
//
// A key stored but never checked is worse than a missing one: it shows as
// ticked on the admin screen, reads as a decision somebody made, and does
// nothing.
func TestTheCatalogueAndTheValidatorAgree(t *testing.T) {
	for _, key := range AllPermissions() {
		if !KnownPermission(key) {
			t.Errorf("%q is offered by the catalogue and rejected by the validator", key)
		}
	}
	if KnownPermission("routers.delete") {
		t.Error("an invented key was accepted")
	}
}
