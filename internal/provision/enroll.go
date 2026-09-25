package provision

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
)

// Enrolment: turning a router somebody owns into one of ours.
//
// This is the step that did not exist. builder.go could render a router's
// settings and ipam.go could hand out an address, but nothing created the rows
// they describe, so no router had ever been enrolled — and with no router
// enrolled, netlink-aaa refused every packet with "packet from a router we do
// not know", which is exactly what a first real test showed.
//
// ─── Two halves, and only one of them is ours ────────────────────────────
//
// A router's WireGuard private key is generated on the router and never sent
// anywhere. So enrolment cannot be one atomic act:
//
//	Enrol    reserves the address, mints the secrets, hands back a config
//	Confirm  records the public key the operator reads off the router
//
// Between those two the router exists, holds an address, and cannot connect.
// That is a real state and the schema says so: wg_peers.public_key is nullable
// with a CHECK that it is either absent or 44 characters.
//
// ─── Safe to call twice ──────────────────────────────────────────────────
//
// Enrolment happens over a phone connection from a shop, and it will be
// interrupted. Every step here is idempotent on nas_identifier, so a retry
// converges on the same router with the same address rather than consuming a
// second address or creating a twin.
//
// It deliberately does not use one big transaction. IPAM.Assign takes an
// advisory lock in its own transaction, and holding that open across the whole
// of enrolment would serialise every enrolment behind the slowest one. Each
// step being repeatable is the better property.

// Vault seals and opens router secrets.
//
// An interface, so this package never holds the key material or the crypto. It
// is handed something that can seal and is given back ciphertext. internal/code
// provides the implementation; nothing here depends on it.
type Vault interface {
	Seal(aad, plaintext string) ([]byte, error)
	Open(aad string, sealed []byte) (string, error)
}

var (
	ErrNoOperator       = errors.New("operator does not exist")
	ErrNoSite           = errors.New("site does not exist")
	ErrNoRouter         = errors.New("router does not exist")
	ErrNASTaken         = errors.New("another router already uses this NAS identifier")
	ErrBadPublicKey     = errors.New("not a WireGuard public key")
	ErrAlreadyLive      = errors.New("router is already live")
	ErrNotEnrolled      = errors.New("router has not been enrolled")
	ErrServerIncomplete = errors.New("server details are incomplete")

	// ErrInvalid marks a refusal caused by what the caller asked for, as
	// opposed to a fault on our side or a missing piece of server config.
	//
	// It lets the HTTP layer answer VALIDATION_FAILED with the reason rather
	// than INTERNAL with nothing. See store.ErrInvalid, which does the same job
	// for the same reason; a caller who left the name blank should be told that,
	// not sent to read the server log.
	ErrInvalid = errors.New("invalid")

	// ErrBadActor means nobody was recorded as doing this.
	//
	// A hard refusal, not a default to "system". Enrolling a router against the
	// wrong operator pays the wrong person, so an enrolment with no attributable
	// actor is the one thing this package must not allow — and silently
	// recording it as a system job would hide exactly the case that matters.
	ErrBadActor = errors.New("who is enrolling this router was not recorded")
)

// invalidErr carries its own message and still matches ErrInvalid. Wrapping
// with %w would prefix every message with "invalid: ".
type invalidErr struct{ msg string }

func (e invalidErr) Error() string        { return e.msg }
func (e invalidErr) Is(target error) bool { return target == ErrInvalid }

func invalid(format string, a ...any) error {
	return invalidErr{msg: fmt.Sprintf(format, a...)}
}

// Enroller creates routers and the settings they need.
type Enroller struct {
	db    *pgxpool.Pool
	ipam  *IPAM
	vault Vault

	// Our side of the tunnel, the same for every router.
	//
	// ServerPublicKey is the public half of wg_private_key. It is written into
	// every router's config, which is why that key can never be regenerated:
	// a new one silently breaks every router already in the field.
	ServerPublicKey string
	ServerEndpoint  string // host:port reachable from a Yemeni mobile network
	ServerTunnelIP  netip.Addr
	Realm           string

	// Garden is the list of addresses a customer may reach before paying.
	Garden Garden

	// RADIUSTimeout is not optional and not defaulted here. See
	// RouterConfig.RADIUSTimeout: our server is ~150 ms from Yemen and
	// MikroTik's default is 300 ms, which turns ordinary packet loss into
	// login failures that look random.
	RADIUSTimeout   time.Duration
	InterimInterval time.Duration
	HotspotProfile  string
}

