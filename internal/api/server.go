package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
)

// Server is the public API the mobile app talks to.
type Server struct {
	mux     *http.ServeMux
	log     *slog.Logger
	cfg     MetaConfig
	metrics *metrics.Registry
	db      Pinger
}

// Pinger is whatever can prove the database is reachable.
//
// Required by NewServer rather than optional, and deliberately so. This used to
// be nothing at all: the health handler returned a hardcoded "ok", which meant
// it passed with the database unreachable, with the wrong schema, with the
// service unable to answer a single real request.
//
// That matters more than it sounds, because two deploy paths gate on it and
// both believed it:
//
//   - deploy/ansible/app.yml polls it for 60 seconds after `compose up`
//   - .github/workflows/deploy.yml polls it, and rolls back if it fails
//
// So the rollback could only ever catch a container that did not start. An
// optional checker would have left exactly the same hole one forgotten wiring
// call away, which is why this is a constructor argument.
type Pinger interface {
	Ping(ctx context.Context) error
}

// MetaConfig is what GET /meta/config returns.
//
// Fetched by the app at launch. The feature flags are kill switches: anything
// that depends on a payment provider or a partner agreement can be turned off
// server-side in minutes, instead of waiting for an app release and then for
// customers to install it.
type MetaConfig struct {
	MinSupportedAppVersion string           `json:"minSupportedAppVersion"`
	RecommendedAppVersion  string           `json:"recommendedAppVersion"`
	Currency               string           `json:"currency"`
	Region                 string           `json:"region"`
	DefaultRealm           string           `json:"defaultRealm"`
	SupportChannels        []SupportChannel `json:"supportChannels"`
	Features               map[string]bool  `json:"features"`
}

type SupportChannel struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
	Hours string `json:"hours"`
}

func DefaultMetaConfig() MetaConfig {
	return MetaConfig{
		MinSupportedAppVersion: "1.0.0",
		RecommendedAppVersion:  "1.0.0",
		Currency:               "YER",
		Region:                 "sanaa",
		DefaultRealm:           "nl",
		SupportChannels:        []SupportChannel{},
		Features: map[string]bool{
			// Off until there is something behind them. A flag that is on
			// before the feature works is worse than no flag.
			"customPackages":      false,
			"vanityCodes":         false,
			"gifting":             false,
			"supplierBuyOnDemand": false,
			"walletTopUp":         false,
		},
	}
}

func NewServer(log *slog.Logger, cfg MetaConfig, m *metrics.Registry, db Pinger) *Server {
	s := &Server{mux: http.NewServeMux(), log: log, cfg: cfg, metrics: m, db: db}

	s.mux.HandleFunc("GET /v1/meta/health", s.health)
	s.mux.HandleFunc("GET /v1/meta/config", s.metaConfig)

	// Not under /v1, and nginx does not proxy it — the site config only
	// forwards /v1/ and returns 404 for everything else. The numbers are
	// not secret in themselves, but they say how many customers there are,
	// when the system is busiest, and whether an attack is being noticed.
	s.mux.Handle("GET /metrics", m.Handler())

	return s
}

// Metrics is where handlers report what happened.
func (s *Server) Metrics() *metrics.Registry { return s.metrics }

// Mux exposes the router so feature handlers can register their routes.
func (s *Server) Mux() *http.ServeMux { return s.mux }

// Handler wraps the routes in the middleware every request needs.
//
// Order matters. RequestID is outermost so every log line and error body
// carries one, including a panic. Recover sits inside it so a panic is
// reported with its request id rather than anonymously.
func (s *Server) Handler() http.Handler {
	return Chain(s.mux,
		RequestID,
		Logging(s.log),
		s.count,
		Recover(s.log),
	)
}

// count feeds netlink_http_requests_total and netlink_http_errors_total.
//
// Inside Recover, so a panic is counted as an error rather than escaping
// uncounted — a crash that does not appear in the numbers is a crash nobody
// investigates.
func (s *Server) count(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)

		s.metrics.Inc("netlink_http_requests_total")
		if sw.status >= 500 {
			s.metrics.Inc("netlink_http_errors_total")
		}
	})
}

// health is what a load balancer and an uptime check call. It must stay
// cheap: if it touched the database, a slow query would take the whole
// service out of rotation.
// health says whether this process can actually serve a request.
//
// It answers the question the deploy asks, which is not "is the HTTP server
// listening" but "did the thing I just started work". Everything this service
// does needs the database, so reaching it is the smallest honest test — and it
// catches the case that matters most in practice: a new image whose schema the
// migrations have not been applied for.
//
// 503, not 500. The service is not broken, it is not ready, and the two mean
// different things to whatever is watching.
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	// Short, and independent of the client. A health probe that inherits a
	// hanging request's deadline can hang with it, and a deploy gate that hangs
	// is a deploy that neither succeeds nor rolls back.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()

	if err := s.db.Ping(ctx); err != nil {
		// Logged, because the response deliberately does not say why. Whoever
		// can reach this endpoint should not learn the database's state from
		// it, and whoever is on the server has the log.
		s.log.Error("health check failed: the database is not reachable", "err", err)
		Fail(w, r, ServiceUnavailable, "the service is not ready")
		return
	}

	OK(w, map[string]string{
		"status": "ok",
		"time":   time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) metaConfig(w http.ResponseWriter, r *http.Request) {
	OK(w, s.cfg)
}

// Listen runs the server until the context ends, then drains.
func (s *Server) Listen(ctx context.Context, addr string) error {
	srv := &http.Server{
		Addr:    addr,
		Handler: s.Handler(),

		// A client that opens a connection and sends nothing must not be
		// able to hold a slot open for ever. On Yemeni mobile data, half-
		// open connections are ordinary rather than hostile, so these are
		// generous but finite.
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	errc := make(chan error, 1)
	go func() {
		s.log.Info("api listening", slog.String("addr", addr))
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errc <- err
		}
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	s.log.Info("api shutting down")

	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}
