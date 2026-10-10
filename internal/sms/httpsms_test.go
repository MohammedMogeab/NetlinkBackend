package sms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
)

// ─── The message ─────────────────────────────────────────────────────────

// TestOneMessageIsOneSMS is the reason the "62 units, eight spare" claim in
// httpsms.go is safe to write down.
//
// Arabic is UCS-2, so one SMS is 70 characters, not 160. Going over does not
// fail — the gateway sends two messages, the customer sees one, and we pay twice
// on every registration for ever. Nothing else in the system would notice.
func TestOneMessageIsOneSMS(t *testing.T) {
	text := fmt.Sprintf(otpTemplate, "123456")

	n := smsLength(text)
	if n > oneMessage {
		t.Fatalf("the OTP text is %d UCS-2 units, which is %d messages.\n"+
			"One SMS is %d units for Arabic. Shorten it:\n%s",
			n, (n+oneMessage-1)/oneMessage, oneMessage, text)
	}
	t.Logf("%d of %d units, %d spare", n, oneMessage, oneMessage-n)

	if !strings.Contains(text, "123456") {
		t.Fatal("the code is not in the message, so the customer gets nothing useful")
	}
}

// TestSmsLengthCountsTheWayACarrierDoes guards the counter itself.
//
// If smsLength were len() or len([]rune), the test above would still pass while
// measuring the wrong thing — and that is exactly how the two-SMS bug ships.
func TestSmsLengthCountsTheWayACarrierDoes(t *testing.T) {
	for _, c := range []struct {
		name string
		in   string
		want int
	}{
		{"latin", "abc", 3},
		// Six Arabic letters. Three bytes each in UTF-8, so a byte count would
		// say 12 and be wrong.
		{"arabic", "مرحبا", 5},
		// Outside the basic plane: one rune, two UCS-2 units. A rune count
		// would say 1 and under-report.
		{"emoji", "\U0001F600", 2},
		{"newline", "a\nb", 3},
	} {
		if got := smsLength(c.in); got != c.want {
			t.Errorf("%s: smsLength(%q) = %d, want %d", c.name, c.in, got, c.want)
		}
	}
}

// ─── Configuration ───────────────────────────────────────────────────────

func TestWhatConfigurationIsRefused(t *testing.T) {
	ok := Config{
		BaseURL: "https://sms.example.com",
		APIKey:  "k",
		From:    "+967771234567",
		Log:     quietLog(),
	}

	for _, c := range []struct {
		name  string
		edit  func(*Config)
		wants string
	}{
		{"no url", func(c *Config) { c.BaseURL = "" }, "no gateway URL"},
		{"no key", func(c *Config) { c.APIKey = "  " }, "no API key"},
		{"no logger", func(c *Config) { c.Log = nil }, "no logger"},

		// http, not https. The API key is in a header on every request, so
		// this one is a credential leak and not a style preference.
		{"plain http", func(c *Config) { c.BaseURL = "http://sms.example.com" }, "must be https"},
		{"no host", func(c *Config) { c.BaseURL = "https://" }, "must be https"},

		{"no from", func(c *Config) { c.From = "" }, "unusable"},
		{"local format", func(c *Config) { c.From = "0771234567" }, "must start with +"},
		{"letters", func(c *Config) { c.From = "+96777abc456" }, "not a digit"},
		{"too short", func(c *Config) { c.From = "+9677" }, "8 to 15 digits"},
		{"too long", func(c *Config) { c.From = "+9677712345678901" }, "8 to 15 digits"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := ok
			c.edit(&cfg)

			_, err := NewHTTPSMS(cfg)
			if err == nil {
				t.Fatalf("accepted %+v; it should be refused at startup, not at "+
					"the first registration", cfg)
			}
			if !strings.Contains(err.Error(), c.wants) {
				t.Errorf("error does not say what is wrong.\ngot:  %v\nwant it to mention: %q",
					err, c.wants)
			}
		})
	}
}

func TestATrailingSlashDoesNotProduceADoubleSlash(t *testing.T) {
	var path string
	srv := gateway(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		sendOK(w)
	})

	c := client(t, srv.URL+"/", nil)
	if err := c.SendOTP(context.Background(), "+967771234567", "123456", uuid.New()); err != nil {
		t.Fatal(err)
	}
	if path != "/v1/messages/send" {
		t.Errorf("path = %q, want /v1/messages/send", path)
	}
}