func NewEnroller(db *pgxpool.Pool, ipam *IPAM, vault Vault) *Enroller {
	return &Enroller{
		db:              db,
		ipam:            ipam,
		vault:           vault,
		RADIUSTimeout:   3 * time.Second,
		InterimInterval: 5 * time.Minute,
		Realm:           "nl",

		// hsprof1, because that is what RouterOS itself creates.
		//
		// This was "netlink", which sounds right and exists on no router
		// anywhere: `/ip hotspot setup` makes a profile called hsprof1. So every
		// enrolment would have produced a config whose hotspot section matched
		// nothing, taken the "no such profile" branch, and left the hotspot
		// never told to use RADIUS — while the tunnel came up and the router
		// looked enrolled.
		//
		// It is a per-router fact, not a constant: an operator may have renamed
		// his. Hence the -hotspot-profile flag on enrol.
		HotspotProfile: "hsprof1",
	}
}

// Request is what an operator supplies. Nothing secret is in here: every
// secret is generated by us, so an operator cannot choose a weak one and a
// leaked request form is not a leaked credential.
type Request struct {
	OperatorID      uuid.UUID
	SiteID          uuid.UUID
	Name            string // "Al-Noor Internet, counter"
	NASIdentifier   string // what the router puts in NAS-Identifier
	RouterOSVersion string
	BoardModel      string
	ListenPort      int // the router's WireGuard port

	// HotspotProfile overrides the Enroller's default for this one router.
	//
	// Per-router because it is a fact about the operator's hardware, not about
	// us: hsprof1 is what `/ip hotspot setup` creates and is right on most
	// routers, and wrong on any where somebody renamed it. The Enroller holds
	// the default, but it is shared by every request, so a caller that needs a
	// different one has to say so here rather than by changing shared state.
	HotspotProfile string
}

// Enrolment is the result. Config is the only part the operator needs.
type Enrolment struct {
	RouterID uuid.UUID
	TunnelIP netip.Addr
	Revision int

	// Config is the RouterOS script to paste. It contains the RADIUS shared
	// secret and the preshared key in the clear, because the router needs
	// them. It must never be logged or stored unredacted — see Redact.
	Config string
}

