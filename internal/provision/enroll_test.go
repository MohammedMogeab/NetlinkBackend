package provision_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net/netip"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/provision"
)

// These need a real PostgreSQL, like the IPAM tests. Enrolment is mostly about
// what the database refuses — a NAS identifier already taken, a site belonging
// to another operator — and a fake cannot refuse anything.

func newEnroller(t *testing.T) (*provision.Enroller, *pgxpool.Pool, provision.Vault) {
	t.Helper()
	ipam, db := newIPAM(t)

	// The real vault, not a stub. Sealing is what turns a secret into the bytes
	// the database stores, and a stub that returned the plaintext would let a
	// test pass while the column held a readable secret.
	var key [32]byte
	if _, err := io.ReadFull(rand.Reader, key[:]); err != nil {
		t.Fatal(err)
	}
	vault, err := code.NewVault(key[:])
	if err != nil {
		t.Fatal(err)
	}

	e := provision.NewEnroller(db, ipam, vault)
	e.ServerPublicKey = pubKey(99)
	e.ServerEndpoint = "aaa.netlinks.dev:51820"
	e.ServerTunnelIP = netip.MustParseAddr("10.77.0.1")

	// A garden, because enrolment now refuses without one. These tests had
	// none, and every router they created would have shipped with an empty
	// walled garden — the failure the guard was added for. The tests were
	// wrong in exactly the way the production code was.
	e.Garden = provision.BuildGarden(
		"api-staging.netlinks.dev", "",
		[]string{"jaib.com.ye", "jawali.com.ye"}, nil)

	// The vault comes back too, so a test can build a Syncer that reads with
	// the same key the Enroller sealed with. Reaching it through the Enroller
	// would mean an exported accessor that exists only for tests.
	return e, db, vault
}

// newOperatorAndSite makes a fresh pair, because tests that check the wrong
// operator is refused need two that really are different.
func newOperatorAndSite(t *testing.T, db *pgxpool.Pool) (uuid.UUID, uuid.UUID) {
	t.Helper()
	op := must(uuid.NewV7())
	site := must(uuid.NewV7())
	mustExec(t, db, `INSERT INTO operators (id, legal_name, status)
	                 VALUES ($1, 'Enrol Test', 'active')`, op)
	mustExec(t, db, `INSERT INTO sites (id, operator_id, name, city)
	                 VALUES ($1, $2, 'Shop', 'Sanaa')`, site, op)
	return op, site
}

func request(op, site uuid.UUID, nas string) provision.Request {
	return provision.Request{
		OperatorID:      op,
		SiteID:          site,
		Name:            "Counter router",
		NASIdentifier:   nas,
		RouterOSVersion: "7.14.2",
		BoardModel:      "hAP ac2",
		ListenPort:      13231,
	}
}

func uniqueNAS(t *testing.T) string {
	t.Helper()
	// nas_identifier is unique across the whole table and these tests share a
	// database with the store tests, so a fixed name collides.
	return "enrol-" + must(uuid.NewV7()).String()[:12]
}

func TestEnrolGivesTheRouterAnAddressAndAConfig(t *testing.T) {
	e, db, _ := newEnroller(t)
	ctx := context.Background()
	op, site := newOperatorAndSite(t, db)

	got, err := e.Enrol(ctx, request(op, site, uniqueNAS(t)))
	if err != nil {
		t.Fatal(err)
	}

	if !got.TunnelIP.IsValid() {
		t.Error("no tunnel address assigned")
	}
	if got.TunnelIP.String() == "10.77.0.1" {
		t.Error("the router was given the server's own address")
	}
	if got.Revision != 1 {
		t.Errorf("first revision is %d, want 1", got.Revision)
	}
	if got.Config == "" {
		t.Fatal("no config returned; the operator has nothing to paste")
	}

	// The config must actually contain the router's own address, or the
	// operator pastes something that cannot work.
	if !strings.Contains(got.Config, got.TunnelIP.String()) {
		t.Errorf("config does not mention the assigned address %s", got.TunnelIP)
	}

	// status stays 'enrolling'. A router that could authenticate customers
	// before anyone checked its walled garden is how a site goes live broken.
	var status string
	if err := db.QueryRow(ctx,
		`SELECT status FROM routers WHERE id = $1`, got.RouterID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "enrolling" {
		t.Errorf("status is %q straight after Enrol, want enrolling", status)
	}
}

// Enrolment happens over a phone connection from a shop. It will be
// interrupted, and a retry must not consume a second address or make a twin.
func TestEnrolTwiceIsTheSameRouter(t *testing.T) {
	e, db, _ := newEnroller(t)
	ctx := context.Background()
	op, site := newOperatorAndSite(t, db)
	nas := uniqueNAS(t)

	first, err := e.Enrol(ctx, request(op, site, nas))
	if err != nil {
		t.Fatal(err)
	}
	second, err := e.Enrol(ctx, request(op, site, nas))
	if err != nil {
		t.Fatal(err)
	}

	if first.RouterID != second.RouterID {
		t.Errorf("two routers created: %s and %s", first.RouterID, second.RouterID)
	}
	if first.TunnelIP != second.TunnelIP {
		t.Errorf("address changed on retry: %s then %s", first.TunnelIP, second.TunnelIP)
	}

	var n int
	if err := db.QueryRow(ctx,
		`SELECT count(*) FROM routers WHERE nas_identifier = $1`, nas).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d rows for one NAS identifier", n)
	}
}