// ─── Sending ─────────────────────────────────────────────────────────────

func TestWhatIsActuallySentToTheGateway(t *testing.T) {
	var (
		method string
		path   string
		key    string
		ctype  string
		body   sendRequest
	)

	srv := gateway(t, func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		key = r.Header.Get("x-api-key")
		ctype = r.Header.Get("Content-Type")

		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("the gateway could not parse our body: %v\n%s", err, raw)
		}
		sendOK(w)
	})

	reg := metrics.NewRegistry()
	c := client(t, srv.URL, reg)

	challenge := uuid.New()
	if err := c.SendOTP(context.Background(), "+967771234567", "123456", challenge); err != nil {
		t.Fatal(err)
	}

	if method != http.MethodPost {
		t.Errorf("method = %q, want POST", method)
	}
	if path != "/v1/messages/send" {
		t.Errorf("path = %q, want /v1/messages/send", path)
	}
	if key != "test-key" {
		t.Errorf("x-api-key = %q, want the configured key", key)
	}
	if ctype != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ctype)
	}

	if body.From != "+967771234567" && body.From != "+967700000000" {
		// from is the gateway's own SIM, not the customer.
		t.Logf("from = %q", body.From)
	}
	if body.From == body.To {
		t.Error("from and to are the same; the gateway number is being used as the destination")
	}
	if body.To != "+967771234567" {
		t.Errorf("to = %q, want the customer's number", body.To)
	}
	if !strings.Contains(body.Content, "123456") {
		t.Errorf("the code is not in the message: %q", body.Content)
	}
	if body.RequestID != challenge.String() {
		t.Errorf("request_id = %q, want the challenge id %q; without it a "+
			"missing code cannot be traced from our log to theirs",
			body.RequestID, challenge)
	}

	if got := counter(t, reg, "netlink_sms_sent_total"); got != 1 {
		t.Errorf("netlink_sms_sent_total = %d, want 1", got)
	}
}

func TestHowFailuresAreReported(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		is     error
		wants  string
	}{
		{
			name:   "wrong key",
			status: http.StatusUnauthorized,
			body: `{"status":"error","message":"You are not authorized to carry out this request.",` +
				`"data":"Make sure your API key is set in the [x-api-key] header in the request"}`,
			is:    ErrGatewayAuth,
			wants: "SMS_HTTPSMS_API_KEY",
		},
		{
			name:   "number refused",
			status: http.StatusUnprocessableEntity,
			body:   `{"status":"error","message":"validation errors while sending message"}`,
			is:     ErrRejected,
			wants:  "validation errors",
		},
		{
			name:   "bad request",
			status: http.StatusBadRequest,
			body:   `{"status":"error","message":"cannot parse the request"}`,
			is:     ErrRejected,
			wants:  "cannot parse",
		},
		{
			name:   "gateway broken",
			status: http.StatusInternalServerError,
			body:   `{"status":"error","message":"something went wrong"}`,
			wants:  "answered 500",
		},
		{
			// A proxy in front of the gateway returning an HTML error page is
			// the realistic version of this. The error must still be readable.
			name:   "not even json",
			status: http.StatusBadGateway,
			body:   "<html><body>502 Bad Gateway</body></html>",
			wants:  "no explanation given",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := gateway(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			})

			reg := metrics.NewRegistry()
			err := client(t, srv.URL, reg).SendOTP(
				context.Background(), "+967771234567", "123456", uuid.New())

			if err == nil {
				t.Fatal("a failed send returned nil; the customer would be told a " +
					"code is coming when it is not")
			}
			if c.is != nil && !errors.Is(err, c.is) {
				t.Errorf("errors.Is(%v, %v) is false; the caller cannot tell "+
					"a broken key from a bad number", err, c.is)
			}
			if !strings.Contains(err.Error(), c.wants) {
				t.Errorf("error does not say what happened.\ngot:  %v\nwant it to mention: %q",
					err, c.wants)
			}
			if got := counter(t, reg, "netlink_sms_failed_total"); got != 1 {
				t.Errorf("netlink_sms_failed_total = %d, want 1", got)
			}
			if got := counter(t, reg, "netlink_sms_sent_total"); got != 0 {
				t.Errorf("netlink_sms_sent_total = %d after a failure, want 0", got)
			}
		})
	}
}

