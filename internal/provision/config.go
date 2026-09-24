// Package provision builds and applies the settings on a MikroTik.
//
// The rule: router settings are rows in a database, not files. Nobody opens
// a router by hand, nobody edits clients.conf, nobody runs wg set.
//
// That is not a style preference. The current deployment already drifted:
// one script is commented "Router 3", names the client mikrotik_client_4,
// sets shortname client-4 and assigns 10.77.0.6 — while the report says
// Router 3 is 10.77.0.5. Nobody can now say what is really on that server.
package provision

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// ErrNeedsV7 is returned for a router too old to join.
//
// RouterOS 6 has no WireGuard, and RADIUS must not cross the public internet
// in the clear. Such a router has to be upgraded before it can be enrolled.
var ErrNeedsV7 = errors.New("RouterOS 7 or later is required: version 6 has no WireGuard")

// RouterConfig is everything needed to write one router's settings.
//
// It is built from the database, never typed by a person.
type RouterConfig struct {
	// Identity
	NASIdentifier   string // also becomes /system identity
	RouterOSVersion string // "7.14.2"

	// WireGuard
	TunnelIP        netip.Addr // this router, always a single address
	ListenPort      int
	ServerPublicKey string
	PresharedKey    string
	ServerEndpoint  string // host:port of our server
	ServerTunnelIP  netip.Addr

	// RADIUS
	//
	// A list, even when it holds one. Adding a second AAA server later is
	// then a config change rather than a redesign, and RADIUS already knows
	// how to fail over between servers on its own — which is why we must
	// never put a load balancer in front of it.
	RADIUSServers []netip.Addr
	RADIUSSecret  string
	Realm         string

	// Timing
	//
	// RADIUSTimeout must be set. Our server is in Germany, about 150 ms from
	// Yemen, and MikroTik's default is 300 ms. That is close enough that
	// ordinary packet loss makes the router give up and ask again, and the
	// customer sees the login page fail even though we answered correctly.
	RADIUSTimeout   time.Duration
	InterimInterval time.Duration

	// Hotspot
	HotspotProfile string

	// Garden is the list of addresses a customer may reach before paying.
	Garden Garden

	// Revision is written into the config as a comment, so what is on the
	// router can be compared with what the database believes.
	Revision int
}

const (
	// tag marks everything we own. Anything carrying it may be removed and
	// rewritten; anything without it belongs to the operator and is never
	// touched. It is his router, not ours.
	tag = "NetLink"

	wgInterface = "wg-netlink"
)

func (c RouterConfig) validate() error {
	switch {
	case c.NASIdentifier == "":
		return errors.New("NASIdentifier is required")
	case !c.TunnelIP.IsValid():
		return errors.New("TunnelIP is required")
	case c.ServerPublicKey == "":
		return errors.New("ServerPublicKey is required")
	case c.ServerEndpoint == "":
		return errors.New("ServerEndpoint is required")
	case len(c.RADIUSServers) == 0:
		return errors.New("at least one RADIUS server is required")
	case c.RADIUSSecret == "":
		return errors.New("RADIUSSecret is required")

	// Garden.Empty() already existed, with a comment saying "A router with an
	// empty garden must never be marked live: customers there could not buy,
	// and the failure is completely silent." Nothing called it, so it guarded
	// nothing — and netlink-provision never set a garden at all, which meant
	// every router it enrolled would have shipped with one.
	//
	// A customer at such a site has no data, opens the app to buy some, and
	// reaches nothing. Not an error page: nothing. From the operator's side the
	// site simply never sells, which looks like a bad location rather than a
	// broken router.
	case c.Garden.Empty():
		return errors.New(
			"walled garden is empty: a customer with no data could not reach " +
				"the app to buy any, and would see no error at all")
	}

	if c.RADIUSTimeout < time.Second {
		// Refusing here rather than quietly using a default. A short
		// timeout against a server 150 ms away produces login failures
		// that look random and are very hard to diagnose from a shop.
		return fmt.Errorf("RADIUSTimeout is %v; at least 1s is required "+
			"because the server is far away", c.RADIUSTimeout)
	}

	if !c.TunnelIP.Is4() {
		return errors.New("TunnelIP must be IPv4")
	}

	return supportsWireGuard(c.RouterOSVersion)
}

// supportsWireGuard reports whether this RouterOS version can join at all.
func supportsWireGuard(version string) error {
	major, _, ok := strings.Cut(strings.TrimSpace(version), ".")
	if !ok && major == "" {
		return errors.New("RouterOS version is unknown")
	}
	if major == "" || major[0] < '7' {
		return fmt.Errorf("%w (found %q)", ErrNeedsV7, version)
	}
	return nil
}