// Enrol reserves everything a router needs and returns its configuration.
//
// The router is left in status 'enrolling'. It cannot authenticate anybody
// until Confirm records its public key and something syncs the server side.
//
// ─── Why the audit row is written last, and not in a transaction ─────────
//
// Everywhere else in this system the audit row commits with the change it
// records. Enrolment cannot: it is deliberately several transactions, because
// IPAM.Assign takes an advisory lock in its own, and holding that across the
// whole of enrolment would serialise every enrolment behind the slowest one.
//
// So one row is written at the end describing the enrolment as a whole. That is
// the honest record of what happened — an operator asked for a router and got
// one — rather than five fragments of a process, four of which mean nothing on
// their own. The cost is that a crash mid-way leaves rows with no audit entry;
// Enrol is idempotent on nas_identifier, so the retry that follows records it.
func (e *Enroller) Enrol(ctx context.Context, actor audit.Actor, req Request) (Enrolment, error) {
	// Checked before anything is created. An enrolment that cannot be recorded
	// must not happen at all, and finding that out after the router row, the
	// address and two secrets exist is too late to undo cleanly.
	if !actor.Valid() {
		return Enrolment{}, ErrBadActor
	}
	if err := e.validate(req); err != nil {
		return Enrolment{}, err
	}

	routerID, err := e.upsertRouter(ctx, req)
	if err != nil {
		return Enrolment{}, err
	}

	// The preshared key is WireGuard's second layer, on top of the public
	// keys. It is what keeps a recorded session unreadable if Curve25519 is
	// ever broken, so it is worth the one extra line in the router config.
	psk, err := randomBase64Key()
	if err != nil {
		return Enrolment{}, fmt.Errorf("preshared key: %w", err)
	}
	sealedPSK, err := e.vault.Seal(routerID.String(), psk)
	if err != nil {
		return Enrolment{}, fmt.Errorf("seal preshared key: %w", err)
	}

	// Public key empty: the router has not told us its key yet, and will not
	// until the operator runs this config. Assign stores NULL for it.
	tunnelIP, err := e.ipam.Assign(ctx, routerID, "", sealedPSK)
	if err != nil {
		return Enrolment{}, fmt.Errorf("assign tunnel address: %w", err)
	}

	// Hex, not base64. This value is pasted into a RouterOS script and into
	// FreeRADIUS's clients.conf, and base64's +, / and = are all characters
	// one of those two treats specially. 32 bytes of hex has no character that
	// needs quoting anywhere, which removes a whole class of "the secret is
	// right but authentication fails" problem.
	secret, err := randomHex(32)
	if err != nil {
		return Enrolment{}, fmt.Errorf("radius secret: %w", err)
	}
	sealedSecret, err := e.vault.Seal(routerID.String(), secret)
	if err != nil {
		return Enrolment{}, fmt.Errorf("seal radius secret: %w", err)
	}

	// ON CONFLICT DO UPDATE rather than DO NOTHING. A second Enrol for the
	// same router mints a new secret and must store it, or the config handed
	// out would not match what the server will accept.
	const upsertClient = `
		INSERT INTO radius_clients (router_id, secret_encrypted)
		VALUES ($1, $2)
		ON CONFLICT (router_id) DO UPDATE
		   SET secret_encrypted = EXCLUDED.secret_encrypted,
		       rotated_at       = now()`

	if _, err := e.db.Exec(ctx, upsertClient, routerID, sealedSecret); err != nil {
		return Enrolment{}, fmt.Errorf("store radius secret: %w", err)
	}

	revision, err := e.nextRevision(ctx, routerID)
	if err != nil {
		return Enrolment{}, err
	}

	config, err := Render(RouterConfig{
		NASIdentifier:   req.NASIdentifier,
		RouterOSVersion: req.RouterOSVersion,
		TunnelIP:        tunnelIP,
		ListenPort:      req.ListenPort,
		ServerPublicKey: e.ServerPublicKey,
		PresharedKey:    psk,
		ServerEndpoint:  e.ServerEndpoint,
		ServerTunnelIP:  e.ServerTunnelIP,
		RADIUSServers:   []netip.Addr{e.ServerTunnelIP},
		RADIUSSecret:    secret,
		Realm:           e.Realm,
		RADIUSTimeout:   e.RADIUSTimeout,
		InterimInterval: e.InterimInterval,
		HotspotProfile:  hotspotProfile(req.HotspotProfile, e.HotspotProfile),
		Garden:          e.Garden,
		Revision:        revision,
	})
	if err != nil {
		return Enrolment{}, fmt.Errorf("render config: %w", err)
	}

	// Redacted before it is stored. config_revisions is what somebody reads to
	// compare the router against the database, and without Redact that table
	// would be a list of every RADIUS secret and preshared key in the company
	// — in a table nobody thinks of as secret.
	const recordRevision = `
		INSERT INTO config_revisions (id, router_id, revision, config, result)
		VALUES ($1, $2, $3, $4, 'dry_run')
		ON CONFLICT (router_id, revision) DO NOTHING`

	if _, err := e.db.Exec(ctx, recordRevision, uuid.New(), routerID,
		revision, Redact(config)); err != nil {
		return Enrolment{}, fmt.Errorf("record revision: %w", err)
	}

	// Nothing secret in here. The config contains the RADIUS secret and the
	// preshared key in the clear and this table is read by reports and exported
	// for disputes, so what goes in is the facts a reader needs: which operator,
	// which NAS identifier, which address.
	//
	// The NAS identifier especially. It is what decides which operator is paid
	// for a session, so "who filed this router under this operator" is the one
	// question this row has to be able to answer.
	entry := actor.Entry(audit.RouterEnrolled)
	entry.TargetType = "router"
	entry.TargetID = &routerID
	entry.After = map[string]any{
		"operatorId":      req.OperatorID.String(),
		"siteId":          req.SiteID.String(),
		"name":            req.Name,
		"nasIdentifier":   req.NASIdentifier,
		"tunnelIp":        tunnelIP.String(),
		"routerosVersion": req.RouterOSVersion,
		"revision":        revision,
	}
	if err := audit.Log(ctx, e.db, entry); err != nil {
		// Reported, not swallowed. The router exists either way, but an
		// enrolment nobody can attribute is the exact situation this package was
		// changed to end — so the caller is told, and a retry records it.
		return Enrolment{}, fmt.Errorf("record enrolment in the audit log: %w", err)
	}

	return Enrolment{
		RouterID: routerID,
		TunnelIP: tunnelIP,
		Revision: revision,
		Config:   config,
	}, nil
}

