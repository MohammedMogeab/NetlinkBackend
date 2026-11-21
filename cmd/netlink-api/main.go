// Command netlink-api is the HTTP server the mobile app talks to.
//
// API.md is the contract and the app is already built against it. This
// implements it; it does not change it.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/api"
	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/cards"
	"github.com/MohammedMogeab/NetlinkBackend/internal/catalog"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
	"github.com/MohammedMogeab/NetlinkBackend/internal/provision"
	"github.com/MohammedMogeab/NetlinkBackend/internal/sms"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

func main() {
	// The container healthcheck runs this binary with -health rather than
	// depending on curl being in the image. The image is distroless: it has
	// no shell and no curl, which is the point — there is nothing for an
	// attacker to use if they get inside.
	if len(os.Args) > 1 && os.Args[1] == "-health" {
		if err := checkHealth(); err != nil {
			fmt.Fprintln(os.Stderr, "unhealthy:", err)
			os.Exit(1)
		}
		return
	}

	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "netlink-api:", err)
		os.Exit(1)
	}
}

func run() error {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: logLevel(),
	}))
	slog.SetDefault(log)

	// Every address and key comes from the environment, never from the
	// code. Moving the database to its own server later is one line here
	// rather than a change to anything that has to be reviewed.
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is not set")
	}

	tokenKey, err := keyFromEnv("TOKEN_KEY")
	if err != nil {
		return err
	}
	otpKey, err := keyFromEnv("OTP_KEY")
	if err != nil {
		return err
	}

	// A third key, separate from the other two on purpose. One key that
	// both finds a card and decrypts it means anything able to look a card
	// up can also read every code — and the AAA service needs the first
	// without the second.
	codeKey, err := keyFromEnv("CODE_VAULT_KEY")
	if err != nil {
		return err
	}

	// And the fourth: the HMAC key, which finds a card and verifies what was
	// typed. Issuing a card needs it because code_lookup and code_mac have to
	// be written at the same moment the code is generated. The AAA service uses
	// this one without CODE_VAULT_KEY; this service needs both.
	codeHMACKey, err := keyFromEnv("CODE_KEY")
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(),
		os.Interrupt, syscall.SIGTERM)
	defer stop()

	// ─── Database ────────────────────────────────────────────────────────

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("bad DATABASE_URL: %w", err)
	}
	cfg.MaxConns = int32(envInt("DB_MAX_CONNS", 20))
	cfg.MinConns = int32(envInt("DB_MIN_CONNS", 4))
	cfg.MaxConnLifetime = time.Hour
	cfg.MaxConnIdleTime = 15 * time.Minute

	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer db.Close()

	if err := db.Ping(ctx); err != nil {
		return fmt.Errorf("database unreachable: %w", err)
	}
	log.Info("database connected", "max_conns", cfg.MaxConns)

	// ─── Services ────────────────────────────────────────────────────────

	issuer, err := auth.NewIssuer(tokenKey)
	if err != nil {
		return err
	}

	// Built here rather than inline below, because newSender needs it: the SMS
	// client counts its own sends and failures, and a gateway that starts
	// refusing everything should show up as a number, not only as log lines
	// nobody is reading at the time.
	reg := metrics.NewRegistry()

	sender, gateway, err := newSender(log, reg)
	if err != nil {
		return err
	}

	authSvc, err := auth.NewService(store.New(db).Auth(), issuer, sender,
		otpKey, auth.DefaultConfig(), log)
	if err != nil {
		return err
	}

	// ─── Routes ──────────────────────────────────────────────────────────

	pg := store.New(db)

	// pg is the health probe. /v1/meta/health used to answer a hardcoded "ok",
	// so both deploy paths — Ansible and the workflow's rollback — were gated
	// on a check that passed with the database unreachable.
	srv := api.NewServer(log, metaConfig(), reg, pg)

	api.NewAuthHandler(authSvc, log).Register(srv.Mux())

	// Everything under /v1/me: the account, its devices, its history, its
	// bell, and changing a password while signed in.
	//
	// Registered early because one of these is not a feature but the session
	// itself — the app restores a sign-in by calling GET /me, and while that
	// answered 404 the app signed the customer out on every launch.
	api.NewMeHandler(pg.Me(), authSvc, log).Register(srv.Mux(), issuer)

	// The Connect tab, the order list and the support screens. The realm is
	// the same one /v1/meta/config advertises, so the walled-garden probe and
	// the config the app bootstraps from cannot disagree about which network
	// the phone is sitting on.
	api.NewCustomerHandler(pg.Me(), metaConfig().DefaultRealm, log).
		Register(srv.Mux(), issuer)

	// The catalogue is readable without a token, but a supplier's token is
	// still read when present, so they see wholesale prices.
	api.NewCatalogHandler(catalog.NewService(pg.Catalog()), log).
		Register(srv.Mux(), issuer)

	// A package the customer builds himself. Registered after the catalogue
	// so the literal /v1/packages/quote sits beside the /v1/packages/{id}
	// wildcard; Go's ServeMux prefers the literal, and these differ in method
	// in any case.
	api.NewQuoteHandler(pg, log).Register(srv.Mux(), issuer)

	vault, err := code.NewVault(codeKey)
	if err != nil {
		return err
	}

	// The hasher is moved up from the orders block below, because the cards
	// store needs it too now: claiming a voucher verifies a typed code against
	// code_mac, and rotating one generates and seals a new code.
	hasher, err := code.NewHasher(codeHMACKey)
	if err != nil {
		return err
	}

	api.NewCardHandler(
		cards.NewService(store.NewCardsStore(pg, hasher, vault), vault), log).
		Register(srv.Mux(), issuer)

	// How to pay. No provider is integrated, so every real wallet comes back
	// disabled with a reason; the staff-settled "manual" method is the only
	// enabled one, and it appears off production only.
	//
	// Note the default differs from newSender below, which reads
	// env("ENV", "development"). There it is the safe way round: an unset ENV
	// means "not production", so the OTP guard does not fire and a developer
	// can run without an SMS provider. Here the same default would publish a
	// payment method that takes an order nothing can fulfil, so an unset ENV
	// has to mean production and hide it.
	api.NewPaymentHandler(env("ENV", "production") == "production", log).
		Register(srv.Mux(), issuer)

	// Buying. The hasher built above is the same one: issuing a card means
	// generating a code, and a code is hashed twice for the login path and
	// encrypted once so the customer can read it back. Three columns, three
	// jobs, two keys — see internal/code.
	ordersStore := store.NewOrdersStore(pg, hasher, vault)
	// Same production flag as the payment handler, and for the same reason:
	// off production an order paid with the "manual" test method settles
	// itself, so the app can be exercised end to end without a staff member
	// completing every purchase by hand.
	api.NewOrderHandler(
		orders.NewService(ordersStore, catalog.NewService(pg.Catalog())),
		env("ENV", "production") == "production", log).
		Register(srv.Mux(), issuer)

	// ─── The reseller's routes ───────────────────────────────────────────
	//
	// /v1/supplier/*: the wallet, the stock, the sending and the books. The app
	// has had ten screens calling these for a long time and the server has
	// never answered any of them — and because every one of those screens reads
	// `query.data ?? []`, the whole feature rendered as an empty shop instead
	// of as an error, which is why nobody reported it.
	//
	// The same hasher and vault as ordersStore, deliberately. A supplier buying
	// stock issues real cards, and a code has to be derived exactly the way the
	// login path expects to find it; two key sources would mean stock that
	// cannot authenticate.
	//
	// This is also the revenue path. PRD §5: NetLink is paid when a reseller
	// tops up their wallet, not once per walk-in customer.
	api.NewSupplierHandler(store.NewSupplierStore(pg, hasher, vault), log).
		Register(srv.Mux(), issuer)

	// ─── The team's routes ───────────────────────────────────────────────
	//
	// So that adding an operator or enrolling a router no longer needs an SSH
	// login on the machine that holds every RADIUS secret and every code key in
	// the country. Every write here is recorded in audit_log.
	enroller, err := newEnroller(db, log)
	if err != nil {
		return err
	}
	api.NewAdminHandler(pg.Admin(), enroller, log).
		Register(srv.Mux(), issuer, pg.Idempotency(), srv.Metrics())

	// ─── The operator's own routes ───────────────────────────────────────
	//
	// /v1/operator/* and the public application form. Registered separately
	// from the team's routes and not sharing a role with them, because
	// POST /v1/admin/routers answers with the generated .rsc — RADIUS secret
	// and tunnel key in the clear — and no scheme where an operator holds a
	// weaker staff token keeps that safe.
	//
	// Every query under the prefix is filtered by store.Scope, which can only
	// be built from the signed-in user. The public vhost proxies these paths
	// and 404s the rest of /v1.
	api.NewOperatorHandler(pg.Portal(), pg.Admin(), log).
		Register(srv.Mux(), issuer, pg.Idempotency(), srv.Metrics())

	// Idempotency keys are kept for a week and then removed. Purge has existed
	// since the table did and was called by nothing, so the rows would have
	// accumulated for ever.
	go purgeIdempotencyKeys(ctx, pg, log)

	// Only when there is a real gateway. With SMS_PROVIDER=log there is no phone
	// to watch, and a check that always failed would fill a development log with
	// an error about something nobody configured on purpose.
	if gateway != nil {
		go watchSMSGateway(ctx, gateway, reg, log)
	}

	return srv.Listen(ctx, env("LISTEN", ":4000"))
}

