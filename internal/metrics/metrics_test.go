package metrics

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestCountersAndGauges(t *testing.T) {
	r := NewRegistry()

	r.Inc("netlink_auth_accepted_total")
	r.Inc("netlink_auth_accepted_total")
	r.Add("netlink_auth_rejected_total", 5)
	r.Set("netlink_sessions_open", 42)

	body := scrape(t, r)

	for _, want := range []string{
		"netlink_auth_accepted_total 2",
		"netlink_auth_rejected_total 5",
		"netlink_sessions_open 42",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}

// A fresh process must export zeros, not nothing.
//
// An alert on rate(...[5m]) cannot fire against a metric that has never
// appeared, and "no data" is not the same as "no failures" — though a
// dashboard draws them identically.
func TestEveryMetricIsExportedBeforeItIsUsed(t *testing.T) {
	body := scrape(t, NewRegistry())

	for _, name := range NewRegistry().Names() {
		if !strings.Contains(body, name+" ") {
			t.Errorf("%s is declared but not exported on a fresh registry", name)
		}
	}
}

// The reason this package exists. monitoring.yml alerted on metrics that
// nothing produced, so none of those alerts could ever have fired —
// including the two that protect money.
func TestEveryAlertNamesAMetricWeExport(t *testing.T) {
	path := filepath.Join("..", "..", "deploy", "ansible", "monitoring.yml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("cannot read %s: %v", path, err)
	}

	exported := map[string]bool{}
	for _, n := range NewRegistry().Names() {
		exported[n] = true
	}
	// Exported by node_exporter, not by us.
	for _, n := range []string{
		"up",
		"node_filesystem_avail_bytes",
		"node_filesystem_size_bytes",
	} {
		exported[n] = true
	}

	// Exported by the host rather than by this process. pgbackrest and
	// WireGuard live on the machine, not inside the container, so the API
	// has no way to see either; a root-owned script writes them to a file
	// the agent reads.
	//
	// Read out of the script rather than listed here on purpose. A list
	// would let the script stop producing a metric while this test kept
	// agreeing that it existed, which is the precise failure this whole
	// test was written to catch.
	script := filepath.Join("..", "..", "deploy", "scripts", "netlink-textfile-metrics")
	b, err := os.ReadFile(script)
	if err != nil {
		t.Fatalf("cannot read %s: %v -- monitoring.yml alerts on metrics this script produces, so if it has moved the alerts are already broken", script, err)
	}
	for _, m := range regexp.MustCompile(`# TYPE (netlink_[a-z_]+)`).FindAllStringSubmatch(string(b), -1) {
		exported[m[1]] = true
	}

	// Every netlink_* identifier that appears in an expr.
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`netlink_[a-z_]+`).FindAllString(string(raw), -1) {
		seen[m] = true
	}

	if len(seen) == 0 {
		t.Fatal("found no netlink_ metrics in monitoring.yml; has it moved?")
	}

	for name := range seen {
		if !exported[name] {
			t.Errorf("monitoring.yml alerts on %q, which nothing exports. "+
				"That alert can never fire, and an alert that cannot fire is "+
				"worse than none because it is believed.", name)
		}
	}
}

func TestUnknownNameDoesNotPanic(t *testing.T) {
	r := NewRegistry()

	// A typo in a metric name must not take down the request that reported
	// it. Losing one number is better than losing the work.
	r.Inc("netlink_this_does_not_exist")
	r.Set("also_not_real", 1)
}

func TestSetTime(t *testing.T) {
	r := NewRegistry()
	when := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)

	r.SetTime("netlink_backup_last_success_timestamp", when)

	if !strings.Contains(scrape(t, r),
		"netlink_backup_last_success_timestamp 1790164800") {
		t.Error("the timestamp was not exported as Unix seconds")
	}
}

func TestOutputIsValidPrometheusText(t *testing.T) {
	r := NewRegistry()
	r.Inc("netlink_http_requests_total")

	body := scrape(t, r)

	// Every metric needs HELP and TYPE before its value, or a scraper
	// rejects the whole response and every metric is lost, not just one.
	for _, name := range r.Names() {
		for _, want := range []string{
			"# HELP " + name + " ",
			"# TYPE " + name + " ",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("missing %q", want)
			}
		}
	}

	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		if len(strings.Fields(line)) != 2 {
			t.Errorf("not a valid sample: %q", line)
		}
	}
}

func scrape(t *testing.T, r *Registry) string {
	t.Helper()

	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))

	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	return rec.Body.String()
}
