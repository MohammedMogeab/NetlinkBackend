// netlink-provision enrols routers and writes the server's side of it.
//
// Everything a router needs is a row in the database. This is the only tool
// that creates those rows, and the only thing that turns them into the two
// files the server actually reads:
//
//	wg-netlink.conf   which routers may enter the tunnel
//	clients.conf      which routers RADIUS will answer
//
//	netlink-provision operator  -name "Al-Noor Internet"
//	netlink-provision site      -operator <id> -name "Main branch" -city Sanaa
//	netlink-provision enrol     -site <id> -name "Counter" -nas nl-sanaa-01 \
//	                            -version 7.14.2 > router.rsc
//	netlink-provision confirm   -router <id> -key <the router's public key>
//	netlink-provision sync      -reload
//	netlink-provision golive    -router <id>
//
// Enrolment is split because a router generates its own WireGuard private key
// and never sends it. Between enrol and confirm the router holds an address and
// cannot connect, which is a real state rather than a gap.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/provision"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	cmds := map[string]func(context.Context, []string) error{
		"operator": cmdOperator,
		"site":     cmdSite,
		"enrol":    cmdEnrol,
		"enroll":   cmdEnrol, // both spellings; nobody should have to guess
		"confirm":  cmdConfirm,
		"golive":   cmdGoLive,
		"sync":     cmdSync,
		"list":     cmdList,
	}

	run, ok := cmds[os.Args[1]]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if err := run(ctx, os.Args[2:]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `netlink-provision — enrol routers and write the server's side

  operator  -name              create an operator
  site      -operator -name    create a site under an operator
  enrol     -site -name -nas   reserve everything a router needs; prints its config
  confirm   -router -key       record the public key the router generated
  golive    -router            let the router serve customers
  sync      [-reload]          write wg-netlink.conf and clients.conf from the database
  list                         every router and where it got to

Environment:
  DATABASE_URL          required
  PROVISION_VAULT_KEY   required, 64 hex characters, encrypts router secrets
  WG_PRIVATE_KEY        required for sync
  WG_SERVER_ENDPOINT    required for enrol, e.g. aaa.netlinks.dev:51820
  WG_SERVER_PUBLIC_KEY  required for enrol

  API_DOMAIN            required for enrol — the walled garden
  CDN_DOMAIN            optional
  SITE_DOMAIN           optional — the public site, so the policy is reachable
  PAYMENT_HOSTS         comma separated, e.g. jaib.com.ye,jawali.com.ye

The walled garden is what a customer may reach before he has paid. Enrol
refuses without one: a customer with no data would open the app, reach
nothing, and see no error — and the site would look like a bad location
rather than a broken router.
`)
}

// ─── Wiring ──────────────────────────────────────────────────────────────

func connect(ctx context.Context) (*pgxpool.Pool, error) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return nil, errors.New("DATABASE_URL is not set")
	}
	return pgxpool.New(ctx, url)
}

// vault refuses to invent a key.
//
// A tool that generated one when the variable was missing would encrypt the
// first router's secrets with a key that disappears when the process does, and
// the failure would surface much later as a router that cannot authenticate.
func vault() (*code.Vault, error) {
	raw := os.Getenv("PROVISION_VAULT_KEY")
	if raw == "" {
		return nil, errors.New("PROVISION_VAULT_KEY is not set (64 hex characters; openssl rand -hex 32)")
	}
	key, err := hex.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("PROVISION_VAULT_KEY is not hex: %w", err)
	}
	return code.NewVault(key)
}

func ipamFor(db *pgxpool.Pool) (*provision.IPAM, error) {
	return provision.NewIPAM(db,
		netip.MustParsePrefix("10.77.0.0/24"),
		netip.MustParseAddr("10.77.0.1"))
}

// cliActor records that an action came from this tool, and who was at the shell.
//
// A system actor, not a staff one, because there is no token here and no user id
// to put in the row. Inventing one would be worse than leaving it null: the
// audit log would name a person who did not necessarily do it.
//
// The shell user goes in the reason instead. It is weaker evidence than a token
// — anybody who can run this can set USER — but it is what is available, and it
// is the difference between "a command-line tool did this" and nothing at all.
//
// SUDO_USER first: the wrapper on the server re-execs under sudo, so USER is
// root by the time this runs and SUDO_USER is the person who typed the command.
func cliActor(what string) audit.Actor {
	who := os.Getenv("SUDO_USER")
	if who == "" {
		who = os.Getenv("USER")
	}
	if who == "" {
		who = "an unidentified shell"
	}
	return audit.System(fmt.Sprintf(
		"netlink-provision %s, run on the server by %s", what, who))
}

// ─── Commands ────────────────────────────────────────────────────────────

