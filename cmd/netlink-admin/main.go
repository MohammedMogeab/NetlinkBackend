// netlink-admin creates packages and the logins the team signs in with.
//
//	netlink-admin package add   -name-en "1 GB" -name-ar "١ غيغا" \
//	                            -price 150000 -data-gb 1 -days 30
//	netlink-admin package list
//	netlink-admin package retire -id <package id>
//	netlink-admin staff add     -phone +967771234567 -name "Mohammed" \
//	                            -password ... [-role admin]
//
// ─── What this is for now ────────────────────────────────────────────────
//
// It used to be the only way to do any of this. It is now the way to do the
// first of it: the API needs an admin login to authenticate against, and that
// login cannot be created through the API without an admin login. Something has
// to break that circle, and it is this.
//
// After the first admin exists, everything here can be done over HTTP with
// netlinkctl, by somebody with no server access at all. This stays as the
// break-glass path for the day the API will not start.
//
// Every command writes to audit_log, the same as the API does — through the same
// code, so the two cannot drift apart. Rows created here carry a system actor
// naming the shell user, because there is no token at a command line and
// inventing a user id would put a name on a row that may not have done it.
package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/billing"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

func main() {
	if len(os.Args) < 3 {
		usage()
		os.Exit(2)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	key := os.Args[1] + " " + os.Args[2]
	args := os.Args[3:]

	var err error
	switch key {
	case "package add":
		err = addPackage(ctx, args)
	case "package list":
		err = listPackages(ctx, args)
	case "package retire":
		err = retirePackage(ctx, args)
	case "staff add":
		err = addStaff(ctx, args)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", key)
		usage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `netlink-admin — packages, and the first login

  package add    -name-en -name-ar -price [-data-gb] [-hours] -days
                 [-up-mbps] [-down-mbps] [-region]
  package list   [-all]
  package retire -id
  staff add      -phone -name -password [-role staff|admin]

Environment:
  DATABASE_URL  required

-data-gb and -hours may both be omitted, which means unlimited. Zero is not
the same as unlimited and the database refuses it.

-role admin is needed for the first account: setting an operator's revenue
share and creating other logins both require it. Everything operational is
staff. Create one admin, then use netlinkctl over HTTP for the rest.
`)
}

func connect(ctx context.Context) (*pgxpool.Pool, error) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return nil, errors.New("DATABASE_URL is not set")
	}
	return pgxpool.New(ctx, url)
}

// cliActor records that this came from the command line, and who was at the
// shell. See the same function in netlink-provision for why it is a system
// actor rather than a staff one.
func cliActor(what string) audit.Actor {
	who := os.Getenv("SUDO_USER")
	if who == "" {
		who = os.Getenv("USER")
	}
	if who == "" {
		who = "an unidentified shell"
	}
	return audit.System(fmt.Sprintf(
		"netlink-admin %s, run on the server by %s", what, who))
}

func admin(ctx context.Context) (*store.Admin, func(), error) {
	db, err := connect(ctx)
	if err != nil {
		return nil, nil, err
	}
	return store.New(db).Admin(), db.Close, nil
}

// ─── Packages ────────────────────────────────────────────────────────────

func addPackage(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("package add", flag.ExitOnError)
	nameEN := fs.String("name-en", "", "English name, shown in the app")
	nameAR := fs.String("name-ar", "", "Arabic name; most customers read this one")
	price := fs.Int64("price", 0, "price in minor units (rials, no decimals)")
	dataGB := fs.Float64("data-gb", 0, "data limit in GB; omit for unlimited")
	hours := fs.Float64("hours", 0, "connected-time limit in hours; omit for unlimited")
	days := fs.Int64("days", 0, "how long the card lives once first used")
	upMbps := fs.Float64("up-mbps", 2, "upload speed")
	downMbps := fs.Float64("down-mbps", 4, "download speed")
	region := fs.String("region", "", "sanaa or aden; omit for everywhere")
	sessionMin := fs.Int64("session-minutes", 0, "re-login interval; omit for the server default")
	idleMin := fs.Int64("idle-minutes", 0, "close an idle session; omit for none")
	_ = fs.Parse(args)

	if *days <= 0 {
		return errors.New("-days is required: a card must expire eventually")
	}

	// nil, not zero. The database refuses a limit of zero and nil means
	// unlimited — they are different answers and this is the one place the
	// difference is typed by a person.
	in := store.NewPackage{
		NameAR:          *nameAR,
		NameEN:          *nameEN,
		Price:           *price,
		Region:          *region,
		ValiditySeconds: *days * 86400,
		UploadBPS:       int64(*upMbps * 1_000_000),
		DownloadBPS:     int64(*downMbps * 1_000_000),
		DataBytes:       optionalBytes(*dataGB),
		TimeSeconds:     optionalSeconds(*hours * 3600),
		SessionTimeoutSeconds: optionalSeconds(
			float64(*sessionMin) * 60),
		IdleTimeoutSeconds: optionalSeconds(float64(*idleMin) * 60),
	}

	a, closeDB, err := admin(ctx)
	if err != nil {
		return err
	}
	defer closeDB()

	p, err := a.CreatePackage(ctx, cliActor("package add"), in)
	if err != nil {
		return err
	}

	fmt.Println(p.ID)
	fmt.Fprintf(os.Stderr, "%s — %d YER, %s, %d days\n",
		p.NameAR, p.Price, describeLimit(p.DataBytes, p.TimeSeconds),
		p.ValiditySeconds/86400)
	return nil
}