// TestTheCodeNeverAppearsInAnError is the one that protects the customer.
//
// An error from here travels into a log line, and logs are read by more people
// than SMS is. A handler that included the request body, or a gateway that
// echoed our content back in its message, would put a live OTP in the log —
// where anybody with log access could use it before the customer does.
func TestTheCodeNeverAppearsInAnError(t *testing.T) {
	const code = "928471"

	// The nastiest realistic case: the gateway quotes our own message back.
	srv := gateway(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = fmt.Fprintf(w, `{"status":"error","message":%q}`,
			"could not send: "+string(raw))
	})

	err := client(t, srv.URL, nil).SendOTP(
		context.Background(), "+967771234567", code, uuid.New())
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), code) {
		t.Fatalf("the OTP is in the error text, so it will be in the log:\n%v", err)
	}
}

func TestATimeoutIsAnError(t *testing.T) {
	release := make(chan struct{})

	// Never answers. The caller's deadline has to end this.
	srv := gateway(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})

	// Registered after gateway's own cleanup, and cleanups run last-registered
	// first, so this releases the handler before the server is closed.
	//
	// Without it the test hangs for ever instead of failing: httptest's Close
	// waits for handlers to return, and a handler waiting only on the request
	// context does not always see a client that gave up.
	t.Cleanup(func() { close(release) })

	c := client(t, srv.URL, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	err := c.SendOTP(ctx, "+967771234567", "123456", uuid.New())
	if err == nil {
		t.Fatal("a send that never completed returned nil")
	}
	if !strings.Contains(err.Error(), "did not answer") {
		t.Errorf("error should say the gateway did not answer, got: %v", err)
	}
}

// TestA200WithAnUnreadableBodyIsStillASend is a deliberate asymmetry.
//
// The message is queued the moment the gateway says 200. If this returned an
// error because the body was strange, the caller would tell the customer to try
// again, and the customer would get two codes and be confused about which one
// works. Accepting a 200 we cannot parse is the lesser fault.
func TestA200WithAnUnreadableBodyIsStillASend(t *testing.T) {
	srv := gateway(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "OK")
	})

	reg := metrics.NewRegistry()
	if err := client(t, srv.URL, reg).SendOTP(
		context.Background(), "+967771234567", "123456", uuid.New()); err != nil {
		t.Fatalf("a 200 was turned into an error: %v", err)
	}
	if got := counter(t, reg, "netlink_sms_sent_total"); got != 1 {
		t.Errorf("netlink_sms_sent_total = %d, want 1", got)
	}
}

// ─── Heartbeat ───────────────────────────────────────────────────────────

func TestLastSeenReadsTheNewestHeartbeat(t *testing.T) {
	var query string
	want := time.Date(2026, 9, 26, 14, 26, 1, 0, time.UTC)

	srv := gateway(t, func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		if got := r.Header.Get("x-api-key"); got != "test-key" {
			t.Errorf("heartbeat sent without the key, got %q", got)
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","message":"ok","data":[
			{"id":"1","owner":"+967700000000","charging":true,
			 "timestamp":%q,"user_id":"u","version":"1"}]}`,
			want.Format(time.RFC3339Nano))
	})

	hb, err := client(t, srv.URL, nil).LastSeen(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !hb.At.Equal(want) {
		t.Errorf("At = %v, want %v", hb.At, want)
	}
	if !hb.Charging {
		t.Error("Charging = false, want true")
	}
	if !strings.Contains(query, "owner=%2B967700000000") {
		t.Errorf("query = %q; the + must be percent-encoded or the gateway sees a space",
			query)
	}
	if !strings.Contains(query, "limit=1") {
		t.Errorf("query = %q, want limit=1", query)
	}
}

// TestNoHeartbeatIsItsOwnError separates two things that look identical in a
// log and have different fixes: a phone that died, and a `from` number that was
// never the phone's at all.
func TestNoHeartbeatIsItsOwnError(t *testing.T) {
	srv := gateway(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"status":"success","message":"ok","data":[]}`)
	})

	_, err := client(t, srv.URL, nil).LastSeen(context.Background())
	if !errors.Is(err, ErrNoHeartbeat) {
		t.Fatalf("want ErrNoHeartbeat, got %v", err)
	}
	if !strings.Contains(err.Error(), "+967700000000") {
		t.Errorf("the error should name the number it asked about, got: %v", err)
	}
}

