package provision

import (
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// Render produces the RouterOS script for one router.
//
// Two properties matter more than the contents:
//
//  1. It is safe to run twice. Everything we own is removed by its comment
//     and written again, so applying the same config to a router that
//     already has it changes nothing.
//
//  2. It touches only what carries our tag. The operator's own firewall
//     rules, queues and addresses are never removed. It is his router.
//
// The result contains the RADIUS shared secret, so it must never be logged
// or stored. Use Redact for anything that is kept.
func Render(c RouterConfig) (string, error) {
	if err := c.validate(); err != nil {
		return "", err
	}

	var b strings.Builder
	w := func(format string, args ...any) {
		fmt.Fprintf(&b, format+"\n", args...)
	}

	w("# ── NetLink configuration ──────────────────────────────────────")
	w("# Router:   %s", c.NASIdentifier)
	w("# Revision: %d", c.Revision)
	w("#")
	w("# Generated. Do not edit on the router — changes here are detected")
	w("# and reported as drift, and the next apply will overwrite them.")
	w("#")
	w("# Nothing of yours is REMOVED. Only rules tagged %q are deleted", tag)
	w("# and rewritten, so your own firewall rules, addresses and queues")
	w("# are left exactly as they are.")
	w("#")
	w("# Two of your settings are CHANGED, because joining NetLink is what")
	w("# they are for: the hotspot profile is pointed at our RADIUS, and")
	w("# the system identity is set so sessions are credited to you.")
	w("")

	renderIdentity(w, c)
	renderWireGuard(w, c)
	renderSelfHeal(w, c)
	renderFirewall(w, c)
	renderRADIUS(w, c)
	renderHotspot(w, c)
	renderGarden(w, c)

	w("")
	w(":log info \"NetLink: configuration revision %d applied\"", c.Revision)

	return b.String(), nil
}

// ─── Keeping the tunnel alive ────────────────────────────────────────────

// renderSelfHeal writes a script and a scheduler that re-dial a silent tunnel.
//
// WireGuard resolves endpoint-address once, when the interface comes up, and
// never retries. A router that reboots during a power cut — before its own
// DNS is ready — comes back with no tunnel and stays that way. And the tunnel
// is how anyone would have reached it to put that right, so the only
// remaining tool is a car, and the router is in a shop in Taiz.
//
// Disabling and re-enabling the peer makes the endpoint be looked up again.
// A five-minute check therefore turns "dead until somebody drives there" into
// "dead for five minutes".
//
// Written as "broken until proved healthy", and that wording is the whole
// lesson. The first version asked whether the last handshake was old. A
// disabled peer reports 0s, which is not older than five minutes, so the
// script read zero as "handshaked a moment ago" and did nothing — through six
// scheduled runs against a tunnel that had been down for twenty-five minutes.
// Zero meant no information and was taken for health.
//
// It deliberately does not resolve the name itself. That would make the
// script care whether the endpoint is a name or an address, and re-dialling
// is the right answer in both cases. The less this knows, the less of it can
// be wrong on a machine nobody can log in to.
func renderSelfHeal(w func(string, ...any), c RouterConfig) {
	w("# ── Keeping the tunnel alive ───────────────────────────────────")
	w("# WireGuard looks up endpoint-address once, when the interface")
	w("# comes up, and never tries again. A router that reboots during a")
	w("# power cut — before its DNS is ready — comes back with no tunnel")
	w("# and stays that way. The tunnel is also how we would reach it to")
	w("# fix that, so without this the next step is a car.")
	w("#")
	w("# Every five minutes: if the last handshake is older than five")
	w("# minutes, re-dial. Disabling and enabling the peer forces the")
	w("# endpoint to be looked up again.")
	w("#")
	w("# When the tunnel is healthy this reads one property and stops.")
	w("/system script")
	w("remove [find comment=%q]", tag)
	w("add name=\"netlink-heal\" comment=%q policy=read,write,test source={", tag)
	w("    :local peer [/interface/wireguard/peers find comment=%q]", tag)
	w("    :if ([:len $peer] > 0) do={")
	w("        :local id [:pick $peer 0]")
	w("")
	w("        # Broken until proved otherwise.")
	w("        #")
	w("        # The first version asked whether the handshake was old. A")
	w("        # disabled peer answers 0s, 0s is not older than 5m, so the")
	w("        # script read zero as \"handshaked just now\" and did nothing —")
	w("        # six scheduled runs against a tunnel that had been down for")
	w("        # twenty-five minutes, on nl-taiz-musalla-1, before anyone")
	w("        # noticed. Zero meant no information and was read as health.")
	w("        :local healthy false")
	w("        :do {")
	w("            :local hs [/interface/wireguard/peers get $id last-handshake]")
	w("            :if ($hs > 0s and $hs < 5m) do={ :set healthy true }")
	w("        } on-error={ :set healthy false }")
	w("")
	w("        :if (!$healthy) do={")
	w("            /interface/wireguard/peers disable $id")
	w("            :delay 2s")
	w("            /interface/wireguard/peers enable $id")
	w("            :log warning \"NetLink: tunnel silent, re-dialling the server\"")
	w("        }")
	w("    }")
	w("}")
	w("")
	w("# The scheduler that runs it. interval, not a start time, so it")
	w("# survives a reboot without anybody setting a clock.")
	w("/system scheduler")
	w("remove [find comment=%q]", tag)
	w("add name=\"netlink-heal\" comment=%q interval=5m \\", tag)
	w("    on-event=\"netlink-heal\" policy=read,write,test")
	w("")
}

// ─── Identity ────────────────────────────────────────────────────────────

func renderIdentity(w func(string, ...any), c RouterConfig) {
	w("# ── Identity ───────────────────────────────────────────────────")
	w("# This becomes NAS-Identifier on every RADIUS packet, which is how")
	w("# a session is credited to the right operator. If it is wrong, the")
	w("# money goes to the wrong person.")
	w("/system identity set name=%q", c.NASIdentifier)
	w("")
}

// ─── WireGuard ───────────────────────────────────────────────────────────

func renderWireGuard(w func(string, ...any), c RouterConfig) {
	w("# ── WireGuard ──────────────────────────────────────────────────")
	w("# The interface is NOT recreated here. It was made during enrolment")
	w("# and holds this router's private key, which has never left the")
	w("# device and must not be lost — losing it means enrolling again.")
	w("")

	w("/interface wireguard")
	w(":if ([:len [find name=%q]] = 0) do={", wgInterface)
	w("    add name=%q listen-port=%d comment=%q", wgInterface, c.ListenPort, tag)
	w("}")
	w("")

	w("# The peer is our server. allowed-address is a single address, so")
	w("# this router can reach the AAA server and nothing else through the")
	w("# tunnel — not other routers, not anything behind them.")
	w("/interface wireguard peers")
	w("remove [find comment=%q]", tag)
	w("add interface=%q \\", wgInterface)
	w("    public-key=%q \\", c.ServerPublicKey)
	if c.PresharedKey != "" {
		w("    preshared-key=%q \\", c.PresharedKey)
	}
	w("    endpoint-address=%s \\", hostOf(c.ServerEndpoint))
	w("    endpoint-port=%s \\", portOf(c.ServerEndpoint))
	w("    allowed-address=%s/32 \\", c.ServerTunnelIP)
	w("    persistent-keepalive=25s \\")
	w("    comment=%q", tag)
	w("")

	w("# This router's own address inside the tunnel. A /32: one address,")
	w("# so a router can never claim a range and speak for another.")
	w("/ip address")
	w("remove [find comment=%q and interface=%q]", tag, wgInterface)
	w("add address=%s/32 interface=%q comment=%q", c.TunnelIP, wgInterface, tag)
	w("")

	// A route to the AAA server. Without this nothing works, and everything
	// looks fine.
	//
	// The address above is a /32, so the only subnet the router can reach
	// directly is itself. RouterOS does not turn a peer's allowed-address into
	// a route the way wg-quick does, so the router ends up with no way to reach
	// 10.77.0.1 at all — and the failure is invisible:
	//
	//	the tunnel handshakes           it uses the public endpoint, not a route
	//	`wg show` looks healthy         counters move, handshake is fresh
	//	RADIUS silently goes nowhere    no route, so the packet is dropped
	//	the customer sees "login failed"
	//
	// That cost a whole evening on a real router. The tunnel was up, the secret
	// was right, the card was valid, the server answered a simulated request
	// with Access-Accept — and the router could not reach us.
	//
	// A /32 route rather than widening the address to a /24: this names exactly
	// one destination, so it cannot fight another tunnel over the rest of the
	// range. That matters here, because the old prototype also used
	// 10.77.0.0/24 and a router migrating from it has both.
	w("# ── Route to the AAA server ────────────────────────────────────")
	w("# The address above is a /32, so the router can reach nothing but")
	w("# itself without this. RouterOS does not create routes from a peer's")
	w("# allowed-address, so it has to be said explicitly.")
	w("#")
	w("# Omitting it produces a router that looks perfect and cannot")
	w("# authenticate anybody: the tunnel handshakes, the counters move, and")
	w("# every RADIUS packet is dropped for want of a route.")
	w("/ip route")
	w("remove [find comment=%q]", tag)

	for _, s := range c.RADIUSServers {
		w("add dst-address=%s/32 gateway=%q comment=%q", s, wgInterface, tag)
	}

	// The server's tunnel address may not be in the RADIUS list — a future
	// deployment could answer RADIUS from elsewhere — so make sure it is
	// reachable either way. RouterOS refuses a duplicate, hence the check.
	if c.ServerTunnelIP.IsValid() && !containsAddr(c.RADIUSServers, c.ServerTunnelIP) {
		w("add dst-address=%s/32 gateway=%q comment=%q",
			c.ServerTunnelIP, wgInterface, tag)
	}
	w("")
}

func containsAddr(list []netip.Addr, want netip.Addr) bool {
	for _, a := range list {
		if a == want {
			return true
		}
	}
	return false
}

// ─── Firewall ────────────────────────────────────────────────────────────

func renderFirewall(w func(string, ...any), c RouterConfig) {
	w("# ── Firewall ───────────────────────────────────────────────────")
	w("# Routers sit in shops we do not control, and physical access to one")
	w("# is realistic. If another router is compromised, it must not be")
	w("# able to reach this one.")
	w("/ip firewall filter")
	w("remove [find comment=%q]", tag)

	for _, s := range c.RADIUSServers {
		w("add chain=input in-interface=%q src-address=%s action=accept \\",
			wgInterface, s)
		w("    comment=%q", tag)
	}

	w("add chain=input in-interface=%q action=drop comment=%q", wgInterface, tag)
	w("")
}

// ─── RADIUS ──────────────────────────────────────────────────────────────

func renderRADIUS(w func(string, ...any), c RouterConfig) {
	w("# ── RADIUS ─────────────────────────────────────────────────────")
	w("# A list. Today it may hold one server. RADIUS fails over between")
	w("# servers by itself, which is why a load balancer must never be put")
	w("# in front of it, and why adding a second server later is a config")
	w("# change rather than a redesign.")
	w("#")
	w("# timeout=%s is mandatory. The server is about 150 ms away and the",
		durationRouterOS(c.RADIUSTimeout))
	w("# MikroTik default is 300 ms. At that margin ordinary packet loss")
	w("# makes the router give up and ask again, and the customer sees the")
	w("# login page fail even though the server answered correctly.")
	w("/radius")
	w("remove [find comment=%q]", tag)

	for _, s := range c.RADIUSServers {
		w("add service=hotspot address=%s secret=%q \\", s, c.RADIUSSecret)
		w("    src-address=%s timeout=%s \\", c.TunnelIP, durationRouterOS(c.RADIUSTimeout))
		if c.Realm != "" {
			w("    domain=%q \\", c.Realm)
		}
		w("    comment=%q", tag)
	}
	w("")

	w("# Lets us end a live session: data finished, card disabled, code")
	w("# rotated, operator suspended. Without this, nothing we decide can")
	w("# reach a customer who is already connected.")
	w("/radius incoming set accept=yes port=3799")
	w("")
}

// ─── Hotspot ─────────────────────────────────────────────────────────────

func renderHotspot(w func(string, ...any), c RouterConfig) {
	profile := c.HotspotProfile
	if profile == "" {
		profile = "hsprof1"
	}

	w("# ── Hotspot ────────────────────────────────────────────────────")
	w("# login-by=http-pap ONLY. Not CHAP, not cookie.")
	w("#")
	w("# CHAP needs the server to know the real code, so the code would")
	w("# have to be stored in a readable form and a copy of the database")
	w("# would be a pile of working vouchers. With PAP we store a keyed")
	w("# hash instead.")
	w("#")
	w("# PAP is safe here: the packet travels inside WireGuard and is")
	w("# protected again by the RADIUS shared secret.")
	w("#")
	w("# NetLink configures an existing hotspot; it does not create one.")
	w("# A router with no hotspot yet has no %q profile, and an", profile)
	w("# unguarded set would fail there with \"no such item\" — halfway")
	w("# through, after the tunnel and RADIUS were already written.")
	w("# Saying so is more use than failing.")
	w("/ip hotspot profile")
	w(":if ([:len [find name=%q]] = 0) do={", profile)
	w("    :log warning \"NetLink: no hotspot profile %s — run /ip hotspot setup first\"", profile)
	w("    :put \"NetLink: no hotspot profile %s. The tunnel and RADIUS are set up,\"", profile)
	w("    :put \"NetLink: but nothing will authenticate until a hotspot exists.\"")
	w("    :put \"NetLink: run /ip hotspot setup, then paste this script again.\"")
	w("} else={")
	w("    set [find name=%q] \\", profile)
	w("        use-radius=yes \\")
	w("        radius-accounting=yes \\")
	w("        radius-interim-update=%s \\", durationRouterOS(c.InterimInterval))
	w("        nas-port-type=wireless-802.11 \\")
	w("        login-by=http-pap \\")
	w("        split-user-domain=yes")
	w("}")
	w("")

	w("# So the speed we send in Mikrotik-Rate-Limit is actually applied.")
	w("/ip hotspot user profile")
	w(":if ([:len [find name=\"default\"]] > 0) do={")
	w("    set [find name=\"default\"] add-mac-cookie=no")
	w("}")
	w("")
}

// ─── Walled garden ───────────────────────────────────────────────────────

func renderGarden(w func(string, ...any), c RouterConfig) {
	w("# ── Walled garden ──────────────────────────────────────────────")
	w("# What a customer may reach BEFORE he has paid.")
	w("#")
	w("# He opens the app precisely because he has no internet. If this")
	w("# list is wrong, customers at this site cannot buy anything — and")
	w("# the failure is silent. It looks like a bad market rather than a")
	w("# broken router.")
	w("#")
	w("# Generated from our own route table and the payment providers that")
	w("# are switched on, then tested from outside every day.")
	w("/ip hotspot walled-garden")
	w("remove [find comment=%q]", tag)
	for _, h := range c.Garden.Hosts {
		w("add dst-host=%q action=allow comment=%q", h, tag)
	}
	w("")

	w("# The same list by address. A host rule depends on the hotspot")
	w("# seeing the name, which does not hold for every kind of traffic.")
	w("/ip hotspot walled-garden ip")
	w("remove [find comment=%q]", tag)
	for _, a := range c.Garden.Addresses {
		w("add dst-address=%s action=accept comment=%q", a, tag)
	}
	w("")
}

// ─── Redaction ───────────────────────────────────────────────────────────

// Redact removes the secrets from a rendered config so it can be stored in
// config_revisions, shown in a diff, or written to a log.
//
// config_revisions keeps every config ever sent to every router. Without
// this, that table would be a list of every RADIUS secret and pre-shared key
// in the country, in plain text, kept forever.
func Redact(config string) string {
	out := make([]string, 0, 64)

	for _, line := range strings.Split(config, "\n") {
		out = append(out, redactLine(line))
	}
	return strings.Join(out, "\n")
}

var secretKeys = []string{"secret=", "preshared-key=", "private-key="}

func redactLine(line string) string {
	for _, key := range secretKeys {
		i := strings.Index(line, key)
		if i < 0 {
			continue
		}
		start := i + len(key)

		// The value is quoted; find the closing quote.
		if start < len(line) && line[start] == '"' {
			if end := strings.IndexByte(line[start+1:], '"'); end >= 0 {
				line = line[:start] + `"***"` + line[start+1+end+1:]
				continue
			}
		}

		// Unquoted: to the next space or end of line.
		end := strings.IndexAny(line[start:], " \\")
		if end < 0 {
			line = line[:start] + "***"
		} else {
			line = line[:start] + "***" + line[start+end:]
		}
	}
	return line
}

// ─── Helpers ─────────────────────────────────────────────────────────────

// durationRouterOS formats a duration the way RouterOS expects: 3s, 1m, 15m.
func durationRouterOS(d time.Duration) string {
	switch {
	case d == 0:
		return "0s"
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", int64(d/time.Hour))
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", int64(d/time.Minute))
	default:
		return fmt.Sprintf("%ds", int64(d/time.Second))
	}
}

func hostOf(endpoint string) string {
	if h, _, ok := strings.Cut(endpoint, ":"); ok {
		return h
	}
	return endpoint
}

func portOf(endpoint string) string {
	if _, p, ok := strings.Cut(endpoint, ":"); ok {
		return p
	}
	return "51820"
}