// The secret changes on a retry, so the stored one must change with it.
// Otherwise the operator pastes a config the server will reject.
func TestEnrolAgainStoresTheNewSecret(t *testing.T) {
	e, db, _ := newEnroller(t)
	ctx := context.Background()
	op, site := newOperatorAndSite(t, db)
	nas := uniqueNAS(t)

	first, err := e.Enrol(ctx, request(op, site, nas))
	if err != nil {
		t.Fatal(err)
	}
	var before []byte
	if err := db.QueryRow(ctx,
		`SELECT secret_encrypted FROM radius_clients WHERE router_id = $1`,
		first.RouterID).Scan(&before); err != nil {
		t.Fatal(err)
	}

	if _, err := e.Enrol(ctx, request(op, site, nas)); err != nil {
		t.Fatal(err)
	}
	var after []byte
	if err := db.QueryRow(ctx,
		`SELECT secret_encrypted FROM radius_clients WHERE router_id = $1`,
		first.RouterID).Scan(&after); err != nil {
		t.Fatal(err)
	}

	if string(before) == string(after) {
		t.Error("the stored secret did not change, so the new config would be rejected")
	}
}

// A router filed under the wrong operator credits its sessions to the wrong
// person. No foreign key catches it, because both ids are individually valid.
func TestEnrolRefusesASiteBelongingToAnotherOperator(t *testing.T) {
	e, db, _ := newEnroller(t)
	ctx := context.Background()

	_, siteA := newOperatorAndSite(t, db)
	opB, _ := newOperatorAndSite(t, db)

	_, err := e.Enrol(ctx, request(opB, siteA, uniqueNAS(t)))
	if err == nil {
		t.Fatal("enrolled a router at another operator's site; sessions would pay the wrong person")
	}
	if !strings.Contains(err.Error(), "belongs to operator") {
		t.Errorf("error does not explain the mismatch: %v", err)
	}
}

// Taking over somebody else's NAS identifier would redirect their revenue.
func TestEnrolRefusesToStealANASIdentifier(t *testing.T) {
	e, db, _ := newEnroller(t)
	ctx := context.Background()
	opA, siteA := newOperatorAndSite(t, db)
	opB, siteB := newOperatorAndSite(t, db)
	nas := uniqueNAS(t)

	if _, err := e.Enrol(ctx, request(opA, siteA, nas)); err != nil {
		t.Fatal(err)
	}

	_, err := e.Enrol(ctx, request(opB, siteB, nas))
	if !errors.Is(err, provision.ErrNASTaken) {
		t.Fatalf("second operator took the identifier: %v", err)
	}
}

// RouterOS 6 has no WireGuard, so RADIUS would have to cross the public
// internet in the clear. Refuse before anything is written.
func TestEnrolRefusesRouterOS6(t *testing.T) {
	e, db, _ := newEnroller(t)
	ctx := context.Background()
	op, site := newOperatorAndSite(t, db)

	req := request(op, site, uniqueNAS(t))
	req.RouterOSVersion = "6.49.10"

	_, err := e.Enrol(ctx, req)
	if !errors.Is(err, provision.ErrNeedsV7) {
		t.Fatalf("accepted RouterOS 6: %v", err)
	}

	// And nothing was written, so a later retry on an upgraded router starts
	// clean rather than finding a half-made record.
	var n int
	if err := db.QueryRow(ctx,
		`SELECT count(*) FROM routers WHERE nas_identifier = $1`,
		req.NASIdentifier).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d router rows written despite refusing the version", n)
	}
}

