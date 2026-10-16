package api

import (
	"context"
	"log/slog"
	"net/http"
	"sort"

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
	PermOperatorsRead     Permission = "operators.read"
	PermSitesRead         Permission = "sites.read"
	PermSitesWrite        Permission = "sites.write"
	PermRoutersRead       Permission = "routers.read"
	PermRoutersWrite      Permission = "routers.write"
	PermPackagesRead      Permission = "packages.read"
	PermUsersRead         Permission = "users.read"
	PermSupportRead       Permission = "support.read"
	PermSupportWrite      Permission = "support.write"
	PermStatementsRead    Permission = "statements.read"
	PermApplicationsRead  Permission = "applications.read"
	PermApplicationsWrite Permission = "applications.write"

	// Sending a message to customers. Not in the migration's backfill, and
	// deliberately so: nobody has it until an admin decides who, because
	// unlike every other permission here this one reaches people outside the
	// company and cannot be taken back once it has.
	PermNotificationsSend Permission = "notifications.send"
)

// permissionCatalogue is every key the admin UI may offer, with the sentence
// it shows beside the checkbox.
//
// The description is part of the contract, not decoration. An admin ticking
// `routers.write` is handing somebody the RADIUS shared secret for every
// site that person enrols, and a box labelled only "routers.write" does not
// say that.
var permissionCatalogue = []struct {
	Key         Permission
	Group       string
	Description string
}{
	{PermOperatorsRead, "Operators", "See operators, their sites and their rates."},

	{PermSitesRead, "Sites", "See sites."},
	{PermSitesWrite, "Sites", "Create and change sites."},

	{PermRoutersRead, "Routers", "See routers and their status."},
	{PermRoutersWrite, "Routers",
		"Enrol routers, confirm them and take them live. The enrolment " +
			"response contains the RADIUS shared secret and the tunnel " +
			"preshared key in the clear."},

	{PermPackagesRead, "Packages", "See the package catalogue and its prices."},

	{PermUsersRead, "Customers",
		"See customers, their cards and what they have spent. Never their codes."},

	{PermSupportRead, "Support", "Read the support queue and tickets."},
	{PermSupportWrite, "Support", "Reply to tickets and change their status."},

	{PermStatementsRead, "Statements", "See operator statements and what we owe."},

	{PermApplicationsRead, "Applications", "See operators applying to join."},
	{PermApplicationsWrite, "Applications", "Approve or reject applications."},

	{PermNotificationsSend, "Notifications",
		"Send a notification to customers. This reaches real phones and " +
			"cannot be recalled."},
}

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
