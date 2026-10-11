// Command netlink-jobs runs the work that happens on a timer.
//
// ─── Why this is its own process ─────────────────────────────────────────
//
// It could have been goroutines inside netlink-api, the way the idempotency
// purge already is. Two reasons it is not:
//
// A check that walks the whole audit log competes for the same connection pool
// as a customer trying to log in, and the customer should win. Separate
// processes make that a pool setting rather than a hope.
//
// And these jobs must run exactly as often as intended. netlink-api is the
// process that gets restarted for a deploy or scaled to two copies; work on a
// schedule inside it would then run twice, or restart its 24-hour timer every
// afternoon and never reach the end of it.
//
// ─── What it does not do ─────────────────────────────────────────────────
//
// It does not check usage. How accounting is counted is undecided on this
// project, and internal/jobs says at more length why a check written against an
// undecided design is worse than no check.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/coa"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/jobs"
	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
	"github.com/MohammedMogeab/NetlinkBackend/internal/push"
	"github.com/MohammedMogeab/NetlinkBackend/internal/sms"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

func main() {
	// Same as the other services: the image is distroless and has no shell, so
	// the container healthcheck runs the binary rather than curl.
	if len(os.Args) > 1 && os.Args[1] == "-health" {
		if err := checkHealth(); err != nil {
			fmt.Fprintln(os.Stderr, "unhealthy:", err)
			os.Exit(1)
		}
		return
	}

	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "netlink-jobs:", err)
		os.Exit(1)
	}
}

func run() error {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: logLevel(),
	}))
	slog.SetDefault(log)

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is not set")
	}

	ctx, stop := signal.NotifyContext(context.Background(),
		os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("bad DATABASE_URL: %w", err)
	}

	// Far smaller than the API's. This process runs one job at a time and its
	// queries are aggregates; a large pool here would only take connections
	// away from the service customers are waiting on.
	cfg.MaxConns = int32(envInt("DB_MAX_CONNS", 4))

	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer db.Close()

	if err := db.Ping(ctx); err != nil {
		return fmt.Errorf("the database did not answer: %w", err)
	}
	log.Info("database connected", slog.Int("max_conns", int(cfg.MaxConns)))

	pg := store.New(db)
	reg := metrics.NewRegistry()

	w := jobs.New(pg.Jobs(), log, reg, jobs.Config{
		Name:       os.Getenv("WORKER_NAME"),
		Poll:       envDuration("JOBS_POLL", 5*time.Second),
		StuckAfter: envDuration("JOBS_STUCK_AFTER", 15*time.Minute),
		Retention:  envDuration("JOBS_RETENTION", 14*24*time.Hour),
	})

	// ─── Sending the vouchers a supplier sold ────────────────────────────
	//
	// Built before Checks because Checks.Register only wires voucher.send when
	// both halves are present, and the schedule below only adds the kind when
	// the handler exists. Either missing means no job and a warning, not a kind
	// that fails every minute for ever.
	//
	// This is the half of the supplier feature that makes it real: Distribute
	// writes rows at 'queued' and nothing else moves them, so without this
	// every voucher a supplier sells sits in the queue and the customer who
	// paid for it never gets a code.
	voucherSender, err := newVoucherSender(log, reg)
	if err != nil {
		return err
	}

	// ─── Tapping a closed phone on the shoulder ──────────────────────────
	//
	// The bell already works and is the record. This is the part that reaches
	// somebody who is not looking at the app — which is most of the value of
	// "your data is nearly finished", because that warning is only useful
	// BEFORE they are cut off.
	//
	// Always built: unlike SMS there is no account to configure. An Expo push
	// token is the address and holding one is what proves the right to send
	// to that device, so EXPO_ACCESS_TOKEN is optional and turns on Expo's
	// stricter mode when set.
	pusher := push.New(push.Config{
		AccessToken: os.Getenv("EXPO_ACCESS_TOKEN"),
		Log:         log,
		Metrics:     reg,
	})

	checks := jobs.Checks{
		Q:          pg.Jobs(),
		Audit:      pg.Admin(),
		Statements: pg.Admin(),
		Accounts:   pg.Me(),
		Notices:    pg.Me(),
		Pushes:     pg.Me(),
		Push:       pusher,
		Log:        log,
		M:          reg,
	}

	if voucherSender != nil {
		// The same hasher and vault the API uses. A supplier's stock is real
		// cards, and PendingSends opens the encrypted code to put it in the
		// message — so the keys have to be the ones the codes were sealed with.
		hasher, vault, kerr := codeKeys()
		if kerr != nil {
			return kerr
		}
		checks.Vouchers = store.NewSupplierStore(pg, hasher, vault)
		checks.Sender = voucherSender
	}

	checks.Register(w)

	// ─── Cutting off sessions ────────────────────────────────────────────
	//
	// Only when PROVISION_VAULT_KEY is set, because without it no router's
	// shared secret can be opened and every attempt would fail. Off and said out
	// loud beats on and failing silently every minute.
	schedule := jobs.DefaultSchedule()
	schedule = append(schedule, jobs.PushSchedule()...)

	if voucherSender != nil {
		schedule = append(schedule, jobs.DistributionSchedule()...)
	} else {
		// Said out loud, because the symptom is a supplier insisting they sent
		// a code and a customer insisting they never got one — and both are
		// telling the truth.
		log.Warn("no SMS provider is configured, so supplier vouchers cannot " +
			"be sent. Every distribution will stay queued and every customer " +
			"who pays a supplier will get nothing.")
	}

	disconnects, err := newDisconnects(pg, log, reg)
	if err != nil {
		return err
	}
	if disconnects != nil {
		disconnects.Register(w)
		schedule = append(schedule, jobs.SessionSchedule()...)
	} else {
		// The symptom of this being off is a customer who keeps working after
		// their card expired, which reads as an accounting bug and is not one.
		log.Warn("PROVISION_VAULT_KEY is not set, so no router's shared secret " +
			"can be opened and sessions cannot be cut off. An expired or " +
			"disabled card will keep working until its session ends on its own.")
	}

	// ─── Metrics ─────────────────────────────────────────────────────────
	//
	// Its own endpoint, on its own port. The numbers this process produces —
	// balance drift above all — live in this process's registry and nothing
	// else can see them.
	//
	// Bound to localhost by default, like the API's, and for the same reason
	// written in internal/metrics: these numbers say how many customers there
	// are and whether an attack is being noticed.
	//
	// Worth knowing: as of today nothing scrapes this. There is no Prometheus
	// and no agent on the server — monitoring.yml installs neither — so the
	// gauges below are written and read by nobody yet. They are still written,
	// because the alternative is wiring them up later and having no idea
	// whether they were ever correct.
	addr := env("METRICS_LISTEN", "127.0.0.1:4001")
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", reg.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})

	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		log.Info("metrics listening", slog.String("addr", addr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("the metrics listener stopped", slog.Any("err", err))
		}
	}()
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()

	// ─── Work ────────────────────────────────────────────────────────────

	go w.Maintain(ctx, envDuration("JOBS_MAINTAIN", time.Minute))
	go checks.Scheduler(ctx, schedule)

	w.Run(ctx)

	log.Info("netlink-jobs stopped")
	return nil
}

