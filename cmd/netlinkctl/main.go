// netlinkctl is how the team works with NetLink.
//
// It does the same things netlink-provision and netlink-admin do, and it does
// them over HTTPS with a token instead of over SSH with a database password. So
// it runs on a laptop, needs no server login, and every write it makes is
// recorded in audit_log against the person who made it.
//
//	netlinkctl login          -phone +967771234567 -password ...
//
//	netlinkctl operator add   -name "Al-Noor Internet" [-rate-minor-per-gb 15000]
//	netlinkctl operator list
//	netlinkctl operator set   -id <id> [-status active] [-name ...]
//	netlinkctl operator rate  -id <id> -minor-per-gb 15000 [-from 2026-10-01]
//	netlinkctl operator rates -id <id>
//
//	netlinkctl statement preview -operator <id> [-period 2026-09] [-lines]
//	netlinkctl statement issue   -operator <id> [-period 2026-09] [-note ...]
//	netlinkctl statement list    [-operator <id>]
//	netlinkctl statement show    -id <id>
//	netlinkctl statement status  -id <id> -status paid
//	netlinkctl statement claim   -id <id> -gb 1483.22 -amount-minor 22248300
//
//	netlinkctl site add       -operator <id> -name "Main branch" -city Sanaa
//	netlinkctl site list      [-operator <id>]
//
//	netlinkctl router add     -site <id> -name Counter -nas nl-sanaa-01 \
//	                          -version 7.14.2 [-board ...] [-hotspot-profile ...]
//	netlinkctl router confirm -id <id> -key <public key>
//	netlinkctl router golive  -id <id>
//	netlinkctl router list    [-operator <id>] [-site <id>] [-status live]
//	netlinkctl router show    -id <id>
//
//	netlinkctl package add    -name-ar "١ غيغا" [-name-en ...] -price 150000 \
//	                          -days 30 [-data-gb 1] [-hours 5] \
//	                          [-up-mbps 2] [-down-mbps 4] [-idle-minutes 30]
//	netlinkctl package list   [-all]
//	netlinkctl package retire -id <id>
//
//	netlinkctl staff add      -phone +967... -name "..." -password ... [-role admin]
//
//	netlinkctl audit tail     [-target <id>] [-action router.enrolled] [-limit 50]
//	netlinkctl audit verify
//
// ─── The two tools that stay on the server ───────────────────────────────
//
// netlink-provision sync still runs there, on a timer, because it writes
// /etc/wireguard/wg-netlink.conf and clients.conf and reloads two services —
// none of which an API process can or should be able to do. And netlink-admin
// creates the first admin login, because creating a login through the API needs
// a login. Everything else belongs here.
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"text/tabwriter"
	"time"

	// The only non-stdlib import in this file, and it is one constant.
	//
	// netlinkctl is otherwise deliberately stdlib-only, because it is
	// cross-compiled for five platforms and lands on laptops that have never
	// had Go. One shared definition of what a GB is beats keeping that
	// property: this file used to say 1024*1024*1024 while internal/billing
	// said 10^9, so a package was sold in GiB and invoiced in GB.
	"github.com/MohammedMogeab/NetlinkBackend/internal/billing"
)

// version is stamped in at build time:
//
//	go build -ldflags "-X main.version=v1.2.3" ./cmd/netlinkctl
//
// "dev" when somebody built it themselves, which is the honest answer. The
// installed builds all carry a real tag, and `netlinkctl -version` is the first
// thing to ask for when a report says "it did not work" — a year-old binary
// against a current API produces failures that look like server bugs.
var version = "dev"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	// Before the command dispatch, because these are not commands. Without this
	// `netlinkctl -version` is read as a noun with no verb and answers with the
	// help text, which is a confusing way to say "yes, that flag exists".
	switch os.Args[1] {
	case "-version", "--version", "version":
		fmt.Printf("netlinkctl %s %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
		return
	case "-h", "--help", "help":
		usage()
		return
	}

	// "login" is one word; everything else is a noun and a verb, so that the
	// command reads as the thing being done rather than as a flag combination.
	key := os.Args[1]
	args := os.Args[2:]
	if key != "login" {
		if len(os.Args) < 3 {
			usage()
			os.Exit(2)
		}
		key = os.Args[1] + " " + os.Args[2]
		args = os.Args[3:]
	}

	run, ok := commands()[key]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", key)
		usage()
		os.Exit(2)
	}

	if err := run(args); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// commands is every command there is.
//
// A function rather than a literal inside main so the test can walk it and
// insist that usage() mentions each one. A command that exists and is not
// printed anywhere is a command nobody finds.
func commands() map[string]func([]string) error {
	return map[string]func([]string) error{
		"login": cmdLogin,

		"operator add":   cmdOperatorAdd,
		"operator list":  cmdOperatorList,
		"operator set":   cmdOperatorSet,
		"operator rate":  cmdOperatorRate,
		"operator rates": cmdOperatorRates,

		"statement preview": cmdStatementPreview,
		"statement issue":   cmdStatementIssue,
		"statement list":    cmdStatementList,
		"statement show":    cmdStatementShow,
		"statement status":  cmdStatementStatus,
		"statement claim":   cmdStatementClaim,

		"site add":  cmdSiteAdd,
		"site list": cmdSiteList,

		"router add":     cmdRouterAdd,
		"router confirm": cmdRouterConfirm,
		"router golive":  cmdRouterGoLive,
		"router list":    cmdRouterList,
		"router show":    cmdRouterShow,

		"package add":    cmdPackageAdd,
		"package edit":   cmdPackageEdit,
		"package list":   cmdPackageList,
		"package retire": cmdPackageRetire,

		"staff add": cmdStaffAdd,

		"user role": cmdUserRole,

		"audit tail":   cmdAuditTail,
		"audit verify": cmdAuditVerify,
	}
}

