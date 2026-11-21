package provision

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func goodConfig() RouterConfig {
	return RouterConfig{
		NASIdentifier:   "R7",
		RouterOSVersion: "7.14.2",

		TunnelIP:   netip.MustParseAddr("10.77.0.9"),
		ListenPort: 13231,
		// Obviously fake, on purpose. Test data must never be real
		// operational values — the first version of this file used the
		// actual server public key out of the old enrolment script.
		ServerPublicKey: "TESTKEYTESTKEYTESTKEYTESTKEYTESTKEYTESTKEY0=",
		PresharedKey:    "TESTPSKTESTPSKTESTPSKTESTPSKTESTPSKTESTPSK0=",
		ServerEndpoint:  "aaa.netlinks.dev:51820",
		ServerTunnelIP:  netip.MustParseAddr("10.77.0.1"),

		RADIUSServers: []netip.Addr{netip.MustParseAddr("10.77.0.1")},
		RADIUSSecret:  "a-secret-that-must-never-be-stored",
		Realm:         "nl",

		RADIUSTimeout:   3 * time.Second,
		InterimInterval: time.Minute,

		Garden: BuildGarden("api.netlinks.dev", "cdn.netlinks.dev", "netlinks.dev",
			[]string{"jawali.com.ye"},
			[]netip.Prefix{netip.MustParsePrefix("203.0.113.10/32")}),

		Revision: 12,
	}
}

func render(t *testing.T, c RouterConfig) string {
	t.Helper()
	out, err := Render(c)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	return out
}

func mustContain(t *testing.T, s string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(s, w) {
			t.Errorf("config is missing:\n  %s", w)
		}
	}
}

// ─── The settings that are not optional ──────────────────────────────────

// Our server is about 150 ms from Yemen and MikroTik's default is 300 ms.
// Without this the router gives up and asks again, and the customer sees the
// login page fail even though we answered correctly.
func TestRADIUSTimeoutIsWritten(t *testing.T) {
	out := render(t, goodConfig())
	mustContain(t, out, "timeout=3s")
}

func TestShortRADIUSTimeoutIsRefused(t *testing.T) {
	c := goodConfig()
	c.RADIUSTimeout = 300 * time.Millisecond

	if _, err := Render(c); err == nil {
		t.Error("a 300ms timeout was accepted. Against a server 150ms away " +
			"it produces login failures that look random.")
	}
}

// Without this, nothing we decide can reach a customer who is already
// connected: not a finished quota, not a disabled card, not a rotated code.
func TestCoAIsEnabled(t *testing.T) {
	out := render(t, goodConfig())
	mustContain(t, out, "/radius incoming set accept=yes port=3799")
}

