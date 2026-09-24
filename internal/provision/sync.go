package provision

import (
	"context"
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Writing the server's side of every enrolment.
//
// Enrol puts rows in the database. Nothing on the server reads that database:
// WireGuard reads wg-netlink.conf and FreeRADIUS reads clients.conf. This is
// what turns one into the other.
//
// ─── Why these files are generated and never edited ──────────────────────
//
// The package comment already names the cost of editing them by hand. One
// enrolment script on the existing server is commented "Router 3", names the
// client mikrotik_client_4, sets shortname client-4 and assigns 10.77.0.6 —
// while the report says Router 3 is 10.77.0.5. Nobody can now say what is on
// that server, because four sources of truth disagree and none of them is
// authoritative.
//
// Here the database is authoritative and these two files are output. If they
// disagree with it, they are wrong and regenerating fixes them.
//
// ─── Only routers that can actually work ─────────────────────────────────
//
// A router appears in these files once it has a public key and is not removed.
// Before that it holds an address and nothing else, which is the correct state
// for an enrolment the operator has not finished.

// Peer is one router's WireGuard entry.
type Peer struct {
	Name         string
	PublicKey    string
	PresharedKey string // plaintext; this is written to a 0600 file
	Address      netip.Addr
}

// Client is one router's RADIUS entry.
type Client struct {
	Name    string
	Address netip.Addr
	Secret  string // plaintext; FreeRADIUS needs the real value
}

// Syncer reads enrolments and renders the files the server reads.
type Syncer struct {
	db    *pgxpool.Pool
	vault Vault
}

func NewSyncer(db *pgxpool.Pool, vault Vault) *Syncer {
	return &Syncer{db: db, vault: vault}
}

// Peers returns every router that can connect, oldest address first.
//
// Sorted by address rather than by name or creation time, so the generated file
// has a stable order and a diff between two runs shows real changes instead of
// reordering.
func (s *Syncer) Peers(ctx context.Context) ([]Peer, error) {
	const q = `
		SELECT r.id, r.name, p.public_key, p.preshared_key_encrypted, host(p.allowed_ip)
		FROM wg_peers p
		JOIN routers r ON r.id = p.router_id
		WHERE p.public_key IS NOT NULL
		  AND r.status <> 'removed'
		ORDER BY p.allowed_ip`

	rows, err := s.db.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read peers: %w", err)
	}
	defer rows.Close()

	var out []Peer
	for rows.Next() {
		var id uuid.UUID
		var name, pubKey, addr string
		var sealed []byte
		if err := rows.Scan(&id, &name, &pubKey, &sealed, &addr); err != nil {
			return nil, err
		}

		psk, err := s.vault.Open(id.String(), sealed)
		if err != nil {
			// A peer whose key will not decrypt is not something to skip
			// quietly. Either the vault key is wrong — in which case every
			// router is about to stop working and a half-written file would
			// hide that — or a row was tampered with.
			return nil, fmt.Errorf("router %s (%s): preshared key will not decrypt: %w",
				name, id, err)
		}

		ip, err := netip.ParseAddr(addr)
		if err != nil {
			return nil, fmt.Errorf("router %s: bad address %q: %w", name, addr, err)
		}

		out = append(out, Peer{
			Name:         name,
			PublicKey:    pubKey,
			PresharedKey: psk,
			Address:      ip,
		})
	}
	return out, rows.Err()
}

