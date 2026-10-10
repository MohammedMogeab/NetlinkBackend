package api

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Every endpoint the phone app calls must exist on this server.
//
// ─── Why this test exists ────────────────────────────────────────────────
//
// For most of this project's life the app called 54 endpoints and the server
// served 18, and nobody noticed. Not because it was subtle — because every
// list screen in the app is written as `query.data ?? []`, so a 404 renders as
// an empty list. Activity said "no transactions", the bell said zero, Support
// offered a search that could never match, and My Devices said nothing else
// was signed in. All of them statements about the customer's own data, made on
// the strength of a request that never succeeded.
//
// Thirty-six missing endpoints were eventually found by reading the two
// codebases side by side. This test is that reading, automated, so the next
// one fails the build instead of shipping as an empty screen.
//
// ─── Why it is allowed to skip ───────────────────────────────────────────
//
// The app is a different repository. In CI only one of the two is checked out,
// so this skips when it cannot find client.ts rather than failing — a test
// that fails for being unable to look is a test people delete.
//
// That is a real hole: it means the check runs on a developer's machine and
// not in CI. Closing it properly needs the contract published somewhere both
// repositories can see — an OpenAPI document generated from the mux, which
// openapi.yaml at the repository root is the beginning of.

// notBuiltYet are endpoints the app calls on purpose that this server does not
// serve, each with the reason.
//
// This list exists so the test can fail for anything NOT on it. A test that is
// permanently red is a test people stop reading, and then it is worth less
// than no test — so a known gap is declared here, with why, and a NEW gap
// breaks the build.
//
// Every entry is a screen that renders as empty or errors in the app today.
// The list should only ever get shorter. Delete it when it does.
var notBuiltYet = map[string]string{
	"POST /packages/quote": "The custom-package builder. PRD §4 makes it a " +
		"core product decision — Yemeni buying is amount-led — but there is " +
		"no price-per-GB rule anywhere in the schema, and inventing what the " +
		"business charges per gigabyte is not a decision code should make. " +
		"orders.quote_id and its CHECK have been waiting since migration 0005; " +
		"there is no quotes table behind them.",

	"GET /packages/code-availability": "Same screen, same blocker: it checks " +
		"whether a customer's chosen NL- code is free while they build a " +
		"custom package.",

	"POST /orders/{id}/refresh-payment": "The poll for 'has the wallet " +
		"confirmed yet'. Needs a payment provider to confirm anything — every " +
		"wallet in payment_handlers.go is returned disabled, because none has " +
		"an agreement. No screen calls this yet either.",
}

// appClientPaths are the places client.ts might be, relative to this package.
var appClientPaths = []string{
	filepath.Join("..", "..", "..", "NetLink", "src", "shared", "api", "client.ts"),
	filepath.Join("..", "..", "..", "netlink", "src", "shared", "api", "client.ts"),
}

// call matches http.get<T>('/path'), http.post(`/path/${id}`, body) and the
// rest. The verb, the quote style and an optional generic all vary.
var callPattern = regexp.MustCompile(
	"http\\.(get|post|patch|put|del)\\s*(?:<[^>]*>)?\\s*\\(\\s*([`'\"])([^`'\"]*)[`'\"]")

var verbOf = map[string]string{
	"get": "GET", "post": "POST", "patch": "PATCH", "put": "PUT", "del": "DELETE",
}

// interpolation is a ${...} in a template literal, which is always an id.
var interpolation = regexp.MustCompile(`\$\{[^}]*\}`)