// ─── Enrolment over HTTP ─────────────────────────────────────────────────

// newEnroller builds the Enroller the admin routes use, or nil if this server
// was not given the provisioning configuration.
//
// nil rather than an error: a deployment that has not been given these values
// has not asked for enrolment over HTTP, and refusing to start would take the
// customer-facing API down over a feature only the team uses. The handler does
// not register those routes, and says so in the log — an absent route is easier
// to diagnose than one that exists and always fails.
//
// ─── What this gives the API process access to ────────────────────────────
//
// PROVISION_VAULT_KEY opens every router's RADIUS secret and preshared key.
//
// It does not widen what a compromise of this process reaches: every service on
// the server shares one env_file, so this key was already in the API container's
// environment — it was simply unused. What changes is that the code now reads
// it.
//
// The shared env file is the thing actually worth fixing, and it is not fixed
// here: one file per service, each holding only the keys that service needs,
// would mean the AAA service could not read a card's code and the API could not
// read a router's secret. That is a deployment change, and doing it in the same
// commit as this would make both harder to review.
//
// Until then this process holds CODE_VAULT_KEY, TOKEN_KEY and now uses
// PROVISION_VAULT_KEY, which makes it the highest-value process we run.
func newEnroller(db *pgxpool.Pool, log *slog.Logger) (api.AdminEnroller, error) {
	raw := os.Getenv("PROVISION_VAULT_KEY")
	if raw == "" {
		log.Warn("PROVISION_VAULT_KEY is not set; router enrolment over HTTP is off")
		return nil, nil
	}

	key, err := hex.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("PROVISION_VAULT_KEY is not hex: %w", err)
	}
	provisionVault, err := code.NewVault(key)
	if err != nil {
		return nil, fmt.Errorf("PROVISION_VAULT_KEY: %w", err)
	}

	// The same pool and the same self address as netlink-provision. Two tools
	// handing out addresses from different pools would eventually give two
	// routers the same one, and the second would simply never connect.
	ipam, err := provision.NewIPAM(db,
		netip.MustParsePrefix("10.77.0.0/24"),
		netip.MustParseAddr("10.77.0.1"))
	if err != nil {
		return nil, err
	}

	e := provision.NewEnroller(db, ipam, provisionVault)
	e.ServerPublicKey = os.Getenv("WG_SERVER_PUBLIC_KEY")
	e.ServerEndpoint = os.Getenv("WG_SERVER_ENDPOINT")
	e.ServerTunnelIP = netip.MustParseAddr("10.77.0.1")

	// The walled garden: what a customer may reach before he has paid. Enrol
	// refuses without one, because a customer with no data would open the app,
	// reach nothing, see no error, and the site would look like a bad location
	// rather than a broken router.
	e.Garden = provision.BuildGarden(
		os.Getenv("API_DOMAIN"),
		os.Getenv("CDN_DOMAIN"),
		os.Getenv("SITE_DOMAIN"),
		splitList(os.Getenv("PAYMENT_HOSTS")),
		nil,
	)

	// Checked here, at startup, rather than on the first enrolment. A missing
	// endpoint would otherwise surface as a failed enrolment in a shop, with
	// somebody standing next to a router waiting.
	switch {
	case e.ServerPublicKey == "":
		return nil, errors.New("WG_SERVER_PUBLIC_KEY is not set, but PROVISION_VAULT_KEY is")
	case e.ServerEndpoint == "":
		return nil, errors.New("WG_SERVER_ENDPOINT is not set, but PROVISION_VAULT_KEY is")
	case e.Garden.Empty():
		return nil, errors.New("API_DOMAIN is not set, so every enrolled router " +
			"would have an empty walled garden")
	}

	log.Info("router enrolment over HTTP is on",
		slog.String("endpoint", e.ServerEndpoint))
	return e, nil
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// purgeIdempotencyKeys removes keys past their retention, once a day.
//
// A week is kept: a customer whose phone was off for a day should still not be
// charged twice when it comes back and retries. Nothing called this before, so
// the table only ever grew.
func purgeIdempotencyKeys(ctx context.Context, pg *store.Postgres, log *slog.Logger) {
	// Not immediately on boot. A deployment that restarts the process repeatedly
	// would otherwise run this on every start, and a DELETE over a large table is
	// not what a struggling server needs more of.
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n, err := pg.Idempotency().Purge(ctx, time.Now())
			if err != nil {
				log.Error("could not purge idempotency keys", slog.Any("err", err))
				continue
			}
			if n > 0 {
				log.Info("purged idempotency keys", slog.Int64("rows", n))
			}
		}
	}
}