// CHAP would force the server to know the real code, so the code could not
// be stored as a hash and a copy of the database would be working vouchers.
func TestPAPOnly(t *testing.T) {
	out := render(t, goodConfig())

	// Check the directive itself, not the word anywhere in the file. The
	// first version of this test failed on its own explanatory comment.
	var loginBy string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(line, "login-by="); ok {
			loginBy = strings.TrimSuffix(strings.TrimSpace(after), `\`)
			loginBy = strings.TrimSpace(loginBy)
		}
	}

	if loginBy != "http-pap" {
		t.Errorf("login-by is %q, want exactly http-pap. Anything else "+
			"means the code cannot be stored as a hash.", loginBy)
	}

	// A MAC cookie would let a device reconnect without the code at all,
	// which defeats one code / one device. It must be switched off.
	mustContain(t, out, "add-mac-cookie=no")
}

func TestAccountingIsOn(t *testing.T) {
	out := render(t, goodConfig())
	mustContain(t,
		out,
		"use-radius=yes",
		"radius-accounting=yes",
		"radius-interim-update=1m",
	)
}

// This becomes NAS-Identifier, which is how a session is credited to the
// right operator. If it is wrong the money goes to the wrong person.
func TestIdentityIsSet(t *testing.T) {
	out := render(t, goodConfig())
	mustContain(t, out, `/system identity set name="R7"`)
}

// ─── Isolation ───────────────────────────────────────────────────────────

// One compromised shop router must not be able to reach another.
func TestRoutersCannotReachEachOther(t *testing.T) {
	out := render(t, goodConfig())

	mustContain(t, out,
		"allowed-address=10.77.0.1/32", // only our server
		"add chain=input in-interface=\"wg-netlink\" action=drop",
	)

	if !strings.Contains(out, "src-address=10.77.0.1 action=accept") {
		t.Error("the AAA server is not explicitly allowed; the drop rule " +
			"would block RADIUS as well")
	}
}

// ─── Walled garden ───────────────────────────────────────────────────────

// PRD.md calls this the number one risk to launch. If it is wrong,
// customers at this site cannot buy anything and nobody finds out.
func TestWalledGardenIsWritten(t *testing.T) {
	out := render(t, goodConfig())

	mustContain(t, out,
		`add dst-host="api.netlinks.dev" action=allow`,
		`add dst-host="cdn.netlinks.dev" action=allow`,
		`add dst-host="jawali.com.ye" action=allow`,
		"add dst-address=203.0.113.10/32 action=accept",
	)
}

// The same inputs must always produce the same config, or every run looks
// like a change and the drift check becomes noise people learn to ignore.
func TestGardenOrderIsStable(t *testing.T) {
	a := BuildGarden("api.netlinks.dev", "cdn.netlinks.dev", "netlinks.dev",
		[]string{"z.com", "a.com", "m.com"}, nil)
	b := BuildGarden("api.netlinks.dev", "cdn.netlinks.dev", "netlinks.dev",
		[]string{"m.com", "z.com", "a.com"}, nil)

	if strings.Join(a.Hosts, ",") != strings.Join(b.Hosts, ",") {
		t.Errorf("order differs:\n  %v\n  %v", a.Hosts, b.Hosts)
	}
}

func TestGardenRemovesDuplicates(t *testing.T) {
	g := BuildGarden("api.netlinks.dev", "", "", []string{"api.netlinks.dev", "a.com", "a.com"}, nil)

	seen := map[string]int{}
	for _, h := range g.Hosts {
		seen[h]++
	}
	for h, n := range seen {
		if n > 1 {
			t.Errorf("%q appears %d times", h, n)
		}
	}
}

// A router whose garden is empty must never go live: customers there could
// not buy, and the failure is completely silent.
func TestEmptyGardenIsDetectable(t *testing.T) {
	if !(Garden{}).Empty() {
		t.Error("an empty garden did not report itself as empty")
	}
	if goodConfig().Garden.Empty() {
		t.Error("a real garden reported itself as empty")
	}
}

// ─── Safety ──────────────────────────────────────────────────────────────

// It is the operator's router. We remove and rewrite only what we own.
func TestOnlyOurOwnRulesAreRemoved(t *testing.T) {
	out := render(t, goodConfig())

	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "remove ") {
			continue
		}
		if !strings.Contains(line, `comment="NetLink"`) {
			t.Errorf("a remove is not limited to our own rules:\n  %s", line)
		}
	}
}

// Applying the same config to a router that already has it must change
// nothing, so a retry after a dropped connection is free.
func TestSafeToRunTwice(t *testing.T) {
	out := render(t, goodConfig())

	// Every section we own removes before it adds.
	for _, section := range []string{
		"/interface wireguard peers",
		"/ip address",
		"/ip firewall filter",
		"/radius",
		"/ip hotspot walled-garden",
	} {
		i := strings.Index(out, section+"\n")
		if i < 0 {
			t.Errorf("section %q is missing", section)
			continue
		}
		rest := out[i:]
		add := strings.Index(rest, "\nadd ")
		rem := strings.Index(rest, "\nremove ")
		if rem < 0 || (add >= 0 && add < rem) {
			t.Errorf("section %q adds before it removes; running twice "+
				"would create duplicates", section)
		}
	}
}

// The interface holds this router's private key, which has never left the
// device. Recreating it would lose the key and force a re-enrolment.
func TestWireGuardInterfaceIsNotRecreated(t *testing.T) {
	out := render(t, goodConfig())

	if strings.Contains(out, `remove [find name="wg-netlink"]`) {
		t.Error("the config removes the WireGuard interface. That destroys " +
			"the router's private key.")
	}
	mustContain(t, out, `:if ([:len [find name="wg-netlink"]] = 0) do={`)
}

// ─── Secrets ─────────────────────────────────────────────────────────────

// config_revisions keeps every config ever sent to every router. Without
// redaction that table would be a list of every RADIUS secret and pre-shared
// key in the country, in plain text, kept forever.
func TestRedactRemovesSecrets(t *testing.T) {
	c := goodConfig()
	out := render(t, c)

	if !strings.Contains(out, c.RADIUSSecret) {
		t.Fatal("setup: the secret is not in the rendered config")
	}

	safe := Redact(out)

	for _, secret := range []string{c.RADIUSSecret, c.PresharedKey} {
		if strings.Contains(safe, secret) {
			t.Errorf("a secret survived redaction: %q", secret)
		}
	}
	mustContain(t, safe, `secret="***"`, `preshared-key="***"`)

	// The public key is not a secret and must stay, so a diff is readable.
	if !strings.Contains(safe, c.ServerPublicKey) {
		t.Error("the public key was redacted; it is not a secret and " +
			"removing it makes diffs useless")
	}
}

func TestRedactHandlesUnquotedValues(t *testing.T) {
	got := Redact("add secret=plaintextvalue address=10.77.0.1")
	if strings.Contains(got, "plaintextvalue") {
		t.Errorf("unquoted secret survived: %s", got)
	}
	if !strings.Contains(got, "address=10.77.0.1") {
		t.Errorf("redaction ate the rest of the line: %s", got)
	}
}

// ─── Versions ────────────────────────────────────────────────────────────

// RouterOS 6 has no WireGuard, and RADIUS must not cross the public internet
// in the clear. Such a router has to be upgraded before it can be enrolled.
func TestRouterOS6IsRefused(t *testing.T) {
	c := goodConfig()
	c.RouterOSVersion = "6.49.10"

	_, err := Render(c)
	if !errors.Is(err, ErrNeedsV7) {
		t.Errorf("err = %v, want ErrNeedsV7", err)
	}
}

func TestRouterOS7IsAccepted(t *testing.T) {
	for _, v := range []string{"7.0", "7.14.2", "7.16", "8.0"} {
		c := goodConfig()
		c.RouterOSVersion = v
		if _, err := Render(c); err != nil {
			t.Errorf("version %q was refused: %v", v, err)
		}
	}
}

// ─── Required fields ─────────────────────────────────────────────────────

func TestMissingFieldsAreRefused(t *testing.T) {
	cases := map[string]func(*RouterConfig){
		"no NAS identifier": func(c *RouterConfig) { c.NASIdentifier = "" },
		"no tunnel address": func(c *RouterConfig) { c.TunnelIP = netip.Addr{} },
		"no server key":     func(c *RouterConfig) { c.ServerPublicKey = "" },
		"no endpoint":       func(c *RouterConfig) { c.ServerEndpoint = "" },
		"no RADIUS server":  func(c *RouterConfig) { c.RADIUSServers = nil },
		"no RADIUS secret":  func(c *RouterConfig) { c.RADIUSSecret = "" },
	}

	for name, brk := range cases {
		t.Run(name, func(t *testing.T) {
			c := goodConfig()
			brk(&c)
			if _, err := Render(c); err == nil {
				t.Error("accepted an incomplete config")
			}
		})
	}
}

// ─── Two RADIUS servers ──────────────────────────────────────────────────

// Adding a second AAA server must be a config change, not a redesign.
// RADIUS fails over between servers by itself — which is also why a load
// balancer must never be put in front of it.
func TestSecondRADIUSServerIsJustAnotherEntry(t *testing.T) {
	c := goodConfig()
	c.RADIUSServers = append(c.RADIUSServers, netip.MustParseAddr("10.77.0.2"))

	out := render(t, c)

	mustContain(t, out,
		"add service=hotspot address=10.77.0.1",
		"add service=hotspot address=10.77.0.2",
		"src-address=10.77.0.1 action=accept",
		"src-address=10.77.0.2 action=accept",
	)
}

func TestDurationFormat(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{3 * time.Second, "3s"},
		{time.Minute, "1m"},
		{15 * time.Minute, "15m"},
		{2 * time.Hour, "2h"},
		{90 * time.Second, "90s"},
	}
	for _, tc := range cases {
		if got := durationRouterOS(tc.d); got != tc.want {
			t.Errorf("durationRouterOS(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

// A route to the AAA server. This is the bug that cost a whole evening on a
// real router, so it gets a test.
//
// The tunnel address is a /32, so the only subnet the router can reach directly
// is itself. RouterOS does not turn a peer's allowed-address into a route the
// way wg-quick does, so without an explicit route the router has no way to
// reach the server at all.
//
// What made it expensive is that every signal said healthy: the tunnel
// handshook, `wg show` counters moved, the shared secret was right, the card was
// valid, and a simulated request on the server answered Access-Accept. The only
// symptom was a customer seeing "login failed".
func TestThereIsARouteToTheAAAServer(t *testing.T) {
	got := render(t, goodConfig())

	mustContain(t, got,
		`/ip route`,
		`add dst-address=10.77.0.1/32 gateway="wg-netlink" comment="NetLink"`,
	)

	// Only ours is removed, like everywhere else — an operator's own routes are
	// not ours to delete.
	if !strings.Contains(got, "/ip route\nremove [find comment=\"NetLink\"]") {
		t.Error("the route section does not scope its removal to NetLink routes")
	}
}

// A /32 route, not a wider one. The old prototype also used 10.77.0.0/24, so a
// router migrating from it has both tunnels claiming that range. Naming exactly
// one destination means the two cannot fight over the rest of it.
func TestTheRouteNamesOneAddressNotTheWholeRange(t *testing.T) {
	got := render(t, goodConfig())

	for _, wider := range []string{
		`dst-address=10.77.0.0/24 gateway="wg-netlink"`,
		`dst-address=10.77.0.1/24 gateway="wg-netlink"`,
		`dst-address=0.0.0.0/0 gateway="wg-netlink"`,
	} {
		if strings.Contains(got, wider) {
			t.Errorf("the config routes %s through the tunnel, which can collide "+
				"with another tunnel on the same router", wider)
		}
	}
}

// Every RADIUS server needs its own route, not just the first. A second AAA
// server that cannot be reached is a failover that silently does not work.
func TestEveryRADIUSServerGetsARoute(t *testing.T) {
	c := goodConfig()
	c.RADIUSServers = []netip.Addr{
		netip.MustParseAddr("10.77.0.1"),
		netip.MustParseAddr("10.77.0.250"),
	}

	got := render(t, c)

	mustContain(t, got,
		`add dst-address=10.77.0.1/32 gateway="wg-netlink" comment="NetLink"`,
		`add dst-address=10.77.0.250/32 gateway="wg-netlink" comment="NetLink"`,
	)
}