func TestEveryEndpointTheAppCallsExists(t *testing.T) {
	src, path := readAppClient(t)

	served := servedRoutes()

	var missing []string
	seen := map[string]bool{}

	for _, m := range callPattern.FindAllStringSubmatch(src, -1) {
		verb, raw := verbOf[m[1]], m[3]

		// A path built from a variable rather than written out. Nothing can be
		// checked about it here, and guessing would produce false failures.
		if !strings.HasPrefix(raw, "/") {
			continue
		}

		p := interpolation.ReplaceAllString(raw, "{id}")
		p = strings.SplitN(p, "?", 2)[0]
		p = strings.TrimRight(p, "/")

		key := verb + " " + p
		if seen[key] {
			continue
		}
		seen[key] = true

		if !served[key] {
			if _, known := notBuiltYet[key]; !known {
				missing = append(missing, key)
			}
		}
	}

	// And the other direction: an entry on the list that now exists should be
	// removed from it, or the list slowly becomes a lie about what is missing.
	var stale []string
	for key := range notBuiltYet {
		if served[key] {
			stale = append(stale, key)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("notBuiltYet lists %d endpoint(s) that this server now "+
			"serves:\n\n  %s\n\nDelete them from the list. A list of known "+
			"gaps that includes things that are no longer missing stops being "+
			"worth reading.", len(stale), strings.Join(stale, "\n  "))
	}

	if len(seen) == 0 {
		t.Fatalf("no endpoint calls were found in %s. The pattern this test "+
			"matches has probably stopped matching how client.ts is written, "+
			"which makes this test pass for the wrong reason.", path)
	}

	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("%d of the %d endpoints the app calls do not exist on this "+
			"server:\n\n  %s\n\n"+
			"Every one of these renders in the app as an EMPTY SCREEN, not as "+
			"an error, because the screens read `query.data ?? []`. That is how "+
			"thirty-six of these went unnoticed for months.\n\n"+
			"If one of them is deliberately not built yet, say so here rather "+
			"than leaving the app to render a lie.",
			len(missing), len(seen), strings.Join(missing, "\n  "))
	}

	t.Logf("%d endpoints called, %d served, %d declared not-built-yet",
		len(seen), len(seen)-len(notBuiltYet), len(notBuiltYet))

	for route, why := range notBuiltYet {
		t.Logf("  not built: %s — %s", route, why)
	}
}

// readAppClient finds and reads the app's API client, or skips.
func readAppClient(t *testing.T) (src, path string) {
	t.Helper()

	for _, p := range appClientPaths {
		b, err := os.ReadFile(p)
		if err == nil {
			return string(b), p
		}
	}

	t.Skipf("the phone app was not found next to this repository, so the "+
		"contract cannot be checked. Looked in:\n  %s",
		strings.Join(appClientPaths, "\n  "))
	return "", ""
}

// servedRoutes builds the set of patterns this server registers, by reading
// the source of this package.
//
// Reading the source rather than building a mux, because building one needs
// every handler's dependencies — a database, the code keys, an enroller — and a
// test that needs all of those to answer "is this route registered" would be
// skipped as often as it ran.
//
// The cost is that it sees a route registered in a string literal and nothing
// else. That is how every route in this package is registered, and a test that
// proves the literals match is still the test that was missing.
func servedRoutes() map[string]bool {
	out := map[string]bool{}

	routePattern := regexp.MustCompile(
		`"(GET|POST|PUT|PATCH|DELETE)\s+(/v1/[^"]*)"`)

	entries, err := os.ReadDir(".")
	if err != nil {
		return out
	}

	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		b, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		for _, m := range routePattern.FindAllStringSubmatch(string(b), -1) {
			p := strings.TrimPrefix(m[2], "/v1")
			p = strings.TrimRight(p, "/")
			// Any wildcard name counts as {id}: the app writes ${cardId} and
			// the server writes {id}, and they mean the same position.
			p = regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(p, "{id}")
			out[m[1]+" "+p] = true
		}
	}
	return out
}

// And the reverse, as information rather than a failure.
//
// A route the app does not call is not a bug: the admin API, the operator
// portal and the AAA surface are all reached by something other than the phone.
// It is logged because an endpoint nobody calls is worth noticing — it is
// either for a client that does not exist yet, or it is dead.
func TestWhichServerRoutesTheAppDoesNotCall(t *testing.T) {
	src, _ := readAppClient(t)

	called := map[string]bool{}
	for _, m := range callPattern.FindAllStringSubmatch(src, -1) {
		raw := m[3]
		if !strings.HasPrefix(raw, "/") {
			continue
		}
		p := interpolation.ReplaceAllString(raw, "{id}")
		p = strings.SplitN(p, "?", 2)[0]
		called[verbOf[m[1]]+" "+strings.TrimRight(p, "/")] = true
	}

	var unused []string
	for route := range servedRoutes() {
		if !called[route] {
			unused = append(unused, route)
		}
	}
	sort.Strings(unused)

	t.Logf("%d routes are not called by the phone app (the admin API, the "+
		"operator portal and the anonymous surface):\n  %s",
		len(unused), strings.Join(unused, "\n  "))
}
