// Command netlink-aaa is the brain FreeRADIUS asks.
//
// FreeRADIUS speaks the RADIUS protocol. This program decides. They talk over
// HTTP on localhost, so this listens on 127.0.0.1 only and is never reachable
// from the network.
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

	"github.com/MohammedMogeab/NetlinkBackend/internal/aaa"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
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
		fmt.Fprintln(os.Stderr, "netlink-aaa:", err)
		os.Exit(1)
	}
}

func run() error {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: logLevel(),
	}))
	slog.SetDefault(log)

	// Every address comes from the environment, never from the code. This is
	// what turns "move the database to its own server" into a one-line change
	// instead of a two-week job.
	dsn := env("DATABASE_URL", "")
	if dsn == "" {
		return errors.New("DATABASE_URL is not set")
	}

	// The key that makes a stolen database dump useless. It is never written
	// to the database, and it never appears in a log line.
	keyHex := os.Getenv("CODE_KEY")
	if keyHex == "" {
		return errors.New("CODE_KEY is not set (64 hex characters)")
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil {
		return fmt.Errorf("CODE_KEY must be hex: %w", err)
	}
	hasher, err := code.NewHasher(key)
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

	pg := store.New(db)

	// ─── Service ─────────────────────────────────────────────────────────

	limiter := aaa.NewLimiter(aaa.DefaultLimits(), func(n int) {
		// The realistic attack is many different codes tried from one place.
		// Per-code limits never see it, so this alarm matters.
		log.Error("code guessing detected across the system",
			"failures_this_hour", n)
	})

	// Read ONCE. This value is used in two places that must agree — the
	// Acct-Interim-Interval we hand the router, and the window after which
	// the reaper calls a session dead — and it used to be read separately in
	// each, with the default typed out twice. Changing one and missing the
	// other is the whole bug this is fixed from.
	interim := envDuration("INTERIM_INTERVAL", aaa.DefaultInterimInterval)

	svc := aaa.New(pg, hasher, limiter, aaa.Config{
		LeaseTTL:        envDuration("LEASE_TTL", 10*time.Minute),
		AllowanceBytes:  int64(envInt("LEASE_ALLOWANCE_MB", 250)) << 20,
		MaxSession:      envDuration("MAX_SESSION", 4*time.Hour),
		InterimInterval: interim,
	}, log)

	// ─── Background work ─────────────────────────────────────────────────

	go housekeeping(ctx, pg, limiter, interim, log)

	// ─── HTTP ────────────────────────────────────────────────────────────

	// 127.0.0.1 on purpose. Only FreeRADIUS on this machine may reach it.
	addr := env("LISTEN", "127.0.0.1:8090")

	srv := &http.Server{
		Addr:              addr,
		Handler:           aaa.NewHandler(svc, log).Routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
	}

	// Finish the requests already in flight. RADIUS retries anyway, so a
	// restart of a second or two is invisible to a customer — but there is
	// no reason to drop work we have already started.
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// strandedMaxAge is how far back the stranded-usage sweep will write.
//
// Seven days, which is inside both limits that make an older write wrong: a
// monthly statement is issued after the month ends, and usage_events chunks
// are compressed after thirty days. Anything older is reported instead, and
// settled by a person who can see which invoices are already out.
const strandedMaxAge = 7 * 24 * time.Hour

// housekeeping is the work that has to happen whether or not a packet arrives.
func housekeeping(ctx context.Context, pg *store.Postgres, limiter *aaa.Limiter,
	interim time.Duration, log *slog.Logger) {

	tick := time.NewTicker(time.Minute)
	defer tick.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			// A router that loses power never sends Accounting-Stop. Without
			// this the session stays open forever and its usage is never
			// finalised.
			//
			// Three intervals, and the interval has to be the one the ROUTER
			// was told to use. It was not: routers are provisioned with
			// radius-interim-update=5m and this defaulted to a minute, so the
			// window was three minutes and every session on every router was
			// declared dead two minutes before its first report could arrive.
			// 123 sessions, 0 still open, 91 of them recorded as lasting
			// about one second.
			//
			// aaa.DefaultInterimInterval and provision's are now asserted
			// equal by a test that imports both, because nothing else in
			// either package can notice when they drift apart.
			if n, err := pg.ReapStaleSessions(ctx, now, 3*interim); err != nil {
				log.Error("reaping stale sessions", "err", err)
			} else if n > 0 {
				log.Info("closed sessions that stopped reporting", "count", n)
			}

			// Usage waiting on a session that is already closed. Nothing else
			// writes it: ApplyUsage needs another packet, and CloseSession and
			// the reaper both require ended_at IS NULL. Without this the bytes
			// sit on the row for ever and the operator who served them is
			// never paid.
			//
			// After the reaper on purpose. A session it has just closed may
			// have been left mid-window by a late packet, and this is the pass
			// that picks that up.
			if n, old, err := pg.FlushStrandedUsage(ctx, now, strandedMaxAge); err != nil {
				log.Error("flushing stranded usage", "err", err)
			} else {
				if n > 0 {
					log.Info("wrote usage left on closed sessions", "sessions", n)
				}
				if old > 0 {
					// Not written: the window predates maxAge, so its row would
					// land in a month whose statement may already be paid, or
					// in a compressed chunk. A person has to decide.
					log.Warn("usage stranded on closed sessions is too old to write "+
						"automatically; an operator is owed for it",
						"sessions", old, "olderThan", strandedMaxAge)
				}
			}

			if _, err := pg.ReapExpiredLeases(ctx, now); err != nil {
				log.Error("reaping expired leases", "err", err)
			}

			// Without this, every code ever tried stays in memory, and a
			// spray attack becomes a way to exhaust the server.
			limiter.Sweep(now)
		}
	}
}

// ─── Environment ─────────────────────────────────────────────────────────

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

func envDuration(key string, def time.Duration) time.Duration {
	d, err := time.ParseDuration(os.Getenv(key))
	if err != nil {
		return def
	}
	return d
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
	addr := env("LISTEN", ":8090")
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	addr = strings.Replace(addr, "0.0.0.0", "127.0.0.1", 1)

	client := &http.Client{Timeout: 3 * time.Second}

	resp, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health returned %d", resp.StatusCode)
	}
	return nil
}
