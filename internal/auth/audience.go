package auth

// An audience is which front door a session was minted at.
//
// ─── Why ─────────────────────────────────────────────────────────────────
//
// There has only ever been one door. Every role signs in at POST
// /v1/auth/login and receives the same kind of token; the role on it then
// decides what it may reach. That stops a customer from reading the admin API
// — RequireAnyRole does it — but it says nothing about the other direction,
// and the other direction is where the damage is.
//
// A staff member who signs into the phone app leaves a staff token on a phone.
// Staff may enrol routers, and POST /v1/admin/routers answers with the RADIUS
// shared secret and the tunnel preshared key in the clear. So a lost phone is
// a lost router fleet, reached through a sign-in screen that account was never
// meant to use. It is not hypothetical: it is how this was found.
//
// The audience is minted into the access token and stored on the refresh token,
// so it cannot be changed later — not by refreshing, not by waiting. Whatever
// role it carries, the token on a phone is an app token, and an app token is
// worth nothing against /v1/admin/.
//
// ─── What this is not ────────────────────────────────────────────────────
//
// It is not a wall against somebody who knows a staff password. They can ask
// for a console token directly and get one. It bounds what a *stolen device*
// is worth, which is a different problem and a likelier one.
//
// ─── Where the policy came from ──────────────────────────────────────────
//
// migrations/0019 already wrote it down, in a comment, enforced nowhere:
//
//	customer and supplier are the app's roles; staff and admin are ours;
//	operator is one login per operator, reaching only /v1/operator/
//
// This file is that sentence, as code.

const (
	// AudienceApp is the phone app: customers, and suppliers, who have their
	// own tab stack in it (RootNavigator's SupplierTab).
	AudienceApp = "app"

	// AudienceConsole is the team dashboard at admin.netlinks.dev, and
	// netlinkctl, which talks to the same routes.
	AudienceConsole = "console"

	// AudienceOperator is the operator portal served under /operator/.
	AudienceOperator = "operator"
)

// audienceRoles is the whole policy, in one place, so it cannot be half
// changed.
//
// A map of lists and not a hierarchy, for the reason RequireAnyRole gives:
// "admin implies staff" reads as obvious right up to the one route where it
// must not, and that is the route somebody will rely on the implication at.
//
// Every role appears under exactly one audience. TestEveryRoleHasExactlyOneHome
// holds that true, because AudienceFor would otherwise return an arbitrary one
// of two answers depending on map iteration order.
var audienceRoles = map[string][]string{
	AudienceApp:      {"customer", "supplier"},
	AudienceConsole:  {"staff", "admin"},
	AudienceOperator: {"operator"},
}

// KnownAudience reports whether s names an audience at all.
//
// Separate from Allows so a client sending a typo can be told it sent a typo,
// rather than being told its perfectly good account is not allowed in.
func KnownAudience(s string) bool {
	_, ok := audienceRoles[s]
	return ok
}

// Allows reports whether a role may hold a token for this audience.
//
// An unknown audience or an unknown role is false. A typo must shut a door,
// never open one.
func Allows(audience, role string) bool {
	if role == "" {
		return false
	}
	for _, r := range audienceRoles[audience] {
		if r == role {
			return true
		}
	}
	return false
}

// AudienceFor names the one audience a role belongs to, or "" for a role that
// belongs to none.
//
// Two callers, both of which need the answer to be a single value: the message
// that tells somebody at the wrong door which door is theirs, and the reading
// of a pre-audience token (see Issuer.Verify).
func AudienceFor(role string) string {
	for aud, roles := range audienceRoles {
		for _, r := range roles {
			if r == role {
				return aud
			}
		}
	}
	return ""
}