// config_revisions is what somebody reads to compare a router against the
// database. If the secrets are in it, that table is a list of every shared
// secret in the company, in a place nobody thinks of as secret.
func TestTheStoredRevisionHasNoSecretsInIt(t *testing.T) {
	e, db, _ := newEnroller(t)
	ctx := context.Background()
	op, site := newOperatorAndSite(t, db)

	got, err := e.Enrol(ctx, request(op, site, uniqueNAS(t)))
	if err != nil {
		t.Fatal(err)
	}

	// Pull the secret out of the config the operator was given, then look for
	// it in what we stored. Taking it from the config rather than regenerating
	// it means this tests the real value that was handed out.
	secret := valueAfter(got.Config, "secret=")
	if secret == "" {
		t.Fatal("could not find the RADIUS secret in the rendered config")
	}
	psk := valueAfter(got.Config, "preshared-key=")
	if psk == "" {
		t.Fatal("could not find the preshared key in the rendered config")
	}

	var stored string
	if err := db.QueryRow(ctx,
		`SELECT config FROM config_revisions WHERE router_id = $1 AND revision = $2`,
		got.RouterID, got.Revision).Scan(&stored); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(stored, secret) {
		t.Error("the RADIUS shared secret was stored in config_revisions")
	}
	if strings.Contains(stored, psk) {
		t.Error("the preshared key was stored in config_revisions")
	}
}

// The database must hold ciphertext, not the secret. A stolen dump is the whole
// reason for encrypting these.
func TestTheDatabaseHoldsCiphertextNotTheSecret(t *testing.T) {
	e, db, _ := newEnroller(t)
	ctx := context.Background()
	op, site := newOperatorAndSite(t, db)

	got, err := e.Enrol(ctx, request(op, site, uniqueNAS(t)))
	if err != nil {
		t.Fatal(err)
	}
	secret := valueAfter(got.Config, "secret=")

	var sealed []byte
	if err := db.QueryRow(ctx,
		`SELECT secret_encrypted FROM radius_clients WHERE router_id = $1`,
		got.RouterID).Scan(&sealed); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(sealed), secret) {
		t.Fatal("the shared secret is readable in the database")
	}
	if len(sealed) == 0 {
		t.Fatal("nothing was stored")
	}
}

func TestConfirmRejectsSomethingThatIsNotAKey(t *testing.T) {
	e, db, _ := newEnroller(t)
	ctx := context.Background()
	op, site := newOperatorAndSite(t, db)

	got, err := e.Enrol(ctx, request(op, site, uniqueNAS(t)))
	if err != nil {
		t.Fatal(err)
	}

	for _, bad := range []string{"", "KEY1", "not base64 at all!!", base64.StdEncoding.EncodeToString([]byte("too short"))} {
		if err := e.Confirm(ctx, got.RouterID, bad); !errors.Is(err, provision.ErrBadPublicKey) {
			t.Errorf("accepted %q as a public key: %v", bad, err)
		}
	}
}

