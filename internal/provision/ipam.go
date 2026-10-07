package provision

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// IPAM hands out tunnel addresses.
//
// It exists because this already went wrong by hand. One enrolment script is
// commented "Router 3", names the client mikrotik_client_4, and assigns
// 10.77.0.6 — while the report says Router 3 is 10.77.0.5. Nobody can now
// say which address belongs to which router.
//
// Two rules make that impossible here:
//
//  1. The system picks the address. Never a person.
//  2. A released address waits before it is handed out again.
//
// The second matters more than it looks. The architecture report §7 already
// warns that 10.77.0.5 had been used by an older peer. An address reused
// while a stale peer still holds it produces failures that look random and
// are very hard to diagnose from a shop in another city.
type IPAM struct {
	db   *pgxpool.Pool
	pool netip.Prefix // 10.77.0.0/24
	self netip.Addr   // our own AAA server, never handed out

	// Quarantine is how long a released address waits.
	Quarantine time.Duration
}

var (
	ErrPoolFull     = errors.New("no free tunnel addresses left")
	ErrPoolTooSmall = errors.New("tunnel pool is too small")
	ErrNotAllocated = errors.New("router has no tunnel address")
)

func NewIPAM(db *pgxpool.Pool, pool netip.Prefix, self netip.Addr) (*IPAM, error) {
	if !pool.IsValid() || !pool.Addr().Is4() {
		return nil, fmt.Errorf("%w: pool must be an IPv4 prefix", ErrPoolTooSmall)
	}
	if pool.Bits() > 30 {
		return nil, fmt.Errorf("%w: /%d leaves no usable addresses",
			ErrPoolTooSmall, pool.Bits())
	}
	if !pool.Contains(self) {
		return nil, fmt.Errorf("server address %s is outside the pool %s", self, pool)
	}

	return &IPAM{
		db:         db,
		pool:       pool,
		self:       self,
		Quarantine: 30 * 24 * time.Hour,
	}, nil
}