// Confirm records the public key the router generated.
//
// Until this is called the router holds an address and cannot connect: there
// is no peer for it on our side, because we do not know what key to trust.
func (e *Enroller) Confirm(ctx context.Context, actor audit.Actor,
	routerID uuid.UUID, publicKey string) error {

	if !actor.Valid() {
		return ErrBadActor
	}

	// 44 characters of base64 decoding to 32 bytes. Checked here rather than
	// left to the CHECK constraint so the error says what is wrong with the
	// value, instead of naming a constraint.
	raw, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil || len(raw) != 32 {
		return fmt.Errorf("%w: expected 44 characters of base64 for 32 bytes, got %d characters",
			ErrBadPublicKey, len(publicKey))
	}

	return e.inTx(ctx, func(tx pgx.Tx) error {
		// The old key is read so the audit row can say what it replaced. A
		// second Confirm with a different key silently re-points the tunnel at
		// different hardware, and without the previous value there is no way to
		// tell afterwards that it ever happened.
		var previous *string
		const read = `SELECT public_key FROM wg_peers WHERE router_id = $1 FOR UPDATE`
		if err := tx.QueryRow(ctx, read, routerID).Scan(&previous); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: %s", ErrNotEnrolled, routerID)
			}
			return err
		}

		if _, err := tx.Exec(ctx,
			`UPDATE wg_peers SET public_key = $2 WHERE router_id = $1`,
			routerID, publicKey); err != nil {
			return fmt.Errorf("record public key: %w", err)
		}

		entry := actor.Entry(audit.RouterConfirmed)
		entry.TargetType = "router"
		entry.TargetID = &routerID
		if previous != nil {
			entry.Before = map[string]any{"publicKey": *previous}
		}
		// The public key is not a secret — that is what public means. It is the
		// one value in enrolment that can safely be written down, and it is the
		// value somebody needs when a router stops handshaking.
		entry.After = map[string]any{"publicKey": publicKey}
		return audit.Log(ctx, tx, entry)
	})
}

// inTx runs fn in a transaction and commits only if it returns nil.
func (e *Enroller) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := e.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// GoLive marks a router as serving customers.
//
// Separate from Confirm on purpose. A router with a public key can carry
// traffic; whether it should is a decision about whether the walled garden was
// tested and the operator was paid. The schema's own comment says it: "A router
// only becomes live after every check passes. Green means verified, not
// asserted."
func (e *Enroller) GoLive(ctx context.Context, actor audit.Actor, routerID uuid.UUID) error {
	if !actor.Valid() {
		return ErrBadActor
	}

	return e.inTx(ctx, func(tx pgx.Tx) error {
		const q = `
			UPDATE routers SET status = 'live'
			WHERE id = $1
			  AND status = 'enrolling'
			  AND EXISTS (
			      SELECT 1 FROM wg_peers
			      WHERE router_id = $1 AND public_key IS NOT NULL
			  )`

		tag, err := tx.Exec(ctx, q, routerID)
		if err != nil {
			return fmt.Errorf("go live: %w", err)
		}
		if tag.RowsAffected() == 0 {
			// Say which of the three it was, rather than "0 rows".
			var status string
			var hasKey bool
			const check = `
				SELECT r.status, (p.public_key IS NOT NULL)
				FROM routers r LEFT JOIN wg_peers p ON p.router_id = r.id
				WHERE r.id = $1`
			if err := tx.QueryRow(ctx, check, routerID).Scan(&status, &hasKey); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return fmt.Errorf("%w: %s", ErrNoRouter, routerID)
				}
				return err
			}
			switch {
			case status == "live":
				return fmt.Errorf("%w: %s", ErrAlreadyLive, routerID)
			case !hasKey:
				return fmt.Errorf("%w: no public key recorded yet, run confirm first",
					ErrNotEnrolled)
			default:
				return fmt.Errorf("router %s is %s, not enrolling", routerID, status)
			}
		}

		entry := actor.Entry(audit.RouterWentLive)
		entry.TargetType = "router"
		entry.TargetID = &routerID
		entry.Before = map[string]any{"status": "enrolling"}
		entry.After = map[string]any{"status": "live"}
		return audit.Log(ctx, tx, entry)
	})
}

