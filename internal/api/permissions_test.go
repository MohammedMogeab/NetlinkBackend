package api

import (
	"context"
	"encoding/json"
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

// ─── The grid ────────────────────────────────────────────────────────────

// Every key in the catalogue must guard at least one registered route.
//
// This is the one the file header asks for and nothing checked. A permission
// nobody enforces is not a harmless spare: it renders as a checkbox in the
// admin's grid, somebody ticks it believing they have given a colleague
// access to something, and the colleague still gets 403 — with no error
// anywhere that says why, because nothing went wrong.
//
// It is the exact failure the catalogue comment warns about, and it is one
// forgotten `perm()` away at any time.
func TestEveryPermissionGuardsARoute(t *testing.T) {
	// Registering the mux is what populates the set. Enrolment included, or
	// the three router routes never register and routers.write would look
	// unused.
	adminMux(t, stubVerifier{userID: uuid.New(), role: "admin"})

	inUse := PermissionsInUse()
	for _, p := range AllPermissionEntries() {
		if !inUse[p.Key] {
			t.Errorf("%s is in the catalogue and guards no route: an admin "+
				"can tick it and it grants nothing", p.Key)
		}
	}
}

// And the other direction: a route may not be guarded by a key the admin UI
// never offers, or the only way to grant it is a manual INSERT.
func TestEveryGuardingPermissionIsInTheCatalogue(t *testing.T) {
	adminMux(t, stubVerifier{userID: uuid.New(), role: "admin"})

	for key := range PermissionsInUse() {
		if !KnownPermission(string(key)) {
			t.Errorf("a route is guarded by %s, which is not in the "+
				"catalogue: nothing can grant it", key)
		}
	}
}

// The grid is rendered from Area and Tier, so a blank or mistyped one puts a
// checkbox in a column that does not exist — which renders as a row the admin
// cannot tick.
func TestEveryPermissionHasAPlaceInTheGrid(t *testing.T) {
	tiers := map[string]bool{TierRead: true, TierWrite: true, TierDanger: true}

	seen := map[Permission]bool{}
	for _, p := range AllPermissionEntries() {
		if seen[p.Key] {
			t.Errorf("%s appears in the catalogue twice", p.Key)
		}
		seen[p.Key] = true

		if p.Area == "" {
			t.Errorf("%s has no area, so the grid has no row for it", p.Key)
		}
		if !tiers[p.Tier] {
			t.Errorf("%s has tier %q, which is not a column", p.Key, p.Tier)
		}
		if p.Description == "" {
			t.Errorf("%s has no description — the sentence beside the "+
				"checkbox is what the admin is deciding on", p.Key)
		}
	}
}

// The three destructive keys must never be handed out by a backfill.
//
// Migration 30's backfill preserved what staff already had, which was correct
// at the time. These three did not exist then and describe things no staff
// member could previously do, so a future migration that "tops everybody up"
// would silently hand six people the ability to retire a package or reject a
// shop owner's application. This test is where that intent is written down.
func TestTheDangerKeysAreTheOnesWeThinkTheyAre(t *testing.T) {
	want := map[Permission]bool{
		PermPackagesRetire:      true,
		PermApplicationsDecide:  true,
		PermOperatorsCredential: true,
	}

	got := map[Permission]bool{}
	for _, p := range AllPermissionEntries() {
		if p.Tier == TierDanger {
			got[p.Key] = true
		}
	}

	if len(got) != len(want) {
		t.Errorf("danger tier holds %d keys, want %d: %v", len(got), len(want), got)
	}
	for k := range want {
		if !got[k] {
			t.Errorf("%s should be in the danger tier", k)
		}
	}
}

// ─── GET /v1/admin/me ────────────────────────────────────────────────────

// An admin must get the whole catalogue back, not an empty list.
//
// An admin holds no rows in staff_permissions — they pass every check by
// role. So the obvious implementation, "read their grants and return them",
// answers with nothing, and the dashboard then hides every screen from the
// one person who is allowed all of them. The bypass in whoAmI is what stops
// that, and this is the test that keeps it there.
func TestAnAdminAsksWhatTheyMayDoAndGetsEverything(t *testing.T) {
	h := adminMux(t, stubVerifier{userID: uuid.New(), role: "admin"})

	w := call(t, h, "GET", "/v1/admin/me", "admin-token")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /v1/admin/me as admin: %d, want 200", w.Code)
	}

	var body struct {
		Role        string   `json:"role"`
		Permissions []string `json:"permissions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if body.Role != "admin" {
		t.Errorf("role = %q, want admin", body.Role)
	}
	if len(body.Permissions) != len(AllPermissions()) {
		t.Errorf("admin was told they hold %d permissions, want all %d — "+
			"the dashboard would hide screens they are allowed to use",
			len(body.Permissions), len(AllPermissions()))
	}
}

// A customer must not be able to ask. The answer is only ever about the
// caller, but the route is still /v1/admin and the audience check is what
// keeps a phone token out of the console.
func TestACustomerCannotAskWhatTheyMayDo(t *testing.T) {
	h := adminMux(t, stubVerifier{userID: uuid.New(), role: "customer"})

	if w := call(t, h, "GET", "/v1/admin/me", "customer-token"); w.Code != http.StatusForbidden {
		t.Errorf("GET /v1/admin/me as a customer: %d, want 403", w.Code)
	}
}
