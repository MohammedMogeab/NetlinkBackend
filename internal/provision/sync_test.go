package provision_test

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/MohammedMogeab/NetlinkBackend/internal/provision"
)

// These need no database: rendering is pure. That is the point of splitting it
// out — wg-netlink.conf and clients.conf are the two files where one mistake
// takes every router offline at once, so they should be cheap to test hard.

func tunnel() provision.TunnelConfig {
	return provision.TunnelConfig{
		Address:    netip.MustParsePrefix("10.77.0.1/24"),
		ListenPort: 51820,
		PrivateKey: "cHJpdmF0ZUtleUZvclRlc3RpbmdPbmx5Tm90UmVhbDA9",
	}
}

func peer(name, key string, addr string) provision.Peer {
	return provision.Peer{
		Name:         name,
		PublicKey:    key,
		PresharedKey: "cHNrRm9yVGVzdGluZ09ubHlOb3RBUmVhbEtleUFBQT0=",
		Address:      netip.MustParseAddr(addr),
	}
}

func TestWireGuardConfigWithNoPeersIsStillValid(t *testing.T) {
	got, err := provision.RenderWireGuard(tunnel(), nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"[Interface]", "Address = 10.77.0.1/24", "ListenPort = 51820"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(got, "[Peer]") {
		t.Error("a peer appeared out of nowhere")
	}
	// SaveConfig would make wg-quick rewrite this file on shutdown, so a peer
	// added by hand survives one restart and vanishes at the next sync.
	if strings.Contains(got, "SaveConfig = true") {
		t.Error("SaveConfig is on; generated config would be overwritten by wg-quick")
	}
}

func TestEveryPeerGetsASingleAddressNotASubnet(t *testing.T) {
	peers := []provision.Peer{
		peer("Shop A", pubKey(1), "10.77.0.2"),
		peer("Shop B", pubKey(2), "10.77.0.3"),
	}

	got, err := provision.RenderWireGuard(tunnel(), peers)
	if err != nil {
		t.Fatal(err)
	}

	if n := strings.Count(got, "[Peer]"); n != 2 {
		t.Fatalf("%d peers rendered, want 2", n)
	}
	for _, want := range []string{"AllowedIPs = 10.77.0.2/32", "AllowedIPs = 10.77.0.3/32"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q", want)
		}
	}
	// AllowedIPs is access control as well as routing. Anything wider than /32
	// lets one router send traffic claiming to be another.
	for _, bad := range []string{"/24", "/16", "/0"} {
		if strings.Contains(got, "AllowedIPs = 10.77.0.2"+bad) {
			t.Errorf("a peer was given %s, which lets it impersonate other routers", bad)
		}
	}
}

// A router name is typed by an operator. It will contain spaces, quotes,
// braces and Arabic, and none of those belong in a FreeRADIUS client name.
func TestClientNamesSurviveAnOperatorsTyping(t *testing.T) {
	clients := []provision.Client{
		{Name: `مقهى "النور" {counter}`, Address: netip.MustParseAddr("10.77.0.2"), Secret: "aabbcc"},
		{Name: "Shop B\nsecret = injected", Address: netip.MustParseAddr("10.77.0.3"), Secret: "ddeeff"},
	}

	got, err := provision.RenderClients(clients)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"client r10-77-0-2 {", "client r10-77-0-3 {"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q", want)
		}
	}

	// The newline in the second name must not have become its own config line.
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "secret = injected") {
			t.Fatal("a router name injected a config line")
		}
	}
}

func TestTwoRoutersCannotCollideOnOneClientName(t *testing.T) {
	// Same address twice should never reach here — the database has a UNIQUE
	// constraint on allowed_ip — but FreeRADIUS takes the last definition of a
	// duplicated client silently, leaving the first unreachable with nothing
	// logged. Worth refusing rather than trusting the constraint alone.
	clients := []provision.Client{
		{Name: "Shop A", Address: netip.MustParseAddr("10.77.0.2"), Secret: "aa"},
		{Name: "Shop B", Address: netip.MustParseAddr("10.77.0.2"), Secret: "bb"},
	}

	if _, err := provision.RenderClients(clients); err == nil {
		t.Fatal("rendered two clients with the same name; the first would be silently unreachable")
	}
}

func TestClientsConfigWithNoRoutersIsStillValid(t *testing.T) {
	got, err := provision.RenderClients(nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "client ") && !strings.Contains(got, "# ") {
		t.Error("a client appeared out of nowhere")
	}
	if strings.Count(got, "client r") != 0 {
		t.Error("a client block was rendered for no routers")
	}
}

func TestAPeerWithoutARealKeyIsRefused(t *testing.T) {
	cases := map[string]provision.Peer{
		"short key":  {Name: "A", PublicKey: "KEY1", PresharedKey: "x", Address: netip.MustParseAddr("10.77.0.2")},
		"no psk":     {Name: "B", PublicKey: pubKey(3), PresharedKey: "", Address: netip.MustParseAddr("10.77.0.3")},
		"no address": {Name: "C", PublicKey: pubKey(4), PresharedKey: "x"},
		"newline in key": {
			Name:         "D",
			PublicKey:    pubKey(5)[:20] + "\nAllowedIPs = 0.0.0.0/0\n" + pubKey(5)[20:],
			PresharedKey: "x",
			Address:      netip.MustParseAddr("10.77.0.4"),
		},
	}

	for name, p := range cases {
		if _, err := provision.RenderWireGuard(tunnel(), []provision.Peer{p}); err == nil {
			t.Errorf("%s: rendered a peer that cannot work", name)
		}
	}
}

func TestTheTunnelConfigMustBeComplete(t *testing.T) {
	cases := map[string]provision.TunnelConfig{
		"no address": {ListenPort: 51820, PrivateKey: "k"},
		"no key":     {Address: netip.MustParsePrefix("10.77.0.1/24"), ListenPort: 51820},
		"no port":    {Address: netip.MustParsePrefix("10.77.0.1/24"), PrivateKey: "k"},
		"silly port": {Address: netip.MustParsePrefix("10.77.0.1/24"), ListenPort: 99999, PrivateKey: "k"},
	}

	for name, cfg := range cases {
		if _, err := provision.RenderWireGuard(cfg, nil); err == nil {
			t.Errorf("%s: rendered a tunnel that cannot start", name)
		}
	}
}

// Ordering has to be stable, or every sync produces a diff and nobody reads
// them any more.
func TestPeerOrderIsStable(t *testing.T) {
	peers := []provision.Peer{
		peer("C", pubKey(3), "10.77.0.9"),
		peer("A", pubKey(1), "10.77.0.2"),
		peer("B", pubKey(2), "10.77.0.5"),
	}
	provision.SortPeers(peers)

	got, err := provision.RenderWireGuard(tunnel(), peers)
	if err != nil {
		t.Fatal(err)
	}

	first := strings.Index(got, "10.77.0.2/32")
	second := strings.Index(got, "10.77.0.5/32")
	third := strings.Index(got, "10.77.0.9/32")
	if !(first < second && second < third) {
		t.Errorf("peers are not in address order: %d, %d, %d", first, second, third)
	}
}