// Assign gives this router an address and records its WireGuard peer.
//
// Address and peer are written in the same statement. There is no moment
// where an address is taken but no peer owns it, and no moment where a peer
// exists without an address.
//
// Safe to call twice: a router that already has an address keeps it, so a
// retry after a dropped connection does not consume a second address.
//
// publicKey may be empty, and normally is. The router generates its own
// WireGuard private key and never sends it, so we do not learn the public half
// until the operator has run the config we hand them. The row exists in between
// with the address reserved and the key still unknown; passing "" stores NULL
// rather than an empty string, so "not yet reported" is distinguishable from
// "reported as nothing".
//
// presharedKey arrives already encrypted. This package does not hold the vault
// key: it is given ciphertext, so a bug here cannot log a usable secret.
func (a *IPAM) Assign(ctx context.Context, routerID uuid.UUID,
	publicKey string, presharedKeyEncrypted []byte) (netip.Addr, error) {

	// Already enrolled? Keep the address, and take the NEW preshared key.
	//
	// Keeping the address is the point of this path: a retry after a dropped
	// connection must not consume a second one.
	//
	// Storing the key is NOT optional here, and leaving it out was a bug. Enrol
	// mints a fresh preshared key on every run and hands it to the router in
	// the config it prints. If this path keeps the old one, the router is given
	// a key the server has never seen, wg-netlink.conf is rendered from the old
	// value, and the handshake simply never completes — on a router whose
	// config looks perfect.
	//
	// The RADIUS secret on the next line of Enrol has always done this, and
	// says why: "a second Enrol for the same router mints a new secret and must
	// store it, or the config handed out would not match what the server will
	// accept." This is the other half of that pair.
	if addr, err := a.AddressOf(ctx, routerID); err == nil {
		if err := rekey(ctx, a.db, routerID, presharedKeyEncrypted); err != nil {
			return netip.Addr{}, err
		}
		return addr, nil
	} else if !errors.Is(err, ErrNotAllocated) {
		return netip.Addr{}, err
	}

	// Allocation is serialised with an advisory lock rather than retried.
	//
	// The first version retried on the unique violation. It was correct —
	// no two routers ever got the same address — but it did not scale: with
	// 30 enrolling at once they all read the same lowest free address, one
	// won, and the other 29 retried together onto the next one. Half of
	// them ran out of attempts.
	//
	// Serialising is the right answer here because enrolment is rare. A few
	// routers a day, each holding the lock for about a millisecond. There is
	// nothing to gain from letting them race, and the lock makes the outcome
	// deterministic instead of merely correct.
	//
	// The key is derived from the pool, so two different pools never block
	// each other. It is released when the transaction ends, including on a
	// crash — an advisory lock cannot be leaked.
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return netip.Addr{}, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, a.lockKey()); err != nil {
		return netip.Addr{}, fmt.Errorf("take allocation lock: %w", err)
	}

	// Check again under the lock. Another request may have enrolled this
	// same router while we waited.
	if addr, err := addressOf(ctx, tx, routerID); err == nil {
		// Same reason as above. This is the path taken when two enrolments for
		// one router race, and it has to behave identically to the one that
		// did not wait.
		if err := rekey(ctx, tx, routerID, presharedKeyEncrypted); err != nil {
			return netip.Addr{}, err
		}
		return addr, tx.Commit(ctx)
	} else if !errors.Is(err, ErrNotAllocated) {
		return netip.Addr{}, err
	}

	addr, err := a.lowestFree(ctx, tx)
	if err != nil {
		return netip.Addr{}, err
	}

	// NULLIF, so an unknown public key is NULL and not "". The column has a
	// UNIQUE constraint: with empty strings, the second router to enrol would
	// collide with the first and the error would be about a duplicate key
	// rather than about the key being unknown.
	const q = `
		INSERT INTO wg_peers
			(router_id, public_key, preshared_key_encrypted, allowed_ip)
		VALUES ($1, NULLIF($2, ''), $3, $4::cidr)`

	if _, err := tx.Exec(ctx, q, routerID, publicKey, presharedKeyEncrypted,
		addr.String()+"/32"); err != nil {

		// The unique index stays as a second line of defence. If this ever
		// fires, the lock is not doing its job and we want to know loudly
		// rather than hand out a duplicate address.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return netip.Addr{}, fmt.Errorf(
				"address %s was taken while holding the allocation lock: %w",
				addr, err)
		}
		return netip.Addr{}, fmt.Errorf("assign address: %w", err)
	}

	return addr, tx.Commit(ctx)
}

// execer is a pool or a transaction. Both paths in Assign need rekey and only
// one of them holds a transaction.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// rekey replaces the stored preshared key for a router that already has a peer
// row.
//
// The public key is deliberately untouched. It is reported by the router after
// the config is applied, and clearing it here would make a re-enrolled router
// look like one that had never run its script — which is the state Confirm
// checks for.
func rekey(ctx context.Context, db execer, routerID uuid.UUID, sealed []byte) error {
	if _, err := db.Exec(ctx, `
		UPDATE wg_peers SET preshared_key_encrypted = $2
		WHERE router_id = $1`, routerID, sealed); err != nil {
		return fmt.Errorf("store new preshared key: %w", err)
	}
	return nil
}

// lockKey is a stable number derived from the pool, so allocations in
// different pools never wait on each other.
func (a *IPAM) lockKey() int64 {
	var h int64 = 1469598103934665603 // FNV-1a offset basis
	for _, b := range []byte("netlink-ipam:" + a.pool.String()) {
		h ^= int64(b)
		h *= 1099511628211
	}
	return h
}