func optionalBytes(gb float64) *int64 {
	if gb <= 0 {
		return nil
	}
	v := int64(gb * billing.BytesPerGB)
	return &v
}

func optionalSeconds(secs float64) *int64 {
	if secs <= 0 {
		return nil
	}
	v := int64(secs)
	return &v
}

func retirePackage(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("package retire", flag.ExitOnError)
	id := fs.String("id", "", "package id")
	_ = fs.Parse(args)

	pkgID, err := uuid.Parse(*id)
	if err != nil {
		return fmt.Errorf("-id must be a uuid: %w", err)
	}

	a, closeDB, err := admin(ctx)
	if err != nil {
		return err
	}
	defer closeDB()

	if err := a.RetirePackage(ctx, cliActor("package retire"), pkgID); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "off sale. Cards already sold are unaffected.")
	return nil
}

func listPackages(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("package list", flag.ExitOnError)
	all := fs.Bool("all", false, "include packages that are no longer on sale")
	_ = fs.Parse(args)

	a, closeDB, err := admin(ctx)
	if err != nil {
		return err
	}
	defer closeDB()

	list, err := a.ListPackages(ctx, *all)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(os.Stderr, "no packages yet; nothing can be bought")
		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNAME\tPRICE\tLIMIT\tDAYS\tON SALE")
	for _, p := range list {
		name := p.NameAR
		if name == "" {
			name = p.NameEN
		}
		if name == "" {
			name = "(unnamed)"
		}
		fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%d\t%v\n",
			p.ID, name, p.Price, describeLimit(p.DataBytes, p.TimeSeconds),
			p.ValiditySeconds/86400, p.Active)
	}
	return w.Flush()
}

func describeLimit(dataBytes, timeSeconds *int64) string {
	const gb = billing.BytesPerGB
	switch {
	case dataBytes == nil && timeSeconds == nil:
		return "unlimited"
	case dataBytes == nil:
		return fmt.Sprintf("%.0f hours, unlimited data", float64(*timeSeconds)/3600)
	case timeSeconds == nil:
		return fmt.Sprintf("%.2f GB", float64(*dataBytes)/gb)
	default:
		return fmt.Sprintf("%.2f GB or %.0f hours",
			float64(*dataBytes)/gb, float64(*timeSeconds)/3600)
	}
}

// ─── The first login ─────────────────────────────────────────────────────

func addStaff(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("staff add", flag.ExitOnError)
	phone := fs.String("phone", "", "E.164, e.g. +967771234567")
	name := fs.String("name", "", "full name")
	password := fs.String("password", "", "at least 8 characters")
	role := fs.String("role", "staff", "staff or admin")
	_ = fs.Parse(args)

	switch {
	case *phone == "":
		return errors.New("-phone is required")
	case !strings.HasPrefix(*phone, "+"):
		return errors.New("-phone must be E.164 and start with +")
	case len(*password) < 8:
		return errors.New("-password must be at least 8 characters")
	}

	// The real hasher, Argon2id, at the same cost as a customer's. A staff
	// account with a weaker hash than a customer's would be the easiest way in.
	hash, err := auth.HashPassword(*password)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}

	// phone_hash exactly as the registration path computes it: SHA-256 of the
	// E.164 number, unkeyed. internal/store/auth.go says why it is a plain hash
	// — "so a supplier can match their contacts without ever uploading an
	// address book".
	//
	// Computing it the same way matters. Written as the raw number here, the
	// account would be created and then be unable to sign in, which is the one
	// thing it exists to do.
	sum := sha256.Sum256([]byte(*phone))

	a, closeDB, err := admin(ctx)
	if err != nil {
		return err
	}
	defer closeDB()

	id, err := a.CreateStaff(ctx, cliActor("staff add"), store.NewStaff{
		Phone:        *phone,
		FullName:     *name,
		PasswordHash: hash,
		Role:         *role,
	}, sum[:])
	if err != nil {
		return err
	}

	fmt.Println(id)
	fmt.Fprintf(os.Stderr, "%s account for %s created\n", *role, *phone)
	return nil
}