// Clients returns every router RADIUS should answer.
//
// Deliberately the same condition as Peers. A router in clients.conf but not in
// the tunnel can never reach RADIUS anyway, and one in the tunnel but not in
// clients.conf gets "Ignoring request from unknown client" — which reads as a
// broken router rather than a missing row.
func (s *Syncer) Clients(ctx context.Context) ([]Client, error) {
	const q = `
		SELECT r.id, r.name, c.secret_encrypted, host(p.allowed_ip)
		FROM radius_clients c
		JOIN routers  r ON r.id = c.router_id
		JOIN wg_peers p ON p.router_id = c.router_id
		WHERE p.public_key IS NOT NULL
		  AND r.status <> 'removed'
		ORDER BY p.allowed_ip`

	rows, err := s.db.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read clients: %w", err)
	}
	defer rows.Close()

	var out []Client
	for rows.Next() {
		var id uuid.UUID
		var name, addr string
		var sealed []byte
		if err := rows.Scan(&id, &name, &sealed, &addr); err != nil {
			return nil, err
		}

		secret, err := s.vault.Open(id.String(), sealed)
		if err != nil {
			return nil, fmt.Errorf("router %s (%s): shared secret will not decrypt: %w",
				name, id, err)
		}

		ip, err := netip.ParseAddr(addr)
		if err != nil {
			return nil, fmt.Errorf("router %s: bad address %q: %w", name, addr, err)
		}

		out = append(out, Client{Name: name, Address: ip, Secret: secret})
	}
	return out, rows.Err()
}

// TunnelConfig is our own end of the tunnel. It comes from configuration, not
// from the database: there is one server, and it is not a row.
type TunnelConfig struct {
	Address    netip.Prefix // 10.77.0.1/24
	ListenPort int
	PrivateKey string
}

// RenderWireGuard writes wg-netlink.conf.
//
// Pure: no database, no filesystem. That is what makes it testable, and this is
// a file where a mistake takes every router offline at once.
func RenderWireGuard(cfg TunnelConfig, peers []Peer) (string, error) {
	switch {
	case !cfg.Address.IsValid():
		return "", fmt.Errorf("%w: tunnel address", ErrServerIncomplete)
	case cfg.PrivateKey == "":
		return "", fmt.Errorf("%w: private key", ErrServerIncomplete)
	case cfg.ListenPort <= 0 || cfg.ListenPort > 65535:
		return "", fmt.Errorf("%w: listen port %d", ErrServerIncomplete, cfg.ListenPort)
	}

	var b strings.Builder
	b.WriteString("# Generated by netlink-provision sync. Do not edit.\n")
	b.WriteString("#\n")
	b.WriteString("# Peers come from the database. An edit here is lost the next time this\n")
	b.WriteString("# runs, and a peer added here is invisible to every report and every\n")
	b.WriteString("# dashboard. Enrol the router instead.\n")
	b.WriteString("#\n")
	b.WriteString("# SaveConfig is absent, which means off. With it on, wg-quick rewrites\n")
	b.WriteString("# this file on shutdown and a hand-added peer would survive one restart\n")
	b.WriteString("# and vanish at the next sync, with nothing to explain why.\n\n")

	b.WriteString("[Interface]\n")
	fmt.Fprintf(&b, "Address = %s\n", cfg.Address)
	fmt.Fprintf(&b, "ListenPort = %d\n", cfg.ListenPort)
	fmt.Fprintf(&b, "PrivateKey = %s\n", cfg.PrivateKey)

	if len(peers) == 0 {
		b.WriteString("\n# No routers enrolled and confirmed yet. An interface with no peers\n")
		b.WriteString("# is valid and starts normally; it accepts nothing, which is correct.\n")
	}

	for _, p := range peers {
		if err := p.validate(); err != nil {
			return "", err
		}
		b.WriteString("\n[Peer]\n")
		fmt.Fprintf(&b, "# %s\n", oneLine(p.Name))
		fmt.Fprintf(&b, "PublicKey = %s\n", p.PublicKey)
		fmt.Fprintf(&b, "PresharedKey = %s\n", p.PresharedKey)
		// A single address, never a subnet. AllowedIPs is WireGuard's routing
		// table and its access control at once: a /24 here would let any one
		// router send traffic claiming to be any other.
		fmt.Fprintf(&b, "AllowedIPs = %s/32\n", p.Address)
	}

	return b.String(), nil
}