// newDisconnects builds the pair of jobs that cut a session off.
//
// Returns nil, nil when PROVISION_VAULT_KEY is absent. That is not an error: a
// development or staging deployment without the key is a real configuration, and
// failing to start would be worse than running without the ability to disconnect.
// The caller says so in the log and leaves the two jobs unscheduled.
//
// ─── What holding this key means ─────────────────────────────────────────
//
// PROVISION_VAULT_KEY opens every router's RADIUS shared secret. This process now
// needs it, which makes netlink-jobs the second process holding it after
// netlink-api. The shared env_file means it was already in this container's
// environment and simply unused — the same note cmd/netlink-api makes about the
// same key. One env file per service is the actual fix and is a deployment
// change, not a code one.
func newDisconnects(pg *store.Postgres, log *slog.Logger,
	reg *metrics.Registry) (*jobs.Disconnects, error) {

	raw := os.Getenv("PROVISION_VAULT_KEY")
	if raw == "" {
		return nil, nil
	}

	key, err := hex.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("PROVISION_VAULT_KEY is not hex: %w", err)
	}
	vault, err := code.NewVault(key)
	if err != nil {
		return nil, fmt.Errorf("PROVISION_VAULT_KEY: %w", err)
	}

	client := coa.New()
	client.Timeout = envDuration("COA_TIMEOUT", 2*time.Second)
	client.Retries = envInt("COA_RETRIES", 2)

	return &jobs.Disconnects{
		Store: pg,
		Vault: vault,
		Send:  client,
		Log:   log,
		M:     reg,

		// Five attempts at one a minute. A router unreachable for five minutes is
		// not coming back inside the window that matters, and the session ends on
		// its own when ReapStaleSessions closes it.
		MaxAttempts: envInt("COA_MAX_ATTEMPTS", 5),

		// Two hundred per run, so a whole site going dark cannot hold the worker
		// for minutes while every other check waits behind it.
		Batch: envInt("COA_BATCH", 200),
	}, nil
}

