// Package metrics exposes the numbers the alerts are built on.
//
// Written by hand rather than pulling in a client library. The Prometheus
// text format is a dozen lines to produce, and this service exports about a
// dozen metrics — a dependency that large, for that little, is not a trade
// worth making on the machine that also holds the database.
//
// Every metric here exists because an alert or a dashboard names it. A
// metric nobody looks at is noise that makes the ones that matter harder to
// find, so if an alert is deleted its metric should go with it.
package metrics

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Registry holds the counters and gauges for one process.
type Registry struct {
	mu       sync.RWMutex
	counters map[string]*counter
	gauges   map[string]*gauge
	started  time.Time
}

type counter struct {
	help string
	v    atomic.Int64
}

type gauge struct {
	help string
	v    atomic.Int64 // seconds, bytes or a count — never a float
}

func NewRegistry() *Registry {
	r := &Registry{
		counters: make(map[string]*counter),
		gauges:   make(map[string]*gauge),
		started:  time.Now(),
	}
	r.declare()
	return r
}

// declare registers every metric up front.
//
// So a fresh process exports zeros rather than nothing. The difference
// matters: an alert on `rate(netlink_auth_rejected_total[5m])` cannot fire
// against a metric that has never appeared, and "no data" is not the same
// as "no failures" — but a dashboard shows them the same way.
func (r *Registry) declare() {
	for name, help := range map[string]string{
		"netlink_auth_accepted_total": "Access-Accept answers returned.",
		"netlink_auth_rejected_total": "Access-Reject answers returned, for any reason.",
		"netlink_auth_errors_total":   "Authentications that failed on our side, not the customer's.",

		"netlink_accounting_received_total": "Accounting packets handled.",
		"netlink_accounting_errors_total":   "Accounting packets we could not record. Each one is usage nobody was charged for.",

		"netlink_code_guess_blocked_total": "Login attempts refused by the rate limiter.",

		"netlink_orders_created_total":   "Orders created.",
		"netlink_orders_fulfilled_total": "Orders that produced a card.",
		"netlink_orders_failed_total":    "Orders that did not.",

		"netlink_idempotent_replays_total": "Requests answered from a stored response instead of being run twice.",

		// "accepted by the gateway" is as far as these can honestly go. The
		// gateway is an Android phone that collects messages when it feels
		// like it, so nothing here knows whether a code was delivered.
		"netlink_sms_sent_total":                 "OTP messages the SMS gateway accepted. Accepted, not delivered.",
		"netlink_sms_failed_total":               "OTP messages the SMS gateway refused or never received. Each one is a customer who cannot register.",
		"netlink_sms_gateway_check_errors_total": "Failed attempts to ask the gateway whether its phone is alive. While this is climbing, the liveness gauge below is not being updated and cannot be trusted.",

		// Counted apart from the OTP numbers above because they mean different
		// things. An OTP that fails is somebody who cannot register and will
		// try again in a minute. A voucher that fails is somebody who has
		// already PAID a supplier and has nothing, so this climbing is a
		// queue of people owed internet.
		"netlink_voucher_sends_total":         "Supplier voucher messages the SMS gateway accepted. Accepted, not delivered.",
		"netlink_voucher_send_failures_total": "Supplier voucher messages that could not be sent. Each one is a customer who paid a supplier and has no code.",

		// Notifications the sweep actually wrote, which is not how many cards
		// qualified: the unique index discards anything already said. So this
		// being flat is the healthy state and a spike means a batch of cards
		// crossed a threshold together.
		"netlink_notices_written_total": "Low-balance and expiry notifications written.",

		// Push. "Accepted by the service", not delivered — Expo queues it,
		// Firebase queues it, and the handset gets it when it next has a
		// network. Nothing here ever learns it arrived, which is the same
		// caveat the SMS counters carry and for the same reason.
		"netlink_push_notifications_total": "Notifications at least one device accepted a push for.",
		"netlink_push_sent_total":          "Individual push messages the service accepted.",
		"netlink_push_failures_total":      "Push messages the service rejected or never received.",

		"netlink_http_requests_total": "HTTP requests served.",
		"netlink_http_errors_total":   "HTTP requests answered with 5xx.",

		// Set by netlink-jobs. A job that gave up is work somebody expected to
		// happen that never will, and nothing else mentions it again.
		"netlink_jobs_completed_total": "Jobs that finished successfully.",
		"netlink_jobs_failed_total":    "Job attempts that failed, including ones that will be retried.",
		"netlink_jobs_gave_up_total":   "Jobs that used every attempt and were abandoned. Each one is work that was supposed to happen and did not.",
	} {
		r.counters[name] = &counter{help: help}
	}

	for name, help := range map[string]string{
		"netlink_sessions_open": "Sessions currently open.",
		"netlink_leases_held":   "Cards currently held by a router.",

		// The two that protect money. Both are set by netlink-jobs, not by
		// a request path, so they keep their last value until it runs again.
		"netlink_backup_last_success_timestamp": "Unix time of the last successful backup. Alerted on when it falls behind.",
		"netlink_last_accounting_timestamp":     "Unix time of the last accounting packet. Stale means customers may be using data nobody is charging for.",
		"netlink_balance_reconciliation_drift":  "Rows where the ledger and the balance snapshot disagree. Must be zero.",

		// Operator invoices against our own numbers. Never expected to be zero
		// — a router counts its interface and we count what sessions reported,
		// so a few percent is normal. What counts as too much belongs in the
		// alert rule, not here: it is a judgement that will change as we learn
		// what normal looks like, and a threshold in code needs a deploy to tune.
		//
		// Basis points, not percent, because this registry stores int64. At
		// whole percents a 2.5% drift rounds to 2 and an alert written for
		// "more than 5%" cannot tell 5.4 from 5.0. 250 is 2.5%.
		"netlink_operator_claim_drift_bps": "Largest disagreement between an operator's invoice and our own byte count, in basis points of ours. 250 is 2.5%.",
		"netlink_operator_claims_recorded": "Recent statements an operator has invoiced for, which the drift above is computed from. Zero means the drift figure means nothing yet.",
		"netlink_operator_claims_awaiting": "Issued statements no operator invoice has arrived for. Money we have not paid.",

		// Sessions we decided to cut off and could not reach. Every one is a
		// customer using data on a card we have already decided to stop, and it
		// stays that way until the stale-session reaper closes it.
		"netlink_sessions_undeliverable_disconnect": "Open sessions marked to be cut off that cannot be reached: no tunnel peer, no RADIUS client row, or out of attempts.",

		// Stays at zero when no SMS gateway is configured, and the alert on it
		// is written to ignore zero for that reason — a development server
		// must not be permanently alarming.
		"netlink_sms_gateway_last_seen_timestamp": "Unix time the SMS gateway phone last asked for work. Stale means no customer in the country can register, while everything else looks healthy.",

		// The queue, as it stands right now. Ready climbing means nothing is
		// draining it; Dead above zero means work was abandoned.
		"netlink_jobs_ready":   "Jobs claimable right now.",
		"netlink_jobs_running": "Jobs currently held by a worker.",
		"netlink_jobs_dead":    "Jobs that were abandoned after using every attempt.",

		// The audit log is only evidence while the chain holds, and nothing
		// checked it unless somebody remembered to type `audit verify`.
		//
		// Two metrics rather than one, because they fail differently: the flag
		// says the chain is broken, and the timestamp says nobody has looked.
		// A verification job that silently stopped running would leave the flag
		// at 1 for ever, looking fine.
		"netlink_audit_chain_intact":            "1 when the audit hash chain verified, 0 when a row did not follow from the one before it.",
		"netlink_audit_last_verified_timestamp": "Unix time the audit chain was last checked. Stale means nothing is checking.",

		"netlink_db_connections_in_use": "Database connections currently checked out.",
		"netlink_build_info":            "Always 1. Carries the version as a label.",
	} {
		r.gauges[name] = &gauge{help: help}
	}
}