// RenderClients writes clients.conf.
func RenderClients(clients []Client) (string, error) {
	var b strings.Builder
	b.WriteString("# Generated by netlink-provision sync. Do not edit.\n")
	b.WriteString("#\n")
	b.WriteString("# One secret per router, from the database. The old server used a single\n")
	b.WriteString("# secret for every client, so one router opened on a bench yielded the\n")
	b.WriteString("# secret for all of them and rotating meant visiting every site at once.\n")
	b.WriteString("#\n")
	b.WriteString("# Being listed here is the second of two gates. The first is being a\n")
	b.WriteString("# WireGuard peer at all: RADIUS listens only on the tunnel address, so a\n")
	b.WriteString("# router that is not a peer cannot reach it to try a secret.\n")

	if len(clients) == 0 {
		b.WriteString("\n# No routers enrolled and confirmed yet. FreeRADIUS starts normally\n")
		b.WriteString("# with no clients and refuses everything, which is correct here.\n")
	}

	seen := make(map[string]string, len(clients))
	for _, c := range clients {
		name, err := c.shortname()
		if err != nil {
			return "", err
		}
		// FreeRADIUS takes the last definition of a duplicated client name
		// silently, so two routers sharing one would leave the first
		// unreachable with nothing logged.
		if other, dup := seen[name]; dup {
			return "", fmt.Errorf(
				"two routers both become client %q in clients.conf: %q and %q",
				name, other, c.Name)
		}
		seen[name] = c.Name

		fmt.Fprintf(&b, "\nclient %s {\n", name)
		fmt.Fprintf(&b, "\t# %s\n", oneLine(c.Name))
		// The tunnel address, not a public one. Public addresses in Yemen
		// change; this one is assigned by us and does not.
		fmt.Fprintf(&b, "\tipaddr = %s\n", c.Address)
		fmt.Fprintf(&b, "\tsecret = %s\n", c.Secret)
		fmt.Fprintf(&b, "\tshortname = %s\n", name)
		fmt.Fprintf(&b, "\tnas_type = other\n")
		b.WriteString("}\n")
	}

	return b.String(), nil
}

func (p Peer) validate() error {
	switch {
	case len(p.PublicKey) != 44:
		return fmt.Errorf("%w: router %q has a %d character public key",
			ErrBadPublicKey, p.Name, len(p.PublicKey))
	case p.PresharedKey == "":
		return fmt.Errorf("router %q has no preshared key", p.Name)
	case !p.Address.IsValid():
		return fmt.Errorf("router %q has no address", p.Name)
	}
	// Newlines in any of these would let a value add its own config lines.
	// The values are all generated by us, so this cannot happen today; it is
	// here because "cannot happen today" is not a property, it is a hope.
	for _, v := range []string{p.PublicKey, p.PresharedKey} {
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("router %q has a key containing a newline", p.Name)
		}
	}
	return nil
}

// shortname makes a FreeRADIUS client name out of a router name.
//
// FreeRADIUS client names are bare words: no spaces, no quotes, no braces. The
// router name is typed by an operator and will contain all three, and Arabic
// besides.
func (c Client) shortname() (string, error) {
	if !c.Address.IsValid() {
		return "", fmt.Errorf("router %q has no address", c.Name)
	}
	if strings.ContainsAny(c.Secret, "\r\n") {
		return "", fmt.Errorf("router %q has a secret containing a newline", c.Name)
	}

	// Derived from the address, not the name. It is unique by construction,
	// stable across a rename, and tells whoever reads a log which tunnel
	// address the packet came from — which is the thing they can act on.
	return "r" + strings.ReplaceAll(c.Address.String(), ".", "-"), nil
}

// oneLine keeps a router's name from breaking out of a comment.
func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

// SortPeers orders by address. Exported for callers assembling peers from
// somewhere other than the database.
func SortPeers(peers []Peer) {
	sort.Slice(peers, func(i, j int) bool {
		return peers[i].Address.Less(peers[j].Address)
	})
}
