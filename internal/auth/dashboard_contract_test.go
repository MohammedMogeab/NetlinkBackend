package auth_test

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
)

// The dashboard reads the access token to decide what to draw.
//
// web/src/lib/auth.tsx pulls `u` and `r` out of the payload so the sidebar knows
// whether to show the audit link. It cannot verify the signature — the key is
// here, which is the point of a signature — so it only reads.
//
// That makes the token's shape a contract with a TypeScript file that no Go
// compiler checks. This test is the check: it does exactly what the browser
// does, against a token this issuer really produces. If the format moves, this
// fails here rather than as an empty sidebar nobody can explain.
//
// Note it is two parts, not three. Access() uses its own format rather than a
// JWT, deliberately — see the comment there about "alg: none".
func TestTheDashboardCanReadAnAccessToken(t *testing.T) {
	iss, err := auth.NewIssuer([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}

	id := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	token, _, err := iss.Access(id, "admin", auth.AudienceConsole, "")
	if err != nil {
		t.Fatal(err)
	}

	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		t.Fatalf("token has %d parts, want 2 — the dashboard reads parts[0] as the payload",
			len(parts))
	}

	// base64url without padding, which atob() in a browser will not take as-is.
	b64 := strings.NewReplacer("-", "+", "_", "/").Replace(parts[0])
	for len(b64)%4 != 0 {
		b64 += "="
	}

	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatalf("the dashboard cannot decode the payload: %v", err)
	}

	var claims struct {
		U string `json:"u"`
		R string `json:"r"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatalf("the dashboard cannot parse the claims: %v", err)
	}

	if claims.U != id.String() {
		t.Errorf("user id read as %q, want %q", claims.U, id)
	}
	if claims.R != "admin" {
		t.Errorf("role read as %q, want %q", claims.R, "admin")
	}
}