// ─── OTP delivery ────────────────────────────────────────────────────────

// logSender writes the code to the log instead of sending an SMS.
//
// For development only, and it refuses to start in production. A code in a
// log line is a code anyone with log access can use, and log access is far
// broader than SMS access.
type logSender struct{ log *slog.Logger }

func (s *logSender) SendOTP(_ context.Context, phone, code string,
	challengeID uuid.UUID) error {

	s.log.Warn("OTP not sent; printed instead. Development only.",
		slog.String("phone", auth.MaskPhone(phone)),
		slog.String("challengeId", challengeID.String()),
		slog.String("code", code))
	return nil
}

// newSender builds OTP delivery, and returns the httpSMS client separately when
// that is what was configured.
//
// The second return value is nil for any other provider. It exists because the
// gateway needs watching as well as calling — see watchSMSGateway — and only the
// concrete type can answer "is the phone still there?". Returning it here rather
// than type-asserting later keeps that knowledge in one place.
func newSender(log *slog.Logger, m *metrics.Registry) (auth.Sender, *sms.HTTPSMS, error) {
	switch p := os.Getenv("SMS_PROVIDER"); p {
	case "", "log":
		if env("ENV", "development") == "production" {
			return nil, nil, errors.New(
				"SMS_PROVIDER is not set. Refusing to start in production " +
					"with OTP codes going to the log.")
		}
		log.Warn("OTP codes will be printed to the log, not sent by SMS")
		return &logSender{log: log}, nil, nil

	case "httpsms":
		// Our own gateway: a server plus an Android phone holding the SIM.
		// internal/sms documents what that changes.
		c, err := sms.NewHTTPSMS(sms.Config{
			BaseURL: os.Getenv("SMS_HTTPSMS_BASE_URL"),
			APIKey:  os.Getenv("SMS_HTTPSMS_API_KEY"),
			From:    os.Getenv("SMS_HTTPSMS_FROM"),
			Log:     log,
			Metrics: m,
		})
		if err != nil {
			return nil, nil, err
		}
		log.Info("OTP codes will be sent by SMS",
			slog.String("provider", "httpsms"),
			slog.String("from", c.From()))
		return c, c, nil

	default:
		return nil, nil, fmt.Errorf("unknown SMS_PROVIDER %q", p)
	}
}