func TestGoLiveNeedsAPublicKeyFirst(t *testing.T) {
	e, db, _ := newEnroller(t)
	ctx := context.Background()
	op, site := newOperatorAndSite(t, db)

	got, err := e.Enrol(ctx, request(op, site, uniqueNAS(t)))
	if err != nil {
		t.Fatal(err)
	}

	// No key recorded yet: a live router with no peer on our side is a router
	// that says it is working and cannot pass a packet.
	if err := e.GoLive(ctx, got.RouterID); !errors.Is(err, provision.ErrNotEnrolled) {
		t.Fatalf("went live with no public key: %v", err)
	}

	if err := e.Confirm(ctx, got.RouterID, pubKey(7)); err != nil {
		t.Fatal(err)
	}
	if err := e.GoLive(ctx, got.RouterID); err != nil {
		t.Fatal(err)
	}

	var status string
	if err := db.QueryRow(ctx,
		`SELECT status FROM routers WHERE id = $1`, got.RouterID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "live" {
		t.Errorf("status is %q, want live", status)
	}

	// Twice should say so plainly rather than silently doing nothing.
	if err := e.GoLive(ctx, got.RouterID); !errors.Is(err, provision.ErrAlreadyLive) {
		t.Errorf("second GoLive gave %v, want ErrAlreadyLive", err)
	}
}

// valueAfter pulls the value following key on the line that contains it,
// stopping at a quote, space or backslash. The rendered config quotes values,
// so this matches what Redact has to find.
func valueAfter(config, key string) string {
	for _, line := range strings.Split(config, "\n") {
		i := strings.Index(line, key)
		if i < 0 {
			continue
		}
		rest := line[i+len(key):]
		rest = strings.TrimPrefix(rest, `"`)
		if j := strings.IndexAny(rest, `" \`); j >= 0 {
			rest = rest[:j]
		}
		if rest != "" {
			return rest
		}
	}
	return ""
}

// The one property the whole feature rests on: the secret handed to the router
// must be the one the server will accept.
//
// Everything else can be right and this wrong — the router enrolled, the peer
// present, the tunnel up — and every customer at that shop is rejected with a
// log line saying the password was bad. It was verified by hand once; that is
// not a thing to verify by hand.
func TestTheRouterAndTheServerGetTheSameSecret(t *testing.T) {
	e, db, v := newEnroller(t)
	ctx := context.Background()
	op, site := newOperatorAndSite(t, db)

	got, err := e.Enrol(ctx, request(op, site, uniqueNAS(t)))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Confirm(ctx, got.RouterID, pubKey(42)); err != nil {
		t.Fatal(err)
	}

	// What the operator pastes into the router.
	inRouter := valueAfter(got.Config, "secret=")
	if len(inRouter) != 64 {
		t.Fatalf("router config secret is %d characters, want 64 hex", len(inRouter))
	}

	// What the server will accept, read back through the database and the
	// vault — the same path sync uses.
	clients, err := provision.NewSyncer(db, v).Clients(ctx)
	if err != nil {
		t.Fatal(err)
	}

	var onServer string
	for _, c := range clients {
		if c.Address == got.TunnelIP {
			onServer = c.Secret
		}
	}
	if onServer == "" {
		t.Fatalf("no RADIUS client for %s; the router could not authenticate at all", got.TunnelIP)
	}

	if inRouter != onServer {
		t.Error("the router was given a different secret from the one the server accepts")
	}

	// And the preshared key, for the same reason one layer down: a mismatch
	// there means the tunnel never comes up rather than logins failing.
	peers, err := provision.NewSyncer(db, v).Peers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	inRouterPSK := valueAfter(got.Config, "preshared-key=")
	var onServerPSK string
	for _, p := range peers {
		if p.Address == got.TunnelIP {
			onServerPSK = p.PresharedKey
		}
	}
	if inRouterPSK == "" || inRouterPSK != onServerPSK {
		t.Error("the preshared keys differ, so the tunnel would never come up")
	}
}

// A router with an empty walled garden is the worst kind of broken: it works.
//
// The tunnel comes up, RADIUS answers, the operator sees a live router. But a
// customer with no data opens the app to buy some and reaches nothing — not an
// error page, nothing — so the site never sells and looks like a bad location.
//
// Garden.Empty() existed with a comment saying exactly this and was called by
// nothing, while netlink-provision set no garden at all.
func TestEnrolRefusesAnEmptyWalledGarden(t *testing.T) {
	e, db, _ := newEnroller(t)
	ctx := context.Background()
	op, site := newOperatorAndSite(t, db)

	e.Garden = provision.Garden{} // as the tool actually had it

	_, err := e.Enrol(ctx, request(op, site, uniqueNAS(t)))
	if err == nil {
		t.Fatal("enrolled a router whose customers could not reach the app")
	}
	if !strings.Contains(err.Error(), "walled garden is empty") {
		t.Errorf("error does not say what is wrong: %v", err)
	}
}

// hsprof1 is what `/ip hotspot setup` creates. The default was "netlink", a
// profile that exists on no router anywhere, so every generated config would
// have matched nothing, skipped the hotspot section, and left the router
// enrolled with a hotspot that never uses RADIUS.
func TestTheHotspotProfileDefaultsToWhatRouterOSActuallyCreates(t *testing.T) {
	e, db, _ := newEnroller(t)
	ctx := context.Background()
	op, site := newOperatorAndSite(t, db)

	got, err := e.Enrol(ctx, request(op, site, uniqueNAS(t)))
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(got.Config, `find name="hsprof1"`) {
		t.Error("the config does not target hsprof1, so it matches no real router")
	}
	if strings.Contains(got.Config, `find name="netlink"`) {
		t.Error("the config targets a profile called netlink, which no router has")
	}
}