// newVoucherSender builds the SMS client for supplier distributions, or nil.
//
// nil, not an error, when SMS_PROVIDER is unset: a deployment without an SMS
// gateway is a legitimate state — development, and any staging box before the
// gateway phone is set up — and the caller turns nil into a warning and no
// scheduled job.
//
// Deliberately NOT refusing to start in production the way the API's newSender
// does. There, no provider means no customer can register at all, so refusing
// is the only honest outcome. Here it means queued vouchers accumulate, which
// is bad but visible: the rows stay at 'queued', the supplier can see them,
// and they send as soon as a provider appears. Taking the whole jobs process
// down would also stop the balance reconciliation and the account purges,
// which have nothing to do with SMS.
func newVoucherSender(log *slog.Logger, reg *metrics.Registry) (*sms.HTTPSMS, error) {
	switch p := os.Getenv("SMS_PROVIDER"); p {
	case "", "log":
		return nil, nil

	case "httpsms":
		c, err := sms.NewHTTPSMS(sms.Config{
			BaseURL: os.Getenv("SMS_HTTPSMS_BASE_URL"),
			APIKey:  os.Getenv("SMS_HTTPSMS_API_KEY"),
			From:    os.Getenv("SMS_HTTPSMS_FROM"),
			Log:     log,
			Metrics: reg,
		})
		if err != nil {
			return nil, err
		}
		log.Info("supplier vouchers will be sent by SMS",
			slog.String("provider", "httpsms"),
			slog.String("from", c.From()))
		return c, nil

	default:
		return nil, fmt.Errorf("unknown SMS_PROVIDER %q", p)
	}
}

// codeKeys reads the two keys a card's code is derived with.
//
// Both, or neither. The lookup and verification HMAC and the encryption key are
// separate on purpose — internal/code explains why — and a process holding one
// of them can do half the job, which is the half that fails at the worst
// moment. So this refuses unless both are present and valid.
func codeKeys() (*code.Hasher, *code.Vault, error) {
	hmacKey, err := hexKey("CODE_KEY")
	if err != nil {
		return nil, nil, err
	}
	encKey, err := hexKey("CODE_VAULT_KEY")
	if err != nil {
		return nil, nil, err
	}

	hasher, err := code.NewHasher(hmacKey)
	if err != nil {
		return nil, nil, fmt.Errorf("CODE_KEY: %w", err)
	}
	vault, err := code.NewVault(encKey)
	if err != nil {
		return nil, nil, fmt.Errorf("CODE_VAULT_KEY: %w", err)
	}
	return hasher, vault, nil
}

func hexKey(name string) ([]byte, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return nil, fmt.Errorf("%s is not set, and sending a voucher means "+
			"opening the code on the card it was sold from", name)
	}
	key, err := hex.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("%s is not hex: %w", name, err)
	}
	return key, nil
}

// checkHealth asks the running process, not the database.
//
// The question the healthcheck answers is "is this container still working",
// and a process wedged on a handler would still have a healthy database.
func checkHealth() error {
	addr := env("METRICS_LISTEN", "127.0.0.1:4001")
	// A bare port means all interfaces; the healthcheck has to dial something.
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}

	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + net.JoinHostPort(hostOf(addr), portOf(addr)) + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz answered %d", resp.StatusCode)
	}
	return nil
}

func hostOf(addr string) string {
	h, _, err := net.SplitHostPort(addr)
	if err != nil || h == "" {
		return "127.0.0.1"
	}
	return h
}

func portOf(addr string) string {
	_, p, err := net.SplitHostPort(addr)
	if err != nil || p == "" {
		return "4001"
	}
	return p
}

// ─── Configuration ───────────────────────────────────────────────────────

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		// Not fatal, and said out loud. A typo'd pool size should not stop the
		// checks that protect money from running at all.
		slog.Warn("ignoring an unusable value", slog.String("key", key),
			slog.String("value", v), slog.Int("using", def))
		return def
	}
	return n
}

func envDuration(key string, def time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		slog.Warn("ignoring an unusable duration", slog.String("key", key),
			slog.String("value", v), slog.Duration("using", def))
		return def
	}
	return d
}

func logLevel() slog.Level {
	switch strings.ToLower(os.Getenv("LOG_LEVEL")) {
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
