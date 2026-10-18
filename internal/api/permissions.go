package api

import (
	"context"
	"log/slog"
	"net/http"
	"sort"
	"sync"

	"github.com/google/uuid"
)

// What one staff member may do, beyond simply being staff.
//
// ─── Why this list lives here and not in the database ────────────────────
//
// It is the set of things the code checks, so it belongs next to the code
// that checks them. A permissions table would let somebody insert a row for
// `routers.delete`, see it appear in the admin UI, tick it for a colleague,
// and watch it do nothing — because no route reads it. A key that cannot be
// enforced is worse than a missing one: it reads as a decision that has been
// made.
//
// ─── Why admin holds none of these ───────────────────────────────────────
//
// An admin passes every check by being an admin. Two reasons, both about not
// being able to lock yourself out: a permission revoked from the last admin
// would remove the ability to grant permissions, which needs a database
// console to undo; and "who may change permissions" must never itself be a
// permission, or it can be granted away.

// Permission is one capability, checkable on a route.
type Permission string

const (
	// ─── Reading ─────────────────────────────────────────────────────────
	PermOperatorsRead    Permission = "operators.read"
	PermSitesRead        Permission = "sites.read"
	PermRoutersRead      Permission = "routers.read"
	PermPackagesRead     Permission = "packages.read"
	PermUsersRead        Permission = "users.read"
	PermSupportRead      Permission = "support.read"
	PermStatementsRead   Permission = "statements.read"
	PermApplicationsRead Permission = "applications.read"
	PermFinanceRead      Permission = "finance.read"

	// ─── Changing ────────────────────────────────────────────────────────
	PermOperatorsWrite    Permission = "operators.write"
	PermSitesWrite        Permission = "sites.write"
	PermRoutersWrite      Permission = "routers.write"
	PermPackagesWrite     Permission = "packages.write"
	PermSupportWrite      Permission = "support.write"
	PermStatementsWrite   Permission = "statements.write"
	PermApplicationsWrite Permission = "applications.write"

	// Sending a message to customers. Not in migration 30's backfill, and
	// deliberately so: nobody has it until an admin decides who, because
	// unlike every other permission here this one reaches people outside the
	// company and cannot be taken back once it has.
	PermNotificationsSend Permission = "notifications.send"

	// ─── The three that cannot be undone ─────────────────────────────────
	//
	// Separated from `write` so that "can edit operators" and "can reset an
	// operator's password" are two different decisions. Somebody correcting a
	// misspelled shop name all day does not also need the ability to lock a
	// shop owner out of his own portal.
	//
	// None of the three is in any backfill. They start held by nobody.
	PermPackagesRetire      Permission = "packages.retire"
	PermApplicationsDecide  Permission = "applications.decide"
	PermOperatorsCredential Permission = "operators.credentials"
)

// Tier is which column of the permissions grid a key sits in.
//
// The grid an admin ticks is areas down the side and these three across the
// top, so the tier is part of the catalogue rather than something the
// dashboard infers from the key's suffix. A dashboard splitting on the dot
// would put `notifications.send` in a column of its own and `operators.
// credentials` under "credentials", and the grid would grow a column every
// time a key was named slightly differently.
const (
	TierRead   = "read"
	TierWrite  = "write"
	TierDanger = "danger"
)

type PermissionEntry struct {
	Key         Permission
	Area        string // the screen it governs — also what the sidebar is hidden by
	Tier        string
	Description string
}

// permissionCatalogue is every key the admin UI may offer, with the sentence
// it shows beside the checkbox.
//
// The description is part of the contract, not decoration. An admin ticking
// `routers.write` is handing somebody the RADIUS shared secret for every
// site that person enrols, and a box labelled only "routers.write" does not
// say that.
//
// ─── Why there is no `delete` tier ───────────────────────────────────────
//
// Because nothing in /v1/admin deletes a row, and a column of checkboxes
// that grant nothing is worse than a missing column — it reads as a decision
// that has been made. A package is retired, not deleted, because a card was
// bought from it and that card's history has to keep pointing somewhere.
// Operators, sites and routers have no delete route at all.
//
// So the third tier is the destructive thing that does exist: retire a
// package, decide an application, reset an operator's login.
var permissionCatalogue = []PermissionEntry{
	{PermRoutersRead, "routers", TierRead, "See routers and their status."},
	{PermRoutersWrite, "routers", TierWrite,
		"Enrol routers, confirm them and take them live. The enrolment " +
			"response contains the RADIUS shared secret and the tunnel " +
			"preshared key in the clear."},

	{PermSitesRead, "sites", TierRead, "See sites."},
	{PermSitesWrite, "sites", TierWrite, "Create and change sites."},

	{PermOperatorsRead, "operators", TierRead,
		"See operators, their sites, their rates and their contact person."},
	{PermOperatorsWrite, "operators", TierWrite,
		"Create and change operators, set their revenue share, and manage " +
			"the contact who signs in to the operator portal."},
	{PermOperatorsCredential, "operators", TierDanger,
		"Reset an operator contact's password. This takes effect immediately " +
			"and signs that person out of the operator portal."},

	{PermApplicationsRead, "applications", TierRead,
		"See operators applying to join."},
	{PermApplicationsWrite, "applications", TierWrite,
		"Mark an application as contacted."},
	{PermApplicationsDecide, "applications", TierDanger,
		"Approve or reject an application. Approving creates the operator " +
			"and its portal login; rejecting is final."},

	{PermUsersRead, "customers", TierRead,
		"See customers, their cards and what they have spent. Never their codes."},

	{PermSupportRead, "support", TierRead, "Read the support queue and tickets."},
	{PermSupportWrite, "support", TierWrite,
		"Reply to tickets and change their status."},

	{PermNotificationsSend, "notifications", TierWrite,
		"Send a notification to customers. This reaches real phones and " +
			"cannot be recalled."},

	{PermFinanceRead, "finance", TierRead,
		"See revenue, what each operator costs, and the margin on every " +
			"package. This is the one screen that shows what the company " +
			"makes, and what every operator is paid."},

	{PermStatementsRead, "statements", TierRead,
		"See operator statements and what we owe."},
	{PermStatementsWrite, "statements", TierWrite,
		"Issue a statement to an operator, correct one, and record that it " +
			"was paid."},

	{PermPackagesRead, "packages", TierRead,
		"See the package catalogue and its prices."},
	{PermPackagesWrite, "packages", TierWrite,
		"Create packages and set their prices."},
	{PermPackagesRetire, "packages", TierDanger,
		"Retire a package. It disappears from the app for every customer at " +
			"once, and cards already bought from it keep working."},
}

