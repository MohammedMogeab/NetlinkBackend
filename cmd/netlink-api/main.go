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
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/api"
	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/cards"
	"github.com/MohammedMogeab/NetlinkBackend/internal/catalog"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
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

	sender, err := newSender(log)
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
	srv := api.NewServer(log, metaConfig(), metrics.NewRegistry())

	api.NewAuthHandler(authSvc, log).Register(srv.Mux())

	// The catalogue is readable without a token, but a supplier's token is
	// still read when present, so they see wholesale prices.
	api.NewCatalogHandler(catalog.NewService(pg.Catalog()), log).
		Register(srv.Mux(), issuer)

	vault, err := code.NewVault(codeKey)
	if err != nil {
		return err
	}

	api.NewCardHandler(cards.NewService(pg.Cards(), vault), log).
		Register(srv.Mux(), issuer)

	// Buying. The hasher is needed as well as the vault: issuing a card means
	// generating a code, and a code is hashed twice for the login path and
	// encrypted once so the customer can read it back. Three columns, three
	// jobs, two keys — see internal/code.
	hasher, err := code.NewHasher(codeHMACKey)
	if err != nil {
		return err
	}

	ordersStore := store.NewOrdersStore(pg, hasher, vault)
	api.NewOrderHandler(
		orders.NewService(ordersStore, catalog.NewService(pg.Catalog())), log).
		Register(srv.Mux(), issuer)

	return srv.Listen(ctx, env("LISTEN", ":4000"))
}

// ─── OTP delivery ────────────────────────────────────────────────────────

// logSender writes the code to the log instead of sending an SMS.
//
// For development only, and it refuses to start in production. A code in a
// log line is a code anyone with log access can use, and log access is far
// broader than SMS access.
type logSender struct{ log *slog.Logger }

func (s *logSender) SendOTP(_ context.Context, phone, code string) error {
	s.log.Warn("OTP not sent; printed instead. Development only.",
		slog.String("phone", auth.MaskPhone(phone)),
		slog.String("code", code))
	return nil
}

func newSender(log *slog.Logger) (auth.Sender, error) {
	switch os.Getenv("SMS_PROVIDER") {
	case "", "log":
		if env("ENV", "development") == "production" {
			return nil, errors.New(
				"SMS_PROVIDER is not set. Refusing to start in production " +
					"with OTP codes going to the log.")
		}
		log.Warn("OTP codes will be printed to the log, not sent by SMS")
		return &logSender{log: log}, nil

	default:
		// Real providers land here once one is commercially confirmed.
		// PRD.md lists this as an open question, so there is nothing to
		// implement against yet.
		return nil, fmt.Errorf("unknown SMS_PROVIDER %q",
			os.Getenv("SMS_PROVIDER"))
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
