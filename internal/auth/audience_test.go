package auth

import (
	"testing"

	"github.com/google/uuid"
)

// The policy table itself.
//
// These read like restatements of audience.go, and that is the point: the
// table is the whole security boundary, so a one-word edit to it should break
// a test that names what the word meant.

func TestWhoMaySignInWhere(t *testing.T) {
	cases := []struct {
		audience string
		role     string
		allowed  bool
	}{
		// The app. Suppliers belong here with customers: they have their own
		// tab stack in it and they buy from the same catalogue.
		{AudienceApp, "customer", true},
		{AudienceApp, "supplier", true},

		// The three that must not. This is the whole reason the file exists —
		// a staff token on a phone is a lost router fleet.
		{AudienceApp, "staff", false},
		{AudienceApp, "admin", false},
		{AudienceApp, "operator", false},

		{AudienceConsole, "staff", true},
		{AudienceConsole, "admin", true},
		{AudienceConsole, "customer", false},
		{AudienceConsole, "supplier", false},
		{AudienceConsole, "operator", false},

		{AudienceOperator, "operator", true},
		{AudienceOperator, "admin", false},
		{AudienceOperator, "staff", false},
		{AudienceOperator, "customer", false},

		// Nonsense shuts the door rather than opening it.
		{"", "admin", false},
		{"APP", "customer", false},
		{"app", "", false},
		{"app", "root", false},
		{"console", "Admin", false},
	}

	for _, c := range cases {
		if got := Allows(c.audience, c.role); got != c.allowed {
			t.Errorf("Allows(%q, %q) = %v, want %v",
				c.audience, c.role, got, c.allowed)
		}
	}
}

// AudienceFor returns one value, and ranges over a map to find it. If a role
// were ever listed under two audiences the answer would depend on map
// iteration order — so it would be right most of the time, which is the worst
// way for this to be wrong.
func TestEveryRoleHasExactlyOneHome(t *testing.T) {
	seen := map[string]string{}
	for aud, roles := range audienceRoles {
		for _, r := range roles {
			if first, dup := seen[r]; dup {
				t.Errorf("role %q is listed under both %q and %q; "+
					"AudienceFor would return an arbitrary one of them",
					r, first, aud)
			}
			seen[r] = aud
		}
	}

	// And the answer agrees with the table.
	for role, want := range seen {
		if got := AudienceFor(role); got != want {
			t.Errorf("AudienceFor(%q) = %q, want %q", role, got, want)
		}
	}

	if got := AudienceFor("nobody"); got != "" {
		t.Errorf("AudienceFor on an unknown role = %q, want empty", got)
	}
}

// Every role the database permits must be placed. migrations/0019 widened the
// CHECK to these five; a sixth added without a line in audienceRoles would be
// a role that can sign in nowhere, which is a confusing way to find out.
func TestEveryRoleInTheSchemaIsPlaced(t *testing.T) {
	for _, role := range []string{"customer", "supplier", "staff", "admin", "operator"} {
		if AudienceFor(role) == "" {
			t.Errorf("role %q belongs to no audience, so it cannot sign in "+
				"anywhere. Add it to audienceRoles in audience.go.", role)
		}
	}
}

func TestKnownAudience(t *testing.T) {
	for _, ok := range []string{AudienceApp, AudienceConsole, AudienceOperator} {
		if !KnownAudience(ok) {
			t.Errorf("KnownAudience(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "web", "App", "consoel", "mobile"} {
		if KnownAudience(bad) {
			t.Errorf("KnownAudience(%q) = true", bad)
		}
	}
}

// ─── The token carries it ────────────────────────────────────────────────

func TestAnAccessTokenRemembersItsAudience(t *testing.T) {
	iss := newIssuer(t)

	for _, aud := range []string{AudienceApp, AudienceConsole, AudienceOperator} {
		token, _, err := iss.Access(uuid.New(), "customer", aud, "")
		if err != nil {
			t.Fatalf("Access(%q): %v", aud, err)
		}

		_, _, got, _, err := iss.Verify(token)
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if got != aud {
			t.Errorf("token minted for %q verified as %q", aud, got)
		}
	}
}

// An audience is required, not defaulted. Every real caller arrives through
// Service.issue, which has already chosen one; an empty value means a new path
// forgot to, and minting a token whose reach nobody decided is worse than an
// error.
func TestAnAccessTokenCannotBeMintedWithoutAnAudience(t *testing.T) {
	iss := newIssuer(t)

	for _, bad := range []string{"", "web", "APP"} {
		if _, _, err := iss.Access(uuid.New(), "admin", bad, ""); err == nil {
			t.Errorf("Access with audience %q succeeded; it must refuse", bad)
		}
	}
}