const usageText = `netlinkctl — NetLink, from a laptop

  login          -phone -password

  operator add   -name [-rate-minor-per-gb] [-rate-from]
  operator list
  operator set   -id [-name] [-status]
  operator rate  -id -minor-per-gb [-from] [-note]
  operator rates -id

  statement preview -operator [-period] [-lines]
  statement issue   -operator [-period] [-note] [-reason]
  statement list    [-operator]
  statement show    -id
  statement status  -id -status issued|disputed|paid [-reason]
  statement claim   -id -gb -amount-minor [-note] [-reason]

  site add       -operator -name -city [-district]
  site list      [-operator]

  router add     -site -name -nas -version [-board] [-port] [-hotspot-profile]
  router confirm -id -key
  router golive  -id
  router list    [-operator] [-site] [-status]
  router show    -id

  package add    -name-ar -price -days [-name-en] [-data-gb] [-hours]
                 [-up-mbps] [-down-mbps] [-region]
                 [-session-minutes] [-idle-minutes]
  package edit   -id [-name-ar] [-name-en] [-days] [-data-gb] [-hours]
                 [-up-mbps] [-down-mbps] [-region]
                 [-session-minutes] [-idle-minutes]
                 [-unlimited-data] [-unlimited-time]
                 [-default-session] [-no-idle]
  package list   [-all]
  package retire -id

  staff add      -phone -name -password [-role staff|admin]

  user role      -id -role customer|supplier -reason

  audit tail     [-target] [-action] [-actor] [-limit]
  audit verify

  -version       which build this is

Environment:
  NETLINK_API    default https://api.netlinks.dev
  NETLINK_TOKEN  a token, instead of the one saved by login

Most commands take -reason "why", which is recorded with the action. In six
months "the operator asked for the router to be moved" is worth more than
knowing only that it was moved.

ADMIN-GUIDE.md has the same list with what each flag does and what it costs to
get wrong.
`

func usage() { fmt.Fprint(os.Stderr, usageText) }

// ─── Talking to the server ───────────────────────────────────────────────

func baseURL() string {
	if v := os.Getenv("NETLINK_API"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "https://api.netlinks.dev"
}

// tokenPath is where login saves the access token.
//
// 0600, in the user's home. Not an environment variable written into a shell
// profile: that ends up in shell history, in backups, and in screen shares.
func tokenPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".netlink", "token"), nil
}

func savedToken() (string, error) {
	if v := os.Getenv("NETLINK_TOKEN"); v != "" {
		return strings.TrimSpace(v), nil
	}

	path, err := tokenPath()
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", errors.New("not signed in. Run: netlinkctl login -phone ... -password ...")
		}
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

var client = &http.Client{Timeout: 30 * time.Second}

// apiError is what the server sends when it refuses.
type apiError struct {
	Err struct {
		Code      string            `json:"code"`
		Message   string            `json:"message"`
		Details   map[string]string `json:"details"`
		RequestID string            `json:"requestId"`
	} `json:"error"`
}

func (e apiError) Error() string {
	s := e.Err.Message
	if s == "" {
		s = e.Err.Code
	}
	for field, why := range e.Err.Details {
		s += fmt.Sprintf("\n  %s: %s", field, why)
	}
	// The request id, so a failure can be found in the server log without
	// guessing which of the day's requests it was.
	if e.Err.RequestID != "" {
		s += fmt.Sprintf("\n  (request %s)", e.Err.RequestID)
	}
	return s
}

// send makes one request and decodes the answer.
//
// reason goes in a header rather than the body, so it works on the routes that
// have no body. idempotencyKey is set for every write: these commands are run
// over Yemeni connections, and a retried enrolment must not mint a second set of
// secrets.
func send(method, path string, body any, into any, reason string) error {
	token, err := savedToken()
	if err != nil {
		return err
	}

	var buf io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		buf = bytes.NewReader(b)
	}

	req, err := http.NewRequest(method, baseURL()+path, buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if reason != "" {
		req.Header.Set("X-Reason", reason)
	}
	if method != http.MethodGet {
		req.Header.Set("Idempotency-Key", newKey())
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}

	if resp.StatusCode >= 400 {
		var e apiError
		if json.Unmarshal(raw, &e) == nil && (e.Err.Code != "" || e.Err.Message != "") {
			if resp.StatusCode == http.StatusUnauthorized {
				return fmt.Errorf("%w\n  Run: netlinkctl login", e)
			}
			return e
		}
		return fmt.Errorf("%s said %s: %s", baseURL(), resp.Status,
			strings.TrimSpace(string(raw)))
	}

	// A replayed answer is worth saying out loud: the caller asked twice and the
	// second one did nothing, which is the intended behaviour and looks like a
	// bug if it is silent.
	if resp.Header.Get("Idempotent-Replay") == "true" {
		fmt.Fprintln(os.Stderr, "(this request had already been done; replaying the first answer)")
	}

	if into == nil {
		return nil
	}
	return json.Unmarshal(raw, into)
}