// cmdOperator and cmdSite go through store.Admin rather than holding their own
// INSERT.
//
// They used to have one each, which meant the HTTP API and this tool were two
// implementations of the same rule — and only one of them would have got the
// audit row, the rate validation, and the "this site belongs to a different
// operator" refusal. Two implementations of a money rule is the shape of bug
// that takes months to find.
func cmdOperator(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("operator", flag.ExitOnError)
	name := fs.String("name", "", "legal name")
	rate := fs.Int64("rate-minor-per-gb", 0,
		"what we pay this operator per GB, in minor units per 10^9 bytes; "+
			"15000 is 150.00 YER per GB. 0 means no rate agreed yet")
	_ = fs.Parse(args)

	if *name == "" {
		return errors.New("-name is required")
	}

	db, err := connect(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	op, err := store.New(db).Admin().CreateOperator(ctx, cliActor("operator add"),
		store.NewOperator{LegalName: *name, RateMinorPerGB: *rate})
	if err != nil {
		return err
	}
	fmt.Println(op.ID)
	return nil
}

func cmdSite(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("site", flag.ExitOnError)
	operator := fs.String("operator", "", "operator id")
	name := fs.String("name", "", "site name")
	city := fs.String("city", "", "city")
	district := fs.String("district", "", "district, optional")
	_ = fs.Parse(args)

	op, err := uuid.Parse(*operator)
	if err != nil {
		return fmt.Errorf("-operator must be a uuid: %w", err)
	}
	if *name == "" || *city == "" {
		return errors.New("-name and -city are required")
	}

	db, err := connect(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	s, err := store.New(db).Admin().CreateSite(ctx, cliActor("site add"),
		store.NewSite{OperatorID: op, Name: *name, City: *city, District: *district})
	if err != nil {
		return err
	}
	fmt.Println(s.ID)
	return nil
}

func cmdEnrol(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("enrol", flag.ExitOnError)
	site := fs.String("site", "", "site id")
	name := fs.String("name", "", "what to call this router")
	nas := fs.String("nas", "", "NAS-Identifier; decides which operator is paid")
	version := fs.String("version", "", "RouterOS version, e.g. 7.14.2")
	board := fs.String("board", "", "board model, e.g. hAP ac2")
	port := fs.Int("port", 13231, "the router's WireGuard listen port")
	// The operator's own hotspot profile name. hsprof1 is what
	// `/ip hotspot setup` creates, so it is right on most routers and wrong
	// on any where somebody renamed it — and the script cannot guess.
	hotspot := fs.String("hotspot-profile", "hsprof1",
		"the router's existing hotspot profile name")
	_ = fs.Parse(args)

	siteID, err := uuid.Parse(*site)
	if err != nil {
		return fmt.Errorf("-site must be a uuid: %w", err)
	}
	if *name == "" || *nas == "" || *version == "" {
		return errors.New("-name, -nas and -version are required")
	}

	db, err := connect(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	v, err := vault()
	if err != nil {
		return err
	}
	ipam, err := ipamFor(db)
	if err != nil {
		return err
	}

	// The operator comes from the site, not from a flag. Asking for both is
	// asking for them to disagree, and a router filed under the wrong operator
	// credits its sessions to the wrong person.
	var operatorID uuid.UUID
	if err := db.QueryRow(ctx,
		`SELECT operator_id FROM sites WHERE id = $1`, siteID).Scan(&operatorID); err != nil {
		return fmt.Errorf("site %s: %w", siteID, err)
	}

	e := provision.NewEnroller(db, ipam, v)
	e.ServerPublicKey = os.Getenv("WG_SERVER_PUBLIC_KEY")
	e.ServerEndpoint = os.Getenv("WG_SERVER_ENDPOINT")
	e.ServerTunnelIP = netip.MustParseAddr("10.77.0.1")

	// The walled garden: what a customer may reach before he has paid.
	//
	// This was not set at all, so every router enrolled by this tool would have
	// been given an empty one. A customer with no data opens the app to buy
	// some and reaches nothing — not an error, nothing — and from the operator's
	// side the site simply never sells, which looks like a bad location.
	// RouterConfig.validate now refuses an empty garden rather than shipping
	// that.
	//
	// PAYMENT_HOSTS is a comma-separated list. It belongs in the database
	// eventually, keyed on which providers are switched on, so that enabling one
	// updates every router without anybody remembering to. Until orders and
	// payments exist there is nothing to read, so it comes from configuration.
	e.Garden = provision.BuildGarden(
		os.Getenv("API_DOMAIN"),
		os.Getenv("CDN_DOMAIN"),
		os.Getenv("SITE_DOMAIN"),
		splitList(os.Getenv("PAYMENT_HOSTS")),
		nil,
	)

	got, err := e.Enrol(ctx, cliActor("enrol"), provision.Request{
		OperatorID:      operatorID,
		SiteID:          siteID,
		Name:            *name,
		NASIdentifier:   *nas,
		RouterOSVersion: *version,
		BoardModel:      *board,
		ListenPort:      *port,
		HotspotProfile:  *hotspot,
	})
	if err != nil {
		return err
	}

	// The config goes to stdout and everything else to stderr, so
	// `> router.rsc` gives a file with only the script in it — and so the
	// secrets in it are never mixed into a log by accident.
	fmt.Fprintf(os.Stderr, "router   %s\naddress  %s\nrevision %d\n\n",
		got.RouterID, got.TunnelIP, got.Revision)
	fmt.Fprintf(os.Stderr,
		"Paste the script into the router, then read its public key with\n"+
			"  /interface/wireguard print\n"+
			"and run\n"+
			"  netlink-provision confirm -router %s -key <public key>\n\n",
		got.RouterID)

	fmt.Print(got.Config)
	return nil
}

func cmdConfirm(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("confirm", flag.ExitOnError)
	router := fs.String("router", "", "router id")
	key := fs.String("key", "", "the public key the router generated")
	_ = fs.Parse(args)

	id, err := uuid.Parse(*router)
	if err != nil {
		return fmt.Errorf("-router must be a uuid: %w", err)
	}

	db, err := connect(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	v, err := vault()
	if err != nil {
		return err
	}
	ipam, err := ipamFor(db)
	if err != nil {
		return err
	}

	if err := provision.NewEnroller(db, ipam, v).
		Confirm(ctx, cliActor("confirm"), id, strings.TrimSpace(*key)); err != nil {
		return err
	}

	fmt.Fprintln(os.Stderr, "recorded. Run `netlink-provision sync -reload` to let it in.")
	return nil
}

func cmdGoLive(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("golive", flag.ExitOnError)
	router := fs.String("router", "", "router id")
	_ = fs.Parse(args)

	id, err := uuid.Parse(*router)
	if err != nil {
		return fmt.Errorf("-router must be a uuid: %w", err)
	}

	db, err := connect(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	v, err := vault()
	if err != nil {
		return err
	}
	ipam, err := ipamFor(db)
	if err != nil {
		return err
	}

	if err := provision.NewEnroller(db, ipam, v).GoLive(ctx, cliActor("golive"), id); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "live.")
	return nil
}

func cmdSync(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	wgPath := fs.String("wg", "/etc/wireguard/wg-netlink.conf", "where to write the tunnel config")
	clientsPath := fs.String("clients", "/opt/netlink/freeradius/clients.conf", "where to write clients.conf")
	iface := fs.String("interface", "wg-netlink", "tunnel interface name")
	reload := fs.Bool("reload", false, "apply the new config to the running services")
	dryRun := fs.Bool("dry-run", false, "print what would be written and change nothing")
	// -print exists so this can run with no write access to anything.
	//
	// On the server the binary runs in a container whose image is distroless
	// nonroot, and /etc/wireguard is root's. Writing from in there failed with
	//
	//     open /etc/wireguard/wg-netlink.conf.new: permission denied
	//
	// The easy answer was to run that container as root with the directory
	// mounted writable. This is better: the container prints one file to stdout
	// and the host writes it, so the container needs no write mount and no root
	// at all. It reads the database and speaks; nothing else.
	print := fs.String("print", "", "print one file to stdout and exit: wg | clients")
	_ = fs.Parse(args)

	db, err := connect(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	v, err := vault()
	if err != nil {
		return err
	}
	s := provision.NewSyncer(db, v)

	peers, err := s.Peers(ctx)
	if err != nil {
		return err
	}
	clients, err := s.Clients(ctx)
	if err != nil {
		return err
	}

	wgConf, err := provision.RenderWireGuard(provision.TunnelConfig{
		Address:    netip.MustParsePrefix("10.77.0.1/24"),
		ListenPort: 51820,
		PrivateKey: strings.TrimSpace(os.Getenv("WG_PRIVATE_KEY")),
	}, peers)
	if err != nil {
		return err
	}

	clientsConf, err := provision.RenderClients(clients)
	if err != nil {
		return err
	}

	// Exactly one file, nothing else on stdout, so the caller can redirect it
	// straight into place. Counts go to stderr for the same reason.
	switch *print {
	case "wg":
		fmt.Fprintf(os.Stderr, "%d peers\n", len(peers))
		fmt.Print(wgConf)
		return nil
	case "clients":
		fmt.Fprintf(os.Stderr, "%d clients\n", len(clients))
		fmt.Print(clientsConf)
		return nil
	case "":
		// fall through to writing files
	default:
		return fmt.Errorf("-print takes wg or clients, not %q", *print)
	}

	if *dryRun {
		fmt.Printf("=== %s (%d peers) ===\n%s\n", *wgPath, len(peers), wgConf)
		fmt.Printf("=== %s (%d clients) ===\n%s\n", *clientsPath, len(clients), clientsConf)
		return nil
	}

	// 0600 for both. One holds the server's private key, the other holds every
	// router's shared secret.
	if err := writeFile(*wgPath, wgConf); err != nil {
		return err
	}
	if err := writeFile(*clientsPath, clientsConf); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "wrote %d peers and %d clients\n", len(peers), len(clients))

	// Recorded only once the files are actually on disk. A sync that printed or
	// dry-ran changed nothing, and a row saying otherwise would make the log
	// less trustworthy than no row.
	//
	// Counts, not contents. clients.conf is every router's RADIUS secret.
	entry := cliActor("sync").Entry(audit.ConfigSynced)
	entry.After = map[string]any{"peers": len(peers), "clients": len(clients)}
	if err := audit.Log(ctx, db, entry); err != nil {
		// Not fatal. The files are written and the tunnel is about to be
		// reloaded; refusing to continue now would leave the server half
		// updated to protect a log entry.
		fmt.Fprintf(os.Stderr, "warning: could not record this sync in the audit log: %v\n", err)
	}

	if !*reload {
		fmt.Fprintln(os.Stderr, "not reloaded; run again with -reload to apply")
		return nil
	}
	return reloadServices(*iface, *wgPath)
}

func cmdList(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	_ = fs.Parse(args)

	db, err := connect(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	const q = `
		SELECT r.id, r.name, r.nas_identifier, r.status,
		       COALESCE(host(p.allowed_ip), '-'),
		       (p.public_key IS NOT NULL)
		FROM routers r
		LEFT JOIN wg_peers p ON p.router_id = r.id
		WHERE r.status <> 'removed'
		ORDER BY p.allowed_ip NULLS LAST`

	rows, err := db.Query(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNAME\tNAS\tADDRESS\tSTATUS\tKEY")
	n := 0
	for rows.Next() {
		var id uuid.UUID
		var name, nas, status, addr string
		var hasKey bool
		if err := rows.Scan(&id, &name, &nas, &status, &addr, &hasKey); err != nil {
			return err
		}
		key := "waiting"
		if hasKey {
			key = "yes"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", id, name, nas, addr, status, key)
		n++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if n == 0 {
		fmt.Fprintln(os.Stderr, "no routers enrolled yet")
		return nil
	}
	return w.Flush()
}

// ─── Applying the change ─────────────────────────────────────────────────

func writeFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	// Written to a temporary file and renamed, so a crash halfway through
	// leaves the old config in place rather than half of the new one. A
	// truncated wg-netlink.conf is every router offline.
	tmp := path + ".new"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// reloadServices applies both files without dropping anything that works.
func reloadServices(iface, wgPath string) error {
	// syncconf, not `wg-quick down && up`. syncconf applies the difference:
	// peers that did not change keep their handshake, so enrolling one router
	// does not disconnect every other shop for a few seconds.
	//
	// `wg-quick strip` removes the wg-quick-only directives that `wg` itself
	// does not understand.
	stripped, err := exec.Command("wg-quick", "strip", wgPath).Output()
	if err != nil {
		return fmt.Errorf("wg-quick strip: %w", err)
	}

	sync := exec.Command("wg", "syncconf", iface, "/dev/stdin")
	sync.Stdin = strings.NewReader(string(stripped))
	if out, err := sync.CombinedOutput(); err != nil {
		return fmt.Errorf("wg syncconf: %w: %s", err, out)
	}
	fmt.Fprintln(os.Stderr, "tunnel updated without dropping existing peers")

	// FreeRADIUS has no reliable reload for clients.conf — HUP re-reads some
	// things and not the client list — so it is restarted. RADIUS is built for
	// this: a router whose request goes unanswered retries, which is the same
	// path as a lost packet.
	restart := exec.Command("docker", "compose",
		"-f", "/opt/netlink/docker-compose.yml", "restart", "freeradius")
	if out, err := restart.CombinedOutput(); err != nil {
		return fmt.Errorf("restart freeradius: %w: %s", err, out)
	}
	fmt.Fprintln(os.Stderr, "freeradius restarted")
	return nil
}

// splitList turns "a.example, b.example" into a slice, ignoring blanks so a
// trailing comma or an unset variable produces no empty host. BuildGarden drops
// empties too, but an empty host in a walled garden would be a rule matching
// everything or nothing depending on the router, and neither is worth finding
// out in a shop.
func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}