// Inc adds one to a counter. Unknown names are ignored rather than panicking:
// a typo in a metric name must not take down the request that reported it.
func (r *Registry) Inc(name string) { r.Add(name, 1) }

func (r *Registry) Add(name string, n int64) {
	r.mu.RLock()
	c := r.counters[name]
	r.mu.RUnlock()
	if c != nil {
		c.v.Add(n)
	}
}

// Set writes a gauge.
func (r *Registry) Set(name string, v int64) {
	r.mu.RLock()
	g := r.gauges[name]
	r.mu.RUnlock()
	if g != nil {
		g.v.Store(v)
	}
}

// SetTime writes a gauge as a Unix timestamp.
func (r *Registry) SetTime(name string, t time.Time) {
	r.Set(name, t.Unix())
}

// Handler serves the Prometheus text format.
//
// It must not be reachable from the internet. The numbers are not secret in
// themselves, but they tell an attacker how many customers there are, when
// the system is busiest and whether an attack is being noticed. It is bound
// to localhost, and nginx does not proxy it.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		var b strings.Builder

		r.mu.RLock()
		defer r.mu.RUnlock()

		names := make([]string, 0, len(r.counters))
		for n := range r.counters {
			names = append(names, n)
		}
		sort.Strings(names)

		for _, n := range names {
			c := r.counters[n]
			fmt.Fprintf(&b, "# HELP %s %s\n", n, c.help)
			fmt.Fprintf(&b, "# TYPE %s counter\n", n)
			fmt.Fprintf(&b, "%s %d\n", n, c.v.Load())
		}

		names = names[:0]
		for n := range r.gauges {
			names = append(names, n)
		}
		sort.Strings(names)

		for _, n := range names {
			g := r.gauges[n]
			fmt.Fprintf(&b, "# HELP %s %s\n", n, g.help)
			fmt.Fprintf(&b, "# TYPE %s gauge\n", n)
			fmt.Fprintf(&b, "%s %d\n", n, g.v.Load())
		}

		fmt.Fprintf(&b, "# HELP netlink_uptime_seconds Seconds since this process started.\n")
		fmt.Fprintf(&b, "# TYPE netlink_uptime_seconds gauge\n")
		fmt.Fprintf(&b, "netlink_uptime_seconds %d\n", int64(time.Since(r.started).Seconds()))

		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(b.String()))
	})
}

// Names lists every metric, so a test can check that each alert refers to
// one that exists. An alert naming a metric nobody exports never fires, and
// a monitoring system that cannot fire is worse than none — it is believed.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]string, 0, len(r.counters)+len(r.gauges))
	for n := range r.counters {
		out = append(out, n)
	}
	for n := range r.gauges {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