// newKey is a fresh idempotency key per command run.
//
// Per run, not per retry: the point is that `send` retrying, or the operator
// pressing up-enter after a timeout, converges on one action. A key that changed
// on every attempt would guarantee nothing.
func newKey() string {
	var b [16]byte
	if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
		// Time is a poor key and better than none: it still collapses the
		// retry-within-a-second case that this exists for.
		return fmt.Sprintf("netlinkctl-%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("netlinkctl-%x", b)
}

// ─── login ───────────────────────────────────────────────────────────────

func cmdLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	phone := fs.String("phone", "", "E.164, e.g. +967771234567")
	password := fs.String("password", "", "your password")
	_ = fs.Parse(args)

	if *phone == "" || *password == "" {
		return errors.New("-phone and -password are required")
	}

	// audience console: this tool talks to /v1/admin/, the same routes as the
	// dashboard. Without it the server mints an app token — the safe default
	// for an unknown client — and every admin call afterwards answers 403.
	// See internal/auth/audience.go.
	body, err := json.Marshal(map[string]string{
		"phone": *phone, "password": *password,
		"audience": "console",
	})
	if err != nil {
		return err
	}

	resp, err := client.Post(baseURL()+"/v1/auth/login",
		"application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var e apiError
		if json.Unmarshal(raw, &e) == nil && e.Err.Code != "" {
			return e
		}
		return fmt.Errorf("login failed: %s", resp.Status)
	}

	var out struct {
		AccessToken string `json:"accessToken"`
		ChallengeID string `json:"challengeId"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return err
	}
	if out.AccessToken == "" {
		// The app's login can answer with a challenge instead of tokens. A staff
		// account should not, so say what happened rather than writing an empty
		// token file and failing confusingly on the next command.
		return fmt.Errorf("no token came back (challenge %q). "+
			"This account needs a one-time code, which netlinkctl does not handle",
			out.ChallengeID)
	}

	path, err := tokenPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(out.AccessToken), 0o600); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "signed in. Token saved in %s\n", path)
	return nil
}

// ─── Operators ───────────────────────────────────────────────────────────

type operator struct {
	ID        string `json:"id"`
	LegalName string `json:"legalName"`
	Status    string `json:"status"`

	// RateMinorPerGb is absent when no rate has been agreed, which is why it is
	// a pointer. Printing 0 there would read as "we pay nothing per GB" rather
	// than "nobody has set a price yet", and those need different actions.
	RateMinorPerGb *int64 `json:"rateMinorPerGb"`

	Sites   int `json:"sites"`
	Routers int `json:"routers"`
}

type rate struct {
	MinorPerGb    int64  `json:"minorPerGb"`
	Currency      string `json:"currency"`
	EffectiveFrom string `json:"effectiveFrom"`
	Note          string `json:"note"`
}

// money formats minor units as a decimal amount. 15000 becomes "150.00".
func money(minor int64) string {
	neg := minor < 0
	if neg {
		minor = -minor
	}
	s := fmt.Sprintf("%d.%02d", minor/100, minor%100)
	if neg {
		return "-" + s
	}
	return s
}

// rateOf prints a rate per GB, or says plainly that there is not one.
func rateOf(minorPerGb *int64) string {
	if minorPerGb == nil {
		return "no rate set"
	}
	return money(*minorPerGb) + "/GB"
}

func cmdOperatorAdd(args []string) error {
	fs := flag.NewFlagSet("operator add", flag.ExitOnError)
	name := fs.String("name", "", "legal name")
	rateFlag := fs.Int64("rate-minor-per-gb", 0,
		"what we pay per GB in minor units per 10^9 bytes; 15000 is 150.00 YER. "+
			"0 means no rate agreed yet")
	from := fs.String("rate-from", "", "date the rate applies from, YYYY-MM-DD in Asia/Aden; default today")
	reason := fs.String("reason", "", "why, recorded with the action")
	_ = fs.Parse(args)

	body := map[string]any{"legalName": *name}
	if *rateFlag > 0 {
		body["rateMinorPerGb"] = *rateFlag
	}
	if *from != "" {
		body["rateFrom"] = *from
	}

	var out operator
	if err := send(http.MethodPost, "/v1/admin/operators", body, &out, *reason); err != nil {
		return err
	}
	fmt.Println(out.ID)
	return nil
}

func cmdOperatorSet(args []string) error {
	fs := flag.NewFlagSet("operator set", flag.ExitOnError)
	id := fs.String("id", "", "operator id")
	name := fs.String("name", "", "new legal name")
	status := fs.String("status", "", "pending, active, suspended or ended")
	reason := fs.String("reason", "", "why, recorded with the action")
	_ = fs.Parse(args)

	if *id == "" {
		return errors.New("-id is required")
	}

	// Only what was actually given. Sending every field would overwrite the one
	// the caller did not mean to touch.
	body := map[string]any{}
	if *name != "" {
		body["legalName"] = *name
	}
	if *status != "" {
		body["status"] = *status
	}
	if len(body) == 0 {
		return errors.New(
			"nothing to change: give -name or -status. " +
				"The rate is not set here, because it applies from a date: " +
				"use `netlinkctl operator rate`")
	}

	var out operator
	if err := send(http.MethodPatch, "/v1/admin/operators/"+*id, body, &out, *reason); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "%s — %s, %s\n", out.LegalName, out.Status, rateOf(out.RateMinorPerGb))
	return nil
}

// cmdOperatorRate sets what we pay one operator per GB, from a date.
//
// A separate command from `operator set`, because a rate is not a field on an
// operator: it is a dated row, and the old ones stay so that a past invoice can
// still be explained.
func cmdOperatorRate(args []string) error {
	fs := flag.NewFlagSet("operator rate", flag.ExitOnError)
	id := fs.String("id", "", "operator id")
	perGB := fs.Int64("minor-per-gb", 0,
		"minor units per 10^9 bytes; 15000 is 150.00 YER per GB")
	from := fs.String("from", "", "date it applies from, YYYY-MM-DD in Asia/Aden; default today")
	note := fs.String("note", "", "free text kept with the rate")
	reason := fs.String("reason", "", "why, recorded with the action")
	_ = fs.Parse(args)

	if *id == "" {
		return errors.New("-id is required")
	}
	if *perGB <= 0 {
		return errors.New("-minor-per-gb is required and must be more than zero")
	}

	body := map[string]any{"minorPerGb": *perGB}
	if *from != "" {
		body["effectiveFrom"] = *from
	}
	if *note != "" {
		body["note"] = *note
	}

	var out rate
	if err := send(http.MethodPost, "/v1/admin/operators/"+*id+"/rates",
		body, &out, *reason); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "%s %s/GB from %s\n",
		out.Currency, money(out.MinorPerGb), out.EffectiveFrom)
	return nil
}

func cmdOperatorRates(args []string) error {
	fs := flag.NewFlagSet("operator rates", flag.ExitOnError)
	id := fs.String("id", "", "operator id")
	_ = fs.Parse(args)

	if *id == "" {
		return errors.New("-id is required")
	}

	var out struct{ Rates []rate }
	if err := send(http.MethodGet, "/v1/admin/operators/"+*id+"/rates",
		nil, &out, ""); err != nil {
		return err
	}
	if len(out.Rates) == 0 {
		fmt.Fprintln(os.Stderr, "no rate has been agreed for this operator, "+
			"so they cannot be invoiced yet")
		return nil
	}

	w := tab()
	fmt.Fprintln(w, "FROM\tPER GB\tNOTE")
	for _, rt := range out.Rates {
		fmt.Fprintf(w, "%s\t%s %s\t%s\n",
			rt.EffectiveFrom, rt.Currency, money(rt.MinorPerGb), rt.Note)
	}
	return w.Flush()
}

// ─── Statements — what we owe ────────────────────────────────────────────

type statement struct {
	ID                string `json:"id"`
	OperatorName      string `json:"operatorName"`
	Period            string `json:"period"`
	PeriodStart       string `json:"periodStart"`
	PeriodEnd         string `json:"periodEnd"`
	TotalBytes        int64  `json:"totalBytes"`
	AmountMinor       int64  `json:"amountMinor"`
	Currency          string `json:"currency"`
	UnattributedBytes int64  `json:"unattributedBytes"`
	Issued            bool   `json:"issued"`
	Status            string `json:"status"`

	// Absent until the operator has invoiced us. Pointers, because "no claim
	// yet" and "claims zero" need different answers from whoever reads it.
	ClaimedBytes       *int64   `json:"claimedBytes"`
	ClaimedAmountMinor *int64   `json:"claimedAmountMinor"`
	DriftBytes         *int64   `json:"driftBytes"`
	DriftPercent       *float64 `json:"driftPercent"`
	DriftAmountMinor   *int64   `json:"driftAmountMinor"`
	Lines              []struct {
		Day         string `json:"day"`
		RouterName  string `json:"routerName"`
		InBytes     int64  `json:"inBytes"`
		OutBytes    int64  `json:"outBytes"`
		MinorPerGb  int64  `json:"minorPerGb"`
		AmountMinor int64  `json:"amountMinor"`
	} `json:"lines"`
}

// gb formats bytes as GB of 10^9, which is the unit we actually bill in.
//
// Not 2^30. Printing one and billing the other is how somebody checks an invoice
// by hand, finds a 7% gap, and concludes the system is wrong.
func gb(bytes int64) string {
	return fmt.Sprintf("%.3f", float64(bytes)/1e9)
}

func printStatement(s statement) {
	what := "PREVIEW (not issued)"
	if s.Issued {
		what = "issued, " + s.Status
	}
	fmt.Fprintf(os.Stderr, "%s — %s  [%s]\n", s.OperatorName, s.Period, what)
	fmt.Fprintf(os.Stderr, "  covers      %s to %s (Aden)\n", s.PeriodStart, s.PeriodEnd)
	fmt.Fprintf(os.Stderr, "  billed      %s GB\n", gb(s.TotalBytes))
	fmt.Fprintf(os.Stderr, "  amount      %s %s\n", s.Currency, money(s.AmountMinor))
	if s.UnattributedBytes > 0 {
		// Said plainly, because it is money out with nothing coming in and this
		// is the one moment anybody looks.
		fmt.Fprintf(os.Stderr,
			"  WARNING     %s GB could not be charged to any card, and we pay for it anyway\n",
			gb(s.UnattributedBytes))
	}
	if s.ClaimedBytes != nil {
		fmt.Fprintf(os.Stderr, "  they claim  %s GB", gb(*s.ClaimedBytes))
		if s.ClaimedAmountMinor != nil {
			fmt.Fprintf(os.Stderr, ", %s %s", s.Currency, money(*s.ClaimedAmountMinor))
		}
		fmt.Fprintln(os.Stderr)

		// The sign carries the meaning: positive is the operator claiming more
		// than we recorded, which is the usual direction and not by itself wrong.
		if s.DriftBytes != nil && s.DriftPercent != nil {
			fmt.Fprintf(os.Stderr, "  difference  %+.2f%% (%s GB)\n",
				*s.DriftPercent, signedGB(*s.DriftBytes))
		}
		if s.DriftAmountMinor != nil && *s.DriftAmountMinor != 0 {
			fmt.Fprintf(os.Stderr, "  on amount   %s %s\n",
				s.Currency, money(*s.DriftAmountMinor))
		}
	} else if s.Issued {
		fmt.Fprintln(os.Stderr, "  they claim  nothing yet — no invoice recorded")
	}
	if s.ID != "" {
		fmt.Fprintf(os.Stderr, "  id          %s\n", s.ID)
	}
}

// signedGB keeps the sign visible on a difference, which is the whole point:
// "+12.4" and "-12.4" are opposite problems.
func signedGB(bytes int64) string {
	if bytes >= 0 {
		return "+" + gb(bytes)
	}
	return "-" + gb(-bytes)
}

// cmdStatementClaim records what the operator invoiced us for.
//
// Our number is not touched. Both are kept so the difference can be looked at
// every month rather than compared in a spreadsheet once — the month somebody
// is busy is the month it does not get done.
func cmdStatementClaim(args []string) error {
	fs := flag.NewFlagSet("statement claim", flag.ExitOnError)
	id := fs.String("id", "", "statement id")
	bytesGB := fs.Float64("gb", 0, "GB the operator says they served, of 10^9 bytes")
	amount := fs.Int64("amount-minor", 0, "what they are asking for, in minor units")
	note := fs.String("note", "", "their invoice number, or anything worth keeping")
	reason := fs.String("reason", "", "why, recorded with the action")
	_ = fs.Parse(args)

	if *id == "" {
		return errors.New("-id is required")
	}
	if *bytesGB <= 0 || *amount <= 0 {
		return errors.New("-gb and -amount-minor are both required")
	}

	var out statement
	if err := send(http.MethodPut, "/v1/admin/statements/"+*id+"/claim",
		map[string]any{
			"claimedBytes":       int64(*bytesGB * 1e9),
			"claimedAmountMinor": *amount,
			"note":               *note,
		}, &out, *reason); err != nil {
		return err
	}
	printStatement(out)
	return nil
}

func cmdStatementPreview(args []string) error {
	fs := flag.NewFlagSet("statement preview", flag.ExitOnError)
	id := fs.String("operator", "", "operator id")
	period := fs.String("period", "", "month as YYYY-MM; default the month just finished")
	lines := fs.Bool("lines", false, "print the per-day, per-router breakdown")
	_ = fs.Parse(args)

	if *id == "" {
		return errors.New("-operator is required")
	}

	path := "/v1/admin/operators/" + *id + "/statements/preview"
	if *period != "" {
		path += "?period=" + neturl.QueryEscape(*period)
	}

	var out statement
	if err := send(http.MethodGet, path, nil, &out, ""); err != nil {
		return err
	}
	printStatement(out)

	if *lines {
		w := tab()
		fmt.Fprintln(w, "DAY\tROUTER\tGB\tPER GB\tAMOUNT")
		for _, l := range out.Lines {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
				l.Day, l.RouterName, gb(l.InBytes+l.OutBytes),
				money(l.MinorPerGb), money(l.AmountMinor))
		}
		return w.Flush()
	}
	return nil
}

func cmdStatementIssue(args []string) error {
	fs := flag.NewFlagSet("statement issue", flag.ExitOnError)
	id := fs.String("operator", "", "operator id")
	period := fs.String("period", "", "month as YYYY-MM; default the month just finished")
	note := fs.String("note", "", "free text kept on the statement")
	reason := fs.String("reason", "", "why, recorded with the action")
	_ = fs.Parse(args)

	if *id == "" {
		return errors.New("-operator is required")
	}

	body := map[string]any{}
	if *period != "" {
		body["period"] = *period
	}
	if *note != "" {
		body["note"] = *note
	}

	var out statement
	if err := send(http.MethodPost, "/v1/admin/operators/"+*id+"/statements",
		body, &out, *reason); err != nil {
		return err
	}
	printStatement(out)
	fmt.Println(out.ID)
	return nil
}

func cmdStatementList(args []string) error {
	fs := flag.NewFlagSet("statement list", flag.ExitOnError)
	operator := fs.String("operator", "", "only this operator's statements")
	_ = fs.Parse(args)

	path := "/v1/admin/statements"
	if *operator != "" {
		path += "?operatorId=" + neturl.QueryEscape(*operator)
	}

	var out struct{ Statements []statement }
	if err := send(http.MethodGet, path, nil, &out, ""); err != nil {
		return err
	}
	if len(out.Statements) == 0 {
		fmt.Fprintln(os.Stderr, "no statements have been issued yet")
		return nil
	}

	w := tab()
	fmt.Fprintln(w, "PERIOD\tOPERATOR\tGB\tAMOUNT\tSTATUS\tID")
	for _, s := range out.Statements {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s %s\t%s\t%s\n",
			s.Period, s.OperatorName, gb(s.TotalBytes),
			s.Currency, money(s.AmountMinor), s.Status, s.ID)
	}
	return w.Flush()
}

func cmdStatementShow(args []string) error {
	fs := flag.NewFlagSet("statement show", flag.ExitOnError)
	id := fs.String("id", "", "statement id")
	_ = fs.Parse(args)

	if *id == "" {
		return errors.New("-id is required")
	}

	var out statement
	if err := send(http.MethodGet, "/v1/admin/statements/"+*id, nil, &out, ""); err != nil {
		return err
	}
	printStatement(out)

	w := tab()
	fmt.Fprintln(w, "DAY\tROUTER\tGB\tPER GB\tAMOUNT")
	for _, l := range out.Lines {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
			l.Day, l.RouterName, gb(l.InBytes+l.OutBytes),
			money(l.MinorPerGb), money(l.AmountMinor))
	}
	return w.Flush()
}

func cmdStatementStatus(args []string) error {
	fs := flag.NewFlagSet("statement status", flag.ExitOnError)
	id := fs.String("id", "", "statement id")
	status := fs.String("status", "", "issued, disputed or paid")
	reason := fs.String("reason", "", "why, recorded with the action")
	_ = fs.Parse(args)

	if *id == "" || *status == "" {
		return errors.New("-id and -status are required")
	}

	var out statement
	if err := send(http.MethodPatch, "/v1/admin/statements/"+*id,
		map[string]any{"status": *status}, &out, *reason); err != nil {
		return err
	}
	printStatement(out)
	return nil
}

func cmdOperatorList(args []string) error {
	fs := flag.NewFlagSet("operator list", flag.ExitOnError)
	_ = fs.Parse(args)

	var out struct{ Operators []operator }
	if err := send(http.MethodGet, "/v1/admin/operators", nil, &out, ""); err != nil {
		return err
	}
	if len(out.Operators) == 0 {
		fmt.Fprintln(os.Stderr, "no operators yet")
		return nil
	}

	w := tab()
	fmt.Fprintln(w, "ID\tNAME\tSTATUS\tPER GB\tSITES\tROUTERS")
	for _, o := range out.Operators {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%d\n",
			o.ID, o.LegalName, o.Status, rateOf(o.RateMinorPerGb), o.Sites, o.Routers)
	}
	return w.Flush()
}

// ─── Sites ───────────────────────────────────────────────────────────────

type site struct {
	ID           string `json:"id"`
	OperatorName string `json:"operatorName"`
	Name         string `json:"name"`
	City         string `json:"city"`
	Status       string `json:"status"`
	Routers      int    `json:"routers"`
}

func cmdSiteAdd(args []string) error {
	fs := flag.NewFlagSet("site add", flag.ExitOnError)
	operatorID := fs.String("operator", "", "operator id")
	name := fs.String("name", "", "site name")
	city := fs.String("city", "", "city")
	district := fs.String("district", "", "district, optional")
	reason := fs.String("reason", "", "why, recorded with the action")
	_ = fs.Parse(args)

	var out site
	if err := send(http.MethodPost, "/v1/admin/sites", map[string]any{
		"operatorId": *operatorID, "name": *name,
		"city": *city, "district": *district,
	}, &out, *reason); err != nil {
		return err
	}
	fmt.Println(out.ID)
	return nil
}

func cmdSiteList(args []string) error {
	fs := flag.NewFlagSet("site list", flag.ExitOnError)
	operatorID := fs.String("operator", "", "only this operator's sites")
	_ = fs.Parse(args)

	path := "/v1/admin/sites"
	if *operatorID != "" {
		path += "?operatorId=" + *operatorID
	}

	var out struct{ Sites []site }
	if err := send(http.MethodGet, path, nil, &out, ""); err != nil {
		return err
	}
	if len(out.Sites) == 0 {
		fmt.Fprintln(os.Stderr, "no sites yet")
		return nil
	}

	w := tab()
	fmt.Fprintln(w, "ID\tOPERATOR\tNAME\tCITY\tSTATUS\tROUTERS")
	for _, s := range out.Sites {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\n",
			s.ID, s.OperatorName, s.Name, s.City, s.Status, s.Routers)
	}
	return w.Flush()
}

// ─── Routers ─────────────────────────────────────────────────────────────

type router struct {
	ID           string `json:"id"`
	OperatorName string `json:"operatorName"`
	SiteName     string `json:"siteName"`
	Name         string `json:"name"`
	NASID        string `json:"nasIdentifier"`
	Status       string `json:"status"`
	Version      string `json:"routerosVersion"`
	Board        string `json:"boardModel"`
	TunnelIP     string `json:"tunnelIp"`
	HasPublicKey bool   `json:"hasPublicKey"`
	Revision     int    `json:"revision"`
	LastSeenAt   string `json:"lastSeenAt"`
}

func cmdRouterAdd(args []string) error {
	fs := flag.NewFlagSet("router add", flag.ExitOnError)
	siteID := fs.String("site", "", "site id")
	name := fs.String("name", "", "what to call this router")
	nas := fs.String("nas", "", "NAS-Identifier; decides which operator is paid")
	version := fs.String("version", "", "RouterOS version, e.g. 7.14.2")
	board := fs.String("board", "", "board model, e.g. hAP ac2")
	port := fs.Int("port", 0, "the router's WireGuard listen port; 0 for the default")
	hotspot := fs.String("hotspot-profile", "",
		"the router's existing hotspot profile; blank for hsprof1")
	out := fs.String("out", "", "write the config here instead of stdout")
	reason := fs.String("reason", "", "why, recorded with the action")
	_ = fs.Parse(args)

	var got struct {
		RouterID string `json:"routerId"`
		TunnelIP string `json:"tunnelIp"`
		Revision int    `json:"revision"`
		Config   string `json:"config"`
	}
	if err := send(http.MethodPost, "/v1/admin/routers", map[string]any{
		"siteId": *siteID, "name": *name, "nasIdentifier": *nas,
		"routerosVersion": *version, "boardModel": *board,
		"listenPort": *port, "hotspotProfile": *hotspot,
	}, &got, *reason); err != nil {
		return err
	}

	// Everything except the config goes to stderr, so `> router.rsc` gives a
	// file with only the script in it — and so the secrets in it are never mixed
	// into a log by accident.
	fmt.Fprintf(os.Stderr, "router   %s\naddress  %s\nrevision %d\n\n",
		got.RouterID, got.TunnelIP, got.Revision)
	fmt.Fprintf(os.Stderr,
		"Paste the script into the router, then read its public key with\n"+
			"  /interface/wireguard print\n"+
			"and run\n"+
			"  netlinkctl router confirm -id %s -key <public key>\n\n",
		got.RouterID)

	if *out != "" {
		// 0600: this file holds the RADIUS shared secret and the preshared key.
		if err := os.WriteFile(*out, []byte(got.Config), 0o600); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "config written to %s\n", *out)
		return nil
	}

	fmt.Print(got.Config)
	return nil
}

func cmdRouterConfirm(args []string) error {
	fs := flag.NewFlagSet("router confirm", flag.ExitOnError)
	id := fs.String("id", "", "router id")
	key := fs.String("key", "", "the public key the router generated")
	reason := fs.String("reason", "", "why, recorded with the action")
	_ = fs.Parse(args)

	var out struct {
		Status string `json:"status"`
		Next   string `json:"next"`
	}
	if err := send(http.MethodPost, "/v1/admin/routers/"+*id+"/confirm",
		map[string]string{"publicKey": strings.TrimSpace(*key)}, &out, *reason); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "%s — %s\n", out.Status, out.Next)
	return nil
}

func cmdRouterGoLive(args []string) error {
	fs := flag.NewFlagSet("router golive", flag.ExitOnError)
	id := fs.String("id", "", "router id")
	reason := fs.String("reason", "", "why, recorded with the action")
	_ = fs.Parse(args)

	if err := send(http.MethodPost, "/v1/admin/routers/"+*id+"/golive",
		map[string]any{}, nil, *reason); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "live.")
	return nil
}

func cmdRouterList(args []string) error {
	fs := flag.NewFlagSet("router list", flag.ExitOnError)
	operatorID := fs.String("operator", "", "only this operator's routers")
	siteID := fs.String("site", "", "only this site's routers")
	status := fs.String("status", "", "enrolling, live, suspended or offline")
	_ = fs.Parse(args)

	q := newQuery()
	q.add("operatorId", *operatorID)
	q.add("siteId", *siteID)
	q.add("status", *status)

	var out struct{ Routers []router }
	if err := send(http.MethodGet, "/v1/admin/routers"+q.String(), nil, &out, ""); err != nil {
		return err
	}
	if len(out.Routers) == 0 {
		fmt.Fprintln(os.Stderr, "no routers")
		return nil
	}

	w := tab()
	fmt.Fprintln(w, "ID\tOPERATOR\tSITE\tNAME\tNAS\tADDRESS\tSTATUS\tKEY\tREV")
	for _, r := range out.Routers {
		key := "waiting"
		if r.HasPublicKey {
			key = "yes"
		}
		addr := r.TunnelIP
		if addr == "" {
			addr = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\n",
			r.ID, r.OperatorName, r.SiteName, r.Name, r.NASID,
			addr, r.Status, key, r.Revision)
	}
	return w.Flush()
}

func cmdRouterShow(args []string) error {
	fs := flag.NewFlagSet("router show", flag.ExitOnError)
	id := fs.String("id", "", "router id")
	_ = fs.Parse(args)

	var r router
	if err := send(http.MethodGet, "/v1/admin/routers/"+*id, nil, &r, ""); err != nil {
		return err
	}

	w := tab()
	for _, line := range [][2]string{
		{"id", r.ID},
		{"name", r.Name},
		{"operator", r.OperatorName},
		{"site", r.SiteName},
		{"nas identifier", r.NASID},
		{"status", r.Status},
		{"tunnel address", or(r.TunnelIP, "not assigned")},
		{"public key", yesNo(r.HasPublicKey, "recorded", "waiting for the router")},
		{"routeros", or(r.Version, "unknown")},
		{"board", or(r.Board, "unknown")},
		{"config revision", fmt.Sprint(r.Revision)},
		{"last seen", or(r.LastSeenAt, "never")},
	} {
		fmt.Fprintf(w, "%s\t%s\n", line[0], line[1])
	}
	return w.Flush()
}

// ─── Packages ────────────────────────────────────────────────────────────

type pkg struct {
	ID           string `json:"id"`
	NameAR       string `json:"nameAr"`
	NameEN       string `json:"nameEn"`
	Price        int64  `json:"priceMinor"`
	Limit        string `json:"limit"`
	ValidityDays int64  `json:"validityDays"`
	Active       bool   `json:"isActive"`
}

// cmdPackageEdit corrects a package that already exists.
//
// Only the flags you pass are sent, so editing one thing cannot reset the
// others. The difference between "leave it alone" and "make it unlimited"
// is -unlimited-data and friends, because a flag with no value cannot say
// both and guessing is how a package quietly loses its limit.
//
// Price is not here on purpose: it is `package price`, which refuses a price
// at or below cost unless you acknowledge it.
func cmdPackageEdit(args []string) error {
	fs := flag.NewFlagSet("package edit", flag.ExitOnError)
	id := fs.String("id", "", "the package to change")
	nameAR := fs.String("name-ar", "", "Arabic name")
	nameEN := fs.String("name-en", "", "English name")
	days := fs.Int64("days", 0, "how long a card lives once first used")
	dataGB := fs.Float64("data-gb", 0, "data limit in GB")
	hours := fs.Float64("hours", 0, "time limit in hours")
	upMbps := fs.Float64("up-mbps", 0, "upload speed")
	downMbps := fs.Float64("down-mbps", 0, "download speed")
	region := fs.String("region", "", "sanaa or aden")
	sessionMin := fs.Int64("session-minutes", 0, "re-login interval")
	idleMin := fs.Int64("idle-minutes", 0, "close an idle session")

	noData := fs.Bool("unlimited-data", false, "remove the data limit")
	noTime := fs.Bool("unlimited-time", false, "remove the time limit")
	noSession := fs.Bool("default-session", false, "use the server default re-login interval")
	noIdle := fs.Bool("no-idle", false, "remove the idle timeout")

	reason := fs.String("reason", "", "why, recorded with the action")
	_ = fs.Parse(args)

	if *id == "" {
		return errors.New("which package? pass -id")
	}

	// Only what was typed. fs.Visit reports the flags that actually
	// appeared, which is the whole point: a package has eleven editable
	// fields and a PATCH that mentions one must not touch the other ten.
	body := map[string]any{}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	if set["name-ar"] {
		body["nameAr"] = *nameAR
	}
	if set["name-en"] {
		body["nameEn"] = *nameEN
	}
	if set["region"] {
		body["region"] = *region
	}
	if set["days"] {
		body["validityDays"] = *days
	}
	if set["up-mbps"] {
		body["uploadBps"] = int64(*upMbps * 1_000_000)
	}
	if set["down-mbps"] {
		body["downloadBps"] = int64(*downMbps * 1_000_000)
	}

	// A value and its removal are different flags, and asking for both is a
	// contradiction worth refusing rather than resolving.
	for _, p := range []struct {
		field, valueFlag, clearFlag string
		clear                       bool
		value                       any
	}{
		{"dataLimitBytes", "data-gb", "unlimited-data", *noData, int64(*dataGB * 1_000_000_000)},
		{"timeLimitSeconds", "hours", "unlimited-time", *noTime, int64(*hours * 3600)},
		{"sessionTimeoutSeconds", "session-minutes", "default-session", *noSession, *sessionMin * 60},
		{"idleTimeoutSeconds", "idle-minutes", "no-idle", *noIdle, *idleMin * 60},
	} {
		switch {
		case p.clear && set[p.valueFlag]:
			return fmt.Errorf("-%s and -%s contradict each other", p.valueFlag, p.clearFlag)
		case p.clear:
			body[p.field] = nil
		case set[p.valueFlag]:
			body[p.field] = p.value
		}
	}

	if len(body) == 0 {
		return errors.New("nothing to change: pass at least one field")
	}

	var out struct {
		NameAR       string `json:"nameAr"`
		Limit        string `json:"limit"`
		ValidityDays int64  `json:"validityDays"`
	}
	if err := send(http.MethodPatch, "/v1/admin/packages/"+*id, body, &out, *reason); err != nil {
		return err
	}
	fmt.Printf("%s — %s, %d days\n", out.NameAR, out.Limit, out.ValidityDays)
	fmt.Println("Cards already sold keep what they were sold.")
	return nil
}

func cmdPackageAdd(args []string) error {
	fs := flag.NewFlagSet("package add", flag.ExitOnError)
	nameAR := fs.String("name-ar", "", "Arabic name; most customers read this one")
	nameEN := fs.String("name-en", "", "English name")
	price := fs.Int64("price", 0, "price in minor units (rials, no decimals)")
	days := fs.Int64("days", 0, "how long the card lives once first used")
	dataGB := fs.Float64("data-gb", 0, "data limit in GB; omit for unlimited")
	hours := fs.Float64("hours", 0, "time limit in hours; omit for unlimited")
	upMbps := fs.Float64("up-mbps", 2, "upload speed")
	downMbps := fs.Float64("down-mbps", 4, "download speed")
	region := fs.String("region", "", "sanaa or aden; omit for everywhere")
	sessionMin := fs.Int64("session-minutes", 0, "re-login interval; omit for the server default")
	idleMin := fs.Int64("idle-minutes", 0, "close an idle session; omit for none")
	reason := fs.String("reason", "", "why, recorded with the action")
	_ = fs.Parse(args)

	body := map[string]any{
		"nameAr": *nameAR, "nameEn": *nameEN,
		"priceMinor": *price, "validityDays": *days, "region": *region,
		"uploadBps":   int64(*upMbps * 1_000_000),
		"downloadBps": int64(*downMbps * 1_000_000),
	}
	// Absent, not zero. Zero is a real limit the database refuses, and nil means
	// unlimited — they are different answers and this is where a person types
	// the difference.
	if *dataGB > 0 {
		body["dataLimitBytes"] = int64(*dataGB * billing.BytesPerGB)
	}
	if *hours > 0 {
		body["timeLimitSeconds"] = int64(*hours * 3600)
	}
	if *sessionMin > 0 {
		body["sessionTimeoutSeconds"] = *sessionMin * 60
	}
	// Worth setting on a time-based package. Without it a customer who connects
	// and walks out of the cafe leaves the session open, and the hours he paid
	// for keep draining while nothing is being downloaded.
	if *idleMin > 0 {
		body["idleTimeoutSeconds"] = *idleMin * 60
	}

	var out pkg
	if err := send(http.MethodPost, "/v1/admin/packages", body, &out, *reason); err != nil {
		return err
	}
	fmt.Println(out.ID)
	fmt.Fprintf(os.Stderr, "%s — %d, %s, %d days\n",
		out.NameAR, out.Price, out.Limit, out.ValidityDays)
	return nil
}

func cmdPackageList(args []string) error {
	fs := flag.NewFlagSet("package list", flag.ExitOnError)
	all := fs.Bool("all", false, "include packages that are no longer on sale")
	_ = fs.Parse(args)

	path := "/v1/admin/packages"
	if *all {
		path += "?all=true"
	}

	var out struct{ Packages []pkg }
	if err := send(http.MethodGet, path, nil, &out, ""); err != nil {
		return err
	}
	if len(out.Packages) == 0 {
		fmt.Fprintln(os.Stderr, "no packages yet; nothing can be bought")
		return nil
	}

	w := tab()
	fmt.Fprintln(w, "ID\tNAME\tPRICE\tLIMIT\tDAYS\tON SALE")
	for _, p := range out.Packages {
		name := or(p.NameAR, or(p.NameEN, "(unnamed)"))
		fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%d\t%v\n",
			p.ID, name, p.Price, p.Limit, p.ValidityDays, p.Active)
	}
	return w.Flush()
}

func cmdPackageRetire(args []string) error {
	fs := flag.NewFlagSet("package retire", flag.ExitOnError)
	id := fs.String("id", "", "package id")
	reason := fs.String("reason", "", "why, recorded with the action")
	_ = fs.Parse(args)

	if err := send(http.MethodPost, "/v1/admin/packages/"+*id+"/retire",
		map[string]any{}, nil, *reason); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "off sale. Cards already sold are unaffected.")
	return nil
}

// ─── Logins ──────────────────────────────────────────────────────────────

func cmdStaffAdd(args []string) error {
	fs := flag.NewFlagSet("staff add", flag.ExitOnError)
	phone := fs.String("phone", "", "E.164, e.g. +967771234567")
	name := fs.String("name", "", "full name")
	password := fs.String("password", "", "at least 8 characters")
	role := fs.String("role", "staff", "staff or admin")
	reason := fs.String("reason", "", "why, recorded with the action")
	_ = fs.Parse(args)

	var out struct {
		ID   string `json:"id"`
		Role string `json:"role"`
	}
	if err := send(http.MethodPost, "/v1/admin/staff", map[string]string{
		"phone": *phone, "fullName": *name,
		"password": *password, "role": *role,
	}, &out, *reason); err != nil {
		return err
	}

	fmt.Println(out.ID)
	// The password is not echoed. Tell the person directly; a password in a
	// terminal is a password in shell history and in whatever is recording the
	// screen.
	fmt.Fprintf(os.Stderr, "%s account created. Give them the password yourself.\n", out.Role)
	return nil
}

// ─── Accounts ────────────────────────────────────────────────────────────

// cmdUserRole promotes a customer to supplier, or takes it back.
//
// A supplier sees wholesale prices — our buy prices, and so our margin — on
// every package. This is the only way to grant that. Registration used to let
// the caller grant it to themselves, which is the bug this command replaces.
func cmdUserRole(args []string) error {
	fs := flag.NewFlagSet("user role", flag.ExitOnError)
	id := fs.String("id", "", "the account's id")
	role := fs.String("role", "", "customer or supplier")
	reason := fs.String("reason", "", "why — required for this one")
	_ = fs.Parse(args)

	// Checked here as well as on the server, so a typo costs no round trip and
	// the message names the flag rather than a JSON field.
	switch {
	case *id == "":
		return errors.New("-id is required: which account")
	case *role != "customer" && *role != "supplier":
		return fmt.Errorf("-role must be customer or supplier, not %q. "+
			"Staff and admin accounts are made with `staff add`", *role)
	case strings.TrimSpace(*reason) == "":
		// Required, unlike everywhere else. Here the reason IS the record:
		// "became a supplier" with no reason tells a reader nothing they could
		// not already see from the role.
		return errors.New(`-reason is required for a role change, ` +
			`e.g. -reason "signed the reseller agreement"`)
	}

	var out struct {
		UserID string `json:"userId"`
		Role   string `json:"role"`
	}
	if err := send(http.MethodPost, "/v1/admin/users/"+*id+"/role",
		map[string]string{"role": *role, "reason": *reason}, &out, *reason); err != nil {
		return err
	}

	fmt.Println(out.Role)
	fmt.Fprintf(os.Stderr, "%s is now a %s.\n", out.UserID, out.Role)
	if out.Role == "supplier" {
		fmt.Fprintln(os.Stderr,
			"They can now see wholesale prices on every package.")
	}
	return nil
}

// ─── The audit log ───────────────────────────────────────────────────────

func cmdAuditTail(args []string) error {
	fs := flag.NewFlagSet("audit tail", flag.ExitOnError)
	target := fs.String("target", "", "only actions on this id")
	actor := fs.String("actor", "", "only actions by this user id")
	action := fs.String("action", "", "e.g. router.enrolled")
	limit := fs.Int("limit", 30, "how many")
	_ = fs.Parse(args)

	q := newQuery()
	q.add("targetId", *target)
	q.add("actorId", *actor)
	q.add("action", *action)
	q.add("limit", fmt.Sprint(*limit))

	var out struct {
		Entries []struct {
			At         string          `json:"at"`
			ActorName  string          `json:"actorName"`
			ActorType  string          `json:"actorType"`
			Action     string          `json:"action"`
			TargetType string          `json:"targetType"`
			TargetID   string          `json:"targetId"`
			Reason     string          `json:"reason"`
			After      json.RawMessage `json:"after"`
		}
	}
	if err := send(http.MethodGet, "/v1/admin/audit"+q.String(), nil, &out, ""); err != nil {
		return err
	}
	if len(out.Entries) == 0 {
		fmt.Fprintln(os.Stderr, "nothing recorded matching that")
		return nil
	}

	w := tab()
	fmt.Fprintln(w, "WHEN\tWHO\tACTION\tTARGET\tWHY")
	for _, e := range out.Entries {
		who := e.ActorName
		if who == "" {
			// A system job has no name, and saying so is more useful than a
			// blank column: it means a timer or a command-line tool did it.
			who = e.ActorType
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s %s\t%s\n",
			short(e.At), who, e.Action, e.TargetType, shortID(e.TargetID), e.Reason)
	}
	return w.Flush()
}

func cmdAuditVerify(args []string) error {
	fs := flag.NewFlagSet("audit verify", flag.ExitOnError)
	_ = fs.Parse(args)

	var out struct {
		Intact   bool   `json:"intact"`
		ID       string `json:"id"`
		Action   string `json:"action"`
		Position int64  `json:"position"`
		Reason   string `json:"reason"`
	}
	if err := send(http.MethodGet, "/v1/admin/audit/verify", nil, &out, ""); err != nil {
		return err
	}

	if out.Intact {
		fmt.Println("the audit log is intact")
		return nil
	}

	// A non-zero exit, so this can be a check in a script rather than something
	// somebody has to read. A broken chain means a row was changed or removed
	// after it was written.
	fmt.Fprintf(os.Stderr,
		"THE AUDIT LOG HAS BEEN CHANGED\n\n"+
			"  row %s (%s), position %d\n  %s\n\n"+
			"Rows are hashed in a chain, so this means a row was edited, removed\n"+
			"or reordered after it was written. Everything from that position on\n"+
			"cannot be relied on.\n",
		out.ID, out.Action, out.Position, out.Reason)
	os.Exit(1)
	return nil
}

// ─── Small helpers ───────────────────────────────────────────────────────

func tab() *tabwriter.Writer {
	return tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
}

func or(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

func yesNo(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

// short trims an RFC3339 timestamp to the minute, which is all anybody reads in
// a list.
func short(ts string) string {
	if len(ts) >= 16 {
		return strings.Replace(ts[:16], "T", " ", 1)
	}
	return ts
}

func shortID(id string) string {
	if len(id) >= 8 {
		return id[:8]
	}
	return id
}

// query builds a query string, skipping empty values so a blank flag does not
// become a filter that matches nothing.
//
// Values are escaped. Most of these are uuids and would survive unescaped, but
// -action takes free text and an unescaped & in it would silently become a
// second filter.
type query struct{ parts []string }

func newQuery() *query { return &query{} }

func (q *query) add(name, value string) {
	if value != "" {
		q.parts = append(q.parts, name+"="+neturl.QueryEscape(value))
	}
}

func (q *query) String() string {
	if len(q.parts) == 0 {
		return ""
	}
	return "?" + strings.Join(q.parts, "&")
}