// AllPermissionEntries returns the catalogue in grid order, for the admin UI.
func AllPermissionEntries() []PermissionEntry { return permissionCatalogue }

// KnownPermission reports whether s is a key this codebase actually enforces.
//
// Used when an admin saves a set: a typo, or a key left over from a dashboard
// build older than the server, is refused rather than stored. A stored key
// nothing checks is a permission that looks granted and is not.
func KnownPermission(s string) bool {
	for _, p := range permissionCatalogue {
		if string(p.Key) == s {
			return true
		}
	}
	return false
}

// AllPermissions returns every key, sorted, for the admin UI.
func AllPermissions() []string {
	out := make([]string, 0, len(permissionCatalogue))
	for _, p := range permissionCatalogue {
		out = append(out, string(p.Key))
	}
	sort.Strings(out)
	return out
}

// RequirePermission refuses a staff member who has not been granted one.
//
// ─── How this sits next to RequireAnyRole ────────────────────────────────
//
// It refines, it does not replace. A route still declares the role that may
// reach it at all; this narrows which staff within that role may. So a route
// reads
//
//	staff(perm(PermRoutersWrite)(handler))
//
// and both gates have to open. Keeping the role check means removing this
// wrapper cannot accidentally expose an admin-only route to staff — the worst
// case of a mistake here is a staff member keeping access they already had.
//
// ─── Why admin bypasses ──────────────────────────────────────────────────
//
// An admin passes without consulting the table at all. If admins held rows,
// the last admin could be stripped of `staff.permissions` and then nobody
// could grant it back without a database console. The bypass is one `if`,
// here, where anybody reading the middleware sees it.
//
// ─── Why a lookup per request is acceptable ──────────────────────────────
//
// It is one indexed primary-key probe on a table with a handful of rows per
// staff member, and it runs only on /v1/admin routes — the dashboard, used by
// a few people, not the customer API. Caching it would mean a revoked
// permission staying live for the length of the cache, which is the wrong
// thing to be approximate about.
func RequirePermission(store interface {
	HasPermission(ctx context.Context, userID uuid.UUID, permission string) (bool, error)
}, log *slog.Logger, perm Permission) func(http.Handler) http.Handler {

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()

			// An admin is allowed everything, by role, without a lookup.
			if RoleOf(ctx) == "admin" {
				next.ServeHTTP(w, r)
				return
			}

			userID := UserIDOf(ctx)
			if userID == uuid.Nil {
				// No token, or one without a subject. RequireAnyRole should
				// already have refused this; failing closed again costs
				// nothing and means the order of wrappers cannot create a
				// hole.
				Fail(w, r, Forbidden, "This account cannot do that.")
				return
			}

			ok, err := store.HasPermission(ctx, userID, string(perm))
			if err != nil {
				// A database error is not a refusal to be explained to the
				// user, and it must not read as "you lack permission" — that
				// sends somebody to ask an admin for access they already have.
				FailInternal(w, r, log, err)
				return
			}
			if !ok {
				// Named, so the dashboard can tell the person which
				// permission they are missing rather than showing a blank
				// Forbidden. It leaks only the name of a capability, which
				// every staff member can already see in the catalogue.
				log.Info("refused for a missing permission",
					slog.String("user", userID.String()),
					slog.String("permission", string(perm)))

				FailWith(w, r, Forbidden,
					"You do not have permission to do that.",
					map[string]string{"permission": string(perm)})
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// ─── Proving the catalogue is not decoration ─────────────────────────────

// permissionsInUse records every key a route was actually registered with.
//
// It exists for one test. The header of this file warns that "a key that
// cannot be enforced is worse than a missing one: it reads as a decision
// that has been made" — a permission in the catalogue that no route checks
// appears in the admin's grid, gets ticked for a colleague, and silently
// grants nothing.
//
// That was a comment asking to be believed. This makes it checkable: the
// registration writes here, and TestEveryPermissionGuardsARoute reads it.
//
// Written during Register, which runs once per server at startup — and
// several times in a test binary, which is why it is a union behind a mutex
// rather than a plain map.
var permissionsInUse = struct {
	sync.Mutex
	keys map[Permission]bool
}{keys: map[Permission]bool{}}

func notePermissionInUse(p Permission) {
	permissionsInUse.Lock()
	defer permissionsInUse.Unlock()
	permissionsInUse.keys[p] = true
}

// PermissionsInUse returns the keys that guard a registered route.
func PermissionsInUse() map[Permission]bool {
	permissionsInUse.Lock()
	defer permissionsInUse.Unlock()

	out := make(map[Permission]bool, len(permissionsInUse.keys))
	for k, v := range permissionsInUse.keys {
		out[k] = v
	}
	return out
}