// upsertRouter finds or creates the router row, keyed on nas_identifier.
//
// nas_identifier is the natural key, not the name: it is what the router puts
// in every RADIUS packet, and therefore what decides which operator gets paid
// for a session. Two routers sharing one would silently pay the wrong person.
func (e *Enroller) upsertRouter(ctx context.Context, req Request) (uuid.UUID, error) {
	// Check the foreign keys first, so the error names the missing thing
	// rather than quoting a constraint.
	var exists bool
	if err := e.db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM operators WHERE id = $1)`,
		req.OperatorID).Scan(&exists); err != nil {
		return uuid.Nil, err
	}
	if !exists {
		return uuid.Nil, fmt.Errorf("%w: %s", ErrNoOperator, req.OperatorID)
	}

	var siteOperator uuid.UUID
	err := e.db.QueryRow(ctx,
		`SELECT operator_id FROM sites WHERE id = $1`, req.SiteID).Scan(&siteOperator)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, fmt.Errorf("%w: %s", ErrNoSite, req.SiteID)
	} else if err != nil {
		return uuid.Nil, err
	}
	if siteOperator != req.OperatorID {
		// Not a foreign key violation, so nothing in the database would have
		// caught it. A router filed under the wrong operator credits its
		// sessions to the wrong person, which is a money bug.
		return uuid.Nil, fmt.Errorf(
			"site %s belongs to operator %s, not %s",
			req.SiteID, siteOperator, req.OperatorID)
	}

	const q = `
		INSERT INTO routers
			(id, site_id, operator_id, name, nas_identifier,
			 routeros_version, board_model, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'enrolling')
		ON CONFLICT (nas_identifier) DO UPDATE
		   SET name             = EXCLUDED.name,
		       routeros_version = EXCLUDED.routeros_version,
		       board_model      = EXCLUDED.board_model
		RETURNING id, site_id, operator_id`

	var id, gotSite, gotOperator uuid.UUID
	if err := e.db.QueryRow(ctx, q, uuid.New(), req.SiteID, req.OperatorID,
		req.Name, req.NASIdentifier, req.RouterOSVersion, req.BoardModel,
	).Scan(&id, &gotSite, &gotOperator); err != nil {
		return uuid.Nil, fmt.Errorf("create router: %w", err)
	}

	// The upsert matched an existing row belonging to somebody else. Refuse
	// rather than move it: a NAS identifier changing hands is either a mistake
	// or an attempt to redirect another operator's revenue.
	if gotOperator != req.OperatorID || gotSite != req.SiteID {
		return uuid.Nil, fmt.Errorf("%w: %q is router %s at site %s, operator %s",
			ErrNASTaken, req.NASIdentifier, id, gotSite, gotOperator)
	}

	return id, nil
}

// nextRevision is 1 for a new router, or one past the highest recorded.
func (e *Enroller) nextRevision(ctx context.Context, routerID uuid.UUID) (int, error) {
	const q = `
		SELECT COALESCE(MAX(revision), 0) + 1
		FROM config_revisions WHERE router_id = $1`

	var n int
	if err := e.db.QueryRow(ctx, q, routerID).Scan(&n); err != nil {
		return 0, fmt.Errorf("next revision: %w", err)
	}
	return n, nil
}

func (e *Enroller) validate(req Request) error {
	switch {
	case e.ServerPublicKey == "":
		return fmt.Errorf("%w: ServerPublicKey", ErrServerIncomplete)
	case e.ServerEndpoint == "":
		return fmt.Errorf("%w: ServerEndpoint", ErrServerIncomplete)
	case !e.ServerTunnelIP.IsValid():
		return fmt.Errorf("%w: ServerTunnelIP", ErrServerIncomplete)
	case req.NASIdentifier == "":
		return invalid("a NAS identifier is required: it is how a session is credited")
	case req.Name == "":
		return invalid("a name is required")
	case req.ListenPort <= 0 || req.ListenPort > 65535:
		return invalid("%d is not a port", req.ListenPort)
	}
	return supportsWireGuard(req.RouterOSVersion)
}

// hotspotProfile picks the per-router override, or the Enroller's default.
//
// Not just `if req != "" { req }` inline at the call site, because the fallback
// is the interesting part: a caller who omits it must get hsprof1 rather than an
// empty profile name, and an empty one would render a config whose hotspot
// section matches nothing on the router and silently never uses RADIUS.
func hotspotProfile(perRouter, def string) string {
	if perRouter != "" {
		return perRouter
	}
	return def
}

// randomBase64Key makes a 32-byte key in the form WireGuard expects.
func randomBase64Key() (string, error) {
	var b [32]byte
	if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b[:]), nil
}

// randomHex makes n random bytes as hex.
func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
