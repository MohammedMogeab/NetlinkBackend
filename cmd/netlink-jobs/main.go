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

	"github.com/MohammedMogeab/NetlinkBackend/internal/jobs"
	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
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

	checks := jobs.Checks{
		Q:     pg.Jobs(),
		Audit: pg.Admin(),
		Log:   log,
		M:     reg,
	}
	checks.Register(w)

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
	go checks.Scheduler(ctx, jobs.DefaultSchedule())

	w.Run(ctx)

	log.Info("netlink-jobs stopped")
	return nil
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