// watchSMSGateway keeps the gateway phone's liveness on a metric.
//
// Without this, the worst failure this system has is invisible. The phone runs
// out of battery or loses data, every OTP queues for ever, the API answers 200
// to every registration, and nobody can sign up. Nothing in the request path can
// tell: sending SUCCEEDS, because succeeding only means the gateway took it.
//
// So the question is asked from outside the request path, and the answer becomes
// a number Prometheus can alert on.
func watchSMSGateway(ctx context.Context, c *sms.HTTPSMS, m *metrics.Registry,
	log *slog.Logger) {

	check := func() {
		// Its own deadline. A gateway that accepts a connection and never
		// answers must not wedge this loop for ever.
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()

		hb, err := c.LastSeen(cctx)
		if err != nil {
			// The gauge is deliberately left alone. Overwriting it with zero
			// would make "we could not ask" indistinguishable from "the phone
			// died in 1970", and the staleness alert ignores zero so that an
			// unconfigured server is not permanently alarming.
			m.Inc("netlink_sms_gateway_check_errors_total")
			log.Error("could not check the SMS gateway phone",
				slog.String("from", c.From()), slog.Any("err", err))
			return
		}

		m.SetTime("netlink_sms_gateway_last_seen_timestamp", hb.At)

		// Not an error — a phone off charge works right up until it does not.
		// Said once per check at warn level so it is noticed before that.
		if !hb.Charging {
			log.Warn("the SMS gateway phone is not charging",
				slog.String("from", c.From()),
				slog.Time("lastSeen", hb.At))
		}
	}

	// Immediately, unlike purgeIdempotencyKeys. This is one cheap read, and a
	// phone that is already dead at boot is exactly what we want to know first
	// — waiting five minutes to find out serves nobody.
	check()

	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			check()
		}
	}
}