// lowestFree finds the smallest address that is neither in use nor waiting
// out its quarantine.
//
// Lowest rather than random, so addresses stay readable: R1 is .2, R2 is .3.
// Somebody reading a packet capture at 2 a.m. should be able to tell which
// router it came from without opening a database.
func (a *IPAM) lowestFree(ctx context.Context, q querier) (netip.Addr, error) {
	first, last := usableRange(a.pool)

	// host() rather than ::text throughout. Casting an inet to text keeps
	// the netmask, so "10.77.0.2" came back as "10.77.0.2/32" and appending
	// "/32" to it produced "10.77.0.2/32/32".
	const sql = `
		SELECT host(c.addr)
		FROM generate_series($2::bigint, $3::bigint) AS gs(n)
		CROSS JOIN LATERAL (SELECT ($1::inet + gs.n) AS addr) c
		WHERE host(c.addr) <> host($4::inet)
		  AND NOT EXISTS (
		        SELECT 1 FROM wg_peers p
		        WHERE host(p.allowed_ip) = host(c.addr))
		  AND NOT EXISTS (
		        SELECT 1 FROM wg_address_quarantine qa
		        WHERE host(qa.address) = host(c.addr)
		          AND qa.reusable_at > now())
		ORDER BY c.addr
		LIMIT 1`

	var s string
	err := q.QueryRow(ctx, sql,
		a.pool.Addr().String(), first, last, a.self.String()).Scan(&s)

	if errors.Is(err, pgx.ErrNoRows) {
		return netip.Addr{}, ErrPoolFull
	}
	if err != nil {
		return netip.Addr{}, fmt.Errorf("find free address: %w", err)
	}

	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("database returned %q: %w", s, err)
	}
	return addr, nil
}

// querier is whatever can run a query: the pool, or a transaction.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// AddressOf returns the address this router already holds.
func (a *IPAM) AddressOf(ctx context.Context, routerID uuid.UUID) (netip.Addr, error) {
	return addressOf(ctx, a.db, routerID)
}

func addressOf(ctx context.Context, q querier, routerID uuid.UUID) (netip.Addr, error) {
	const sql = `SELECT host(allowed_ip) FROM wg_peers WHERE router_id = $1`

	var s string
	err := q.QueryRow(ctx, sql, routerID).Scan(&s)
	if errors.Is(err, pgx.ErrNoRows) {
		return netip.Addr{}, ErrNotAllocated
	}
	if err != nil {
		return netip.Addr{}, err
	}
	return netip.ParseAddr(s)
}

// Release takes a router's address back and puts it in quarantine.
//
// The quarantine is the point. Handing the address straight back to the next
// router means that, for as long as anyone still has the old peer configured,
// two devices answer to the same address. The failures that produces are
// intermittent and look like a network fault rather than a configuration one.
func (a *IPAM) Release(ctx context.Context, routerID uuid.UUID) error {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var addr string
	err = tx.QueryRow(ctx,
		`DELETE FROM wg_peers WHERE router_id = $1 RETURNING allowed_ip::text`,
		routerID).Scan(&addr)

	if errors.Is(err, pgx.ErrNoRows) {
		return nil // nothing to release; releasing twice is not an error
	}
	if err != nil {
		return err
	}

	const q = `
		INSERT INTO wg_address_quarantine (address, released_at, reusable_at)
		VALUES ($1::cidr, now(), now() + make_interval(secs => $2))
		ON CONFLICT (address) DO UPDATE
			SET released_at = EXCLUDED.released_at,
			    reusable_at = EXCLUDED.reusable_at`

	if _, err := tx.Exec(ctx, q, addr, a.Quarantine.Seconds()); err != nil {
		return fmt.Errorf("quarantine address: %w", err)
	}

	return tx.Commit(ctx)
}

// Stats is what the dashboard shows about the pool.
type Stats struct {
	Total       int
	InUse       int
	Quarantined int
	Free        int
}

func (a *IPAM) Stats(ctx context.Context) (Stats, error) {
	first, last := usableRange(a.pool)

	const q = `
		SELECT
			(SELECT count(*) FROM wg_peers),
			(SELECT count(*) FROM wg_address_quarantine WHERE reusable_at > now())`

	var s Stats
	if err := a.db.QueryRow(ctx, q).Scan(&s.InUse, &s.Quarantined); err != nil {
		return Stats{}, err
	}

	s.Total = int(last-first+1) - 1 // minus our own server address
	s.Free = s.Total - s.InUse - s.Quarantined
	if s.Free < 0 {
		s.Free = 0
	}
	return s, nil
}

// usableRange is the offsets inside the prefix that may be handed out.
//
// The network address and the broadcast address are skipped, because some
// equipment still treats them specially and a hotspot router in a shop is
// not the place to find out which.
func usableRange(p netip.Prefix) (first, last int64) {
	size := int64(1) << (32 - p.Bits())
	return 1, size - 2
}