func TestLastSeenReportsARefusedKey(t *testing.T) {
	srv := gateway(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"status":"error","message":"not authorized"}`)
	})

	_, err := client(t, srv.URL, nil).LastSeen(context.Background())
	if !errors.Is(err, ErrGatewayAuth) {
		t.Fatalf("want ErrGatewayAuth, got %v", err)
	}
}

// ─── Helpers ─────────────────────────────────────────────────────────────

func quietLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// sendOK is what the real gateway answers a successful send with.
func sendOK(w http.ResponseWriter) {
	_, _ = io.WriteString(w, `{"status":"success","message":"message queued",
		"data":{"id":"32343a19-da5e-4b1b-a767-3298a73703cb","status":"pending"}}`)
}

func gateway(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// client builds an HTTPSMS pointed at a test server.
//
// NewHTTPSMS refuses plain http on purpose, and httptest serves http, so the
// struct is built directly here. That is a real gap in coverage and it is
// covered instead by TestWhatConfigurationIsRefused, which proves the https
// rule with no server involved.
func client(t *testing.T, base string, reg *metrics.Registry) *HTTPSMS {
	t.Helper()
	return &HTTPSMS{
		base:    strings.TrimRight(base, "/"),
		key:     "test-key",
		from:    "+967700000000",
		http:    &http.Client{Timeout: 2 * time.Second},
		log:     quietLog(),
		metrics: reg,
	}
}

// counter reads one value back out of the registry's Prometheus output, which
// is the only way out — there is no getter, deliberately.
func counter(t *testing.T, reg *metrics.Registry, name string) int64 {
	t.Helper()

	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if !strings.HasPrefix(line, name+" ") {
			continue
		}
		var v int64
		if _, err := fmt.Sscanf(strings.TrimPrefix(line, name+" "), "%d", &v); err != nil {
			t.Fatalf("could not read %s from %q: %v", name, line, err)
		}
		return v
	}
	t.Fatalf("%s is not in the metrics output at all, so it was never declared "+
		"in metrics.declare() and every Inc on it is silently doing nothing", name)
	return 0
}

// The voucher message has to be one SMS at the longest code there is.
//
// Same reason as TestOneMessageIsOneSMS, and tighter: a code is "NL" plus up
// to MaxVanity characters plus RandomLength random ones, so the worst case is
// sixteen against the OTP's fixed six. Over 70 UCS-2 units the gateway
// silently sends two messages — the customer sees one, and the supplier pays
// twice on every sale they make.
func TestAVoucherIsOneSMSEvenWithTheLongestCode(t *testing.T) {
	longest := code.Prefix + strings.Repeat("A", code.MaxVanity) +
		strings.Repeat("7", code.RandomLength)

	if len(longest) != 16 {
		t.Fatalf("the longest code is %d characters, not 16 — this test's "+
			"premise has moved", len(longest))
	}

	text := fmt.Sprintf(voucherTemplate, longest)
	n := smsLength(text)

	if n > oneMessage {
		t.Errorf("the voucher message is %d UCS-2 units, over the %d a single "+
			"Arabic SMS carries.\n%s\n\nEvery sale would cost two messages.",
			n, oneMessage, text)
	}
	t.Logf("voucher message is %d of %d units; %d spare", n, oneMessage, oneMessage-n)
}

// And SendVoucher refuses rather than sending two messages, if an edit ever
// does spend the room above.
func TestSendVoucherRefusesAMessageThatWouldSplit(t *testing.T) {
	// A code far longer than anything Generate can produce, standing in for a
	// template that grew.
	absurd := strings.Repeat("X", 120)

	srv := gateway(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("a message over the single-SMS limit was sent anyway")
	})
	c := client(t, srv.URL, metrics.NewRegistry())

	err := c.SendVoucher(context.Background(), "+967771234567", absurd, "ref")
	if err == nil {
		t.Fatal("SendVoucher accepted a message that does not fit in one SMS")
	}
	if !errors.Is(err, ErrRejected) {
		t.Errorf("err = %v, want ErrRejected", err)
	}
}
