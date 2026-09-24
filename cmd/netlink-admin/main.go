// netlink-admin does the two things nothing else can do yet.
//
//	netlink-admin package add   -name-en "1 GB" -name-ar "١ غيغا" \
//	                            -price 150000 -data-gb 1 -days 30
//	netlink-admin staff add     -phone +967771234567 -name "Mohammed" -password ...
//	netlink-admin package list
//
// Both exist because orders cannot be used without them. There is no package to
// sell until one is created, and no way to settle an order until a staff account
// exists — settle is staff-only, and it stands in for the payment provider that
// has not been chosen.
//
// This is not a permanent home for either. Packages belong in the operator
// dashboard and staff accounts in a proper admin flow. Until those exist, doing
// it here is better than doing it with hand-written SQL, which is how the old
// server ended up with four sources of truth that disagree.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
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
	fmt.Fprint(os.Stderr, `netlink-admin — the things nothing else can do yet

  package add   -name-en -name-ar -price [-data-gb] [-hours] -days
                [-up-mbps] [-down-mbps] [-region]
  package list
  staff add     -phone -name -password

Environment:
  DATABASE_URL  required

-data-gb and -hours may both be omitted, which means unlimited. Zero is not
the same as unlimited and the database refuses it.
`)
}

func connect(ctx context.Context) (*pgxpool.Pool, error) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return nil, errors.New("DATABASE_URL is not set")
	}
	return pgxpool.New(ctx, url)
}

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

	switch {
	case *nameAR == "":
		// Arabic is not optional. Most customers cannot read the English name,
		// and a package they cannot read is a package they will not buy.
		return errors.New("-name-ar is required")
	case *days <= 0:
		return errors.New("-days is required: a card must expire eventually")
	case *price < 0:
		return errors.New("-price cannot be negative")
	}

	name := map[string]string{"ar": *nameAR}
	if *nameEN != "" {
		name["en"] = *nameEN
	}
	nameJSON, err := json.Marshal(name)
	if err != nil {
		return err
	}

	// nil, not zero. The database refuses a limit of zero and nil means
	// unlimited — they are different answers and this is the one place the
	// difference is typed by a person.
	var dataBytes, timeSeconds *int64
	if *dataGB > 0 {
		v := int64(*dataGB * 1024 * 1024 * 1024)
		dataBytes = &v
	}
	if *hours > 0 {
		v := int64(*hours * 3600)
		timeSeconds = &v
	}

	var sessionSecs, idleSecs *int64
	if *sessionMin > 0 {
		v := *sessionMin * 60
		sessionSecs = &v
	}
	if *idleMin > 0 {
		v := *idleMin * 60
		idleSecs = &v
	}

	var regionVal *string
	if *region != "" {
		regionVal = region
	}

	db, err := connect(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	id := uuid.New()
	const q = `
		INSERT INTO packages
			(id, name, price_minor, currency, region,
			 data_limit_bytes, time_limit_seconds, validity_seconds,
			 upload_bps, download_bps,
			 session_timeout_seconds, idle_timeout_seconds, is_active)
		VALUES ($1, $2, $3, 'YER', $4, $5, $6, $7, $8, $9, $10, $11, true)`

	_, err = db.Exec(ctx, q, id, nameJSON, *price, regionVal,
		dataBytes, timeSeconds, *days*86400,
		int64(*upMbps*1_000_000), int64(*downMbps*1_000_000),
		sessionSecs, idleSecs)
	if err != nil {
		return fmt.Errorf("insert package: %w", err)
	}

	fmt.Println(id)
	fmt.Fprintf(os.Stderr, "%s — %d YER, %s, %d days\n",
		*nameAR, *price, describeLimit(dataBytes, timeSeconds), *days)
	return nil
}

func describeLimit(dataBytes, timeSeconds *int64) string {
	switch {
	case dataBytes == nil && timeSeconds == nil:
		return "unlimited"
	case dataBytes == nil:
		return fmt.Sprintf("%.0f hours, unlimited data", float64(*timeSeconds)/3600)
	case timeSeconds == nil:
		return fmt.Sprintf("%.2f GB", float64(*dataBytes)/(1024*1024*1024))
	default:
		return fmt.Sprintf("%.2f GB or %.0f hours",
			float64(*dataBytes)/(1024*1024*1024), float64(*timeSeconds)/3600)
	}
}

func listPackages(ctx context.Context, _ []string) error {
	db, err := connect(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	// COALESCE, because name is jsonb and nothing forces an "ar" key to be
	// there. `package add` requires one, but rows created by anything else may
	// not have it — the first run of this command hit exactly that and failed
	// with "cannot scan NULL into *string". A listing that crashes on data it
	// did not create is not a listing.
	const q = `
		SELECT id,
		       COALESCE(name->>'ar', name->>'en', '(unnamed)'),
		       price_minor, data_limit_bytes, time_limit_seconds,
		       validity_seconds, is_active
		FROM packages ORDER BY sort_order, price_minor`

	rows, err := db.Query(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNAME\tPRICE\tLIMIT\tDAYS\tON SALE")

	n := 0
	for rows.Next() {
		var id uuid.UUID
		var name string
		var price, validity int64
		var data, timeSecs *int64
		var active bool
		if err := rows.Scan(&id, &name, &price, &data, &timeSecs, &validity, &active); err != nil {
			return err
		}
		fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%d\t%v\n",
			id, name, price, describeLimit(data, timeSecs), validity/86400, active)
		n++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if n == 0 {
		fmt.Fprintln(os.Stderr, "no packages yet; nothing can be bought")
		return nil
	}
	return w.Flush()
}

func addStaff(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("staff add", flag.ExitOnError)
	phone := fs.String("phone", "", "E.164, e.g. +967771234567")
	name := fs.String("name", "", "full name")
	password := fs.String("password", "", "at least 8 characters")
	_ = fs.Parse(args)

	switch {
	case *phone == "":
		return errors.New("-phone is required")
	case !strings.HasPrefix(*phone, "+"):
		return errors.New("-phone must be E.164 and start with +")
	case *name == "":
		return errors.New("-name is required")
	case len(*password) < 8:
		return errors.New("-password must be at least 8 characters")
	}

	// The real hasher, Argon2id, at the same cost as a customer's. A staff
	// account with a weaker hash than a customer's would be the easiest way in.
	hash, err := auth.HashPassword(*password)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}

	db, err := connect(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	// phone_hash exactly as the registration path computes it: SHA-256 of the
	// E.164 number, unkeyed. internal/store/auth.go says why it is a plain hash
	// — "so a supplier can match their contacts without ever uploading an
	// address book".
	//
	// Computing it the same way matters. I first wrote the raw number here and
	// noted in a comment that the account would not be able to sign in, which
	// would have made this tool produce a staff user that cannot do the one
	// thing it exists for: settle is staff-only and needs a token.
	sum := sha256.Sum256([]byte(*phone))

	id := uuid.New()
	const q = `
		INSERT INTO users (id, phone_e164, phone_hash, full_name, role, status,
		                   password_hash, locale)
		VALUES ($1, $2, $3, $4, 'staff', 'active', $5, 'ar')`

	if _, err := db.Exec(ctx, q, id, *phone, sum[:], *name, hash); err != nil {
		return fmt.Errorf("insert staff user: %w", err)
	}

	fmt.Println(id)
	fmt.Fprintf(os.Stderr, "staff account for %s created\n", *phone)
	return nil
}