// ─── Configuration ───────────────────────────────────────────────────────

func metaConfig() api.MetaConfig {
	c := api.DefaultMetaConfig()

	if v := os.Getenv("MIN_APP_VERSION"); v != "" {
		c.MinSupportedAppVersion = v
	}
	if v := os.Getenv("REGION"); v != "" {
		c.Region = v
	}
	if v := os.Getenv("DEFAULT_REALM"); v != "" {
		c.DefaultRealm = v
	}
	return c
}

// keyFromEnv reads a hex key and checks it is long enough.
//
// Refusing to start is deliberate. A server that quietly invents a key
// would sign tokens nobody else can verify, and every customer would be
// signed out the next time it restarted.
func keyFromEnv(name string) ([]byte, error) {
	v := os.Getenv(name)
	if v == "" {
		return nil, fmt.Errorf("%s is not set (64 hex characters)", name)
	}

	key, err := hex.DecodeString(v)
	if err != nil {
		return nil, fmt.Errorf("%s must be hex: %w", name, err)
	}
	if len(key) < 32 {
		return nil, fmt.Errorf("%s is %d bytes, need at least 32", name, len(key))
	}
	return key, nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	v, err := strconv.Atoi(os.Getenv(key))
	if err != nil {
		return def
	}
	return v
}

func logLevel() slog.Level {
	switch os.Getenv("LOG_LEVEL") {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// checkHealth asks the running server whether it is well.
//
// Called by Docker, inside the container, against its own listener. It does
// not touch the database: a slow query would then mark the container
// unhealthy and have it restarted, which turns a slow database into an
// outage.
func checkHealth() error {
	addr := env("LISTEN", ":4000")
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	addr = strings.Replace(addr, "0.0.0.0", "127.0.0.1", 1)

	client := &http.Client{Timeout: 3 * time.Second}

	resp, err := client.Get("http://" + addr + "/v1/meta/health")
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health returned %d", resp.StatusCode)
	}
	return nil
}
