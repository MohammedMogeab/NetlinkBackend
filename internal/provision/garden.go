package provision

import (
	"net/netip"
	"sort"
)

// The walled garden is the list of addresses a customer may reach before he
// has paid.
//
// PRD.md names this the number one risk to launch, and it is right. A
// customer opens the app precisely because he has no internet. If a router
// does not allow our addresses, customers at that site cannot buy anything —
// and nobody finds out. They simply stop buying, and it looks like a bad
// market rather than a broken router.
//
// So the list is generated from our own route table rather than typed by
// hand, and it is tested from outside every day. See Checker.

// Garden is what a router must allow before authentication.
type Garden struct {
	// Hosts are matched by name. This covers ordinary browsing to the API
	// and the app's assets.
	Hosts []string

	// Addresses are matched by IP.
	//
	// Both forms are written. A host rule depends on the hotspot seeing the
	// name, which does not hold for every kind of traffic, and a payment
	// provider that moves its IP would silently stop working with only one
	// of the two.
	Addresses []netip.Prefix
}

// APIPaths is the list from API.md section 11.
//
// It is here so the checker and the router config are built from the same
// source. If an endpoint is added to the unauthenticated set, it is added
// once, here.
var APIPaths = []string{
	"/v1/meta/config",
	"/v1/meta/health",
	"/v1/network/probe",
	"/v1/packages",
	"/v1/packages/code-availability",
	"/v1/payment-methods",
	"/v1/auth/login",
	"/v1/auth/register",
	"/v1/auth/otp/verify",
	"/v1/auth/otp/resend",
	"/v1/auth/refresh",
	"/v1/orders",
	"/v1/cards/active",
}

// BuildGarden puts together the list for one deployment.
//
// paymentHosts comes from the payment providers that are currently switched
// on, read from the database. Enabling a new provider therefore updates every
// router, and nobody has to remember to do it.
func BuildGarden(apiHost, cdnHost, siteHost string, paymentHosts []string,
	apiAddrs []netip.Prefix) Garden {

	hosts := []string{apiHost}
	if cdnHost != "" {
		hosts = append(hosts, cdnHost)
	}

	// The public site, because the privacy policy and the terms live there.
	//
	// A customer who has not paid yet has no internet, and the moment he is
	// deciding whether to hand us a phone number is exactly the moment the
	// policy is unreachable. The app carries a summary offline for that
	// reason, but "read the full policy" should not be a dead link either.
	//
	// Optional: a deployment without a public site passes "".
	if siteHost != "" {
		hosts = append(hosts, siteHost, "www."+siteHost)
	}

	hosts = append(hosts, paymentHosts...)

	// Sorted and de-duplicated so the same inputs always produce the same
	// config. Otherwise every run looks like a change, and the drift check
	// becomes noise that people learn to ignore.
	hosts = unique(hosts)
	sort.Strings(hosts)

	addrs := append([]netip.Prefix(nil), apiAddrs...)
	sort.Slice(addrs, func(i, j int) bool {
		return addrs[i].String() < addrs[j].String()
	})

	return Garden{Hosts: hosts, Addresses: addrs}
}

func unique(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := in[:0:0]
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// Empty reports whether the garden would let a customer reach nothing.
//
// A router with an empty garden must never be marked live: customers there
// could not buy, and the failure is completely silent.
func (g Garden) Empty() bool {
	return len(g.Hosts) == 0 && len(g.Addresses) == 0
}
