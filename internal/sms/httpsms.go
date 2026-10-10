// Package sms delivers one-time codes to customers.
//
// ─── What is on the other end ────────────────────────────────────────────
//
// httpSMS is not a commercial aggregator. It is our own server with an Android
// phone attached to it: the phone holds the SIM, polls the server for work, and
// sends each message itself. Three consequences run through everything below,
// and they matter more than this code does.
//
//  1. A 200 means QUEUED, NOT DELIVERED. The aggregators tell you a message
//     reached the network. This tells you the phone will pick it up the next
//     time it asks. So SendOTP returning nil does not mean the customer has the
//     code, and nothing in this package can promise that it does.
//
//  2. If the phone goes offline, registration stops for everybody — silently.
//     Messages pile up, this API stays healthy, and no new customer can sign
//     up. That is why LastSeen exists and why it is polled: the failure has to
//     be visible, because it will not announce itself.
//
//  3. One phone, one SIM. That is the throughput and it is the single point of
//     failure.
package sms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
)

// ─── The message ─────────────────────────────────────────────────────────

// otpTemplate is the whole text a customer receives.
//
// It must stay under oneMessage units. Arabic is not in the GSM-7 alphabet, so
// an Arabic SMS is encoded as UCS-2 and one message is 70 characters, not 160.
// Go over and the gateway silently sends two — the customer sees one message,
// and we pay twice, on every single registration.
//
// With a six-digit code this is 62 units. Eight spare. TestOneMessageIsOneSMS
// fails if an edit spends them, which is the only reason that number is safe to
// write down here.
const otpTemplate = "رمز التحقق الخاص بك في نت لينك هو: %s\nلا تشاركه مع أي شخص."

// voucherTemplate is the access code a supplier sold, as the buyer receives it.
//
// Same 70-unit ceiling as the OTP, and less room to spare: a code is "NL" plus
// up to six vanity characters plus eight random ones, so 16 at worst against
// the OTP's fixed 6. That is why SendVoucher measures the finished message
// instead of relying on a number written in a comment — the OTP template can
// be counted once and this one cannot.
//
// It says the code works anywhere on purpose. The buyer has just been handed a
// code in one shop, and the single thing they need to know that no paper
// voucher ever told them is that it is not tied to that shop.
const voucherTemplate = "رمز نت لينك: %s\nيعمل في أي شبكة نت لينك."

// oneMessage is the UCS-2 limit for a single SMS.
const oneMessage = 70

// smsLength counts a message the way a carrier does.
//
// Not len(), which counts bytes — every Arabic letter is two of those in UTF-8
// and the count would be roughly double. Not len([]rune) either, which is right
// for Arabic but wrong in general: a character outside the basic plane, like an
// emoji, is one rune and two UCS-2 units. utf16 is what the radio actually
// counts.
func smsLength(s string) int { return len(utf16.Encode([]rune(s))) }

// ─── Errors ──────────────────────────────────────────────────────────────

var (
	// ErrGatewayAuth means the API key was refused. Nothing will be delivered
	// until somebody fixes it, so it is worth telling apart from a bad number.
	ErrGatewayAuth = errors.New("the SMS gateway refused our API key")

	// ErrRejected means the gateway understood us and would not send it —
	// usually a number it cannot accept.
	ErrRejected = errors.New("the SMS gateway rejected the message")

	// ErrNoHeartbeat means the gateway has no record of the phone ever asking
	// for work. A wrong `from` number looks exactly like this.
	ErrNoHeartbeat = errors.New("the gateway has never seen this phone")
)

// ─── The client ──────────────────────────────────────────────────────────

// Config is what NewHTTPSMS needs. Every field is required except Metrics.
type Config struct {
	// BaseURL is the gateway root, with no /v1 and no trailing slash —
	// for example https://sms.sstd.cc.
	BaseURL string

	// APIKey goes in the x-api-key header. Never logged.
	APIKey string

	// From is the number of the SIM in the gateway phone, in E.164. There is no
	// sensible default: get it wrong and every send is refused, or worse,
	// accepted by a phone that is not ours.
	From string

	Log *slog.Logger

	// Metrics may be nil, which turns the counters off. Useful in tests.
	Metrics *metrics.Registry
}

// HTTPSMS sends one-time codes through an httpSMS gateway.
type HTTPSMS struct {
	base    string
	key     string
	from    string
	http    *http.Client
	log     *slog.Logger
	metrics *metrics.Registry
}

// NewHTTPSMS validates the configuration and returns a client.
//
// It refuses rather than warning. A server that starts with a broken SMS
// configuration looks healthy and cannot register a single customer, and the
// first person to notice is a customer.
func NewHTTPSMS(cfg Config) (*HTTPSMS, error) {
	if cfg.Log == nil {
		return nil, errors.New("sms: no logger")
	}

	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, errors.New("sms: no gateway URL")
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, fmt.Errorf("sms: the gateway URL is not a URL: %w", err)
	}
	// https only, and not negotiable. The API key travels in a header on every
	// single request, so plain HTTP would hand it to anyone on the path — and
	// that key can send SMS from our number until it is rotated.
	if u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf(
			"sms: the gateway URL must be https with a host, got %q", base)
	}

	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("sms: no API key")
	}

	from := strings.TrimSpace(cfg.From)
	if err := checkE164(from); err != nil {
		return nil, fmt.Errorf("sms: the gateway number is unusable: %w", err)
	}

	return &HTTPSMS{
		base: base,
		key:  cfg.APIKey,
		from: from,
		// A gateway that has stopped answering must not hold a registration
		// request open. The customer is staring at a spinner while this waits.
		http:    &http.Client{Timeout: 10 * time.Second},
		log:     cfg.Log,
		metrics: cfg.Metrics,
	}, nil
}

// checkE164 is a shape check, not a validity check. It catches the mistakes
// people actually make in a config file — a leading 0, spaces, a local format —
// and it does not pretend to know which numbers exist.
func checkE164(s string) error {
	if s == "" {
		return errors.New("it is empty")
	}
	if !strings.HasPrefix(s, "+") {
		return fmt.Errorf("it must start with + and a country code, got %q", s)
	}
	digits := s[1:]
	if len(digits) < 8 || len(digits) > 15 {
		return fmt.Errorf(
			"a number has 8 to 15 digits after the +, this has %d", len(digits))
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return fmt.Errorf("%q is not a digit, so %q is not E.164", r, s)
		}
	}
	return nil
}

// ─── Sending ─────────────────────────────────────────────────────────────

type sendRequest struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Content string `json:"content"`

	// RequestID is for correlation, NOT idempotency.
	//
	// The gateway's own documentation calls it "used to track a request from the
	// client's perspective" and promises nothing about duplicates. That was
	// checked, because the opposite assumption is the dangerous one: believing
	// this deduplicates is what leads to a retry that sends a second code.
	//
	// So it is here for one reason — when a customer says the code never
	// arrived, this is what turns our challenge id into their message. It is
	// also why SendOTP never retries.
	RequestID string `json:"request_id,omitempty"`
}

// envelope is the shape every httpSMS answer has, success or failure.
type envelope struct {
	Status  string          `json:"status"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// SendOTP sends one code to one phone. It satisfies auth.Sender.
//
// challengeID is written into the request as a correlation id. It is not used
// for deduplication — see sendRequest.RequestID.
func (h *HTTPSMS) SendOTP(ctx context.Context, phone, code string,
	challengeID uuid.UUID) error {

	return h.send(ctx, phone, fmt.Sprintf(otpTemplate, code),
		challengeID.String(), code, "OTP")
}

// SendVoucher sends an access code a supplier sold to somebody.
//
// Separate from SendOTP because the two fail differently and must be counted
// differently. An OTP that does not arrive is one customer unable to register
// and retrying in a minute. A voucher that does not arrive is a customer who
// has PAID and has nothing — the supplier took their money — so it is retried
// by the jobs worker rather than abandoned, and the distribution row records
// why it failed so the supplier can see whether to fix the number or wait.
//
// ref is the distribution id, which is also what makes a retry traceable to
// the same sale.
func (h *HTTPSMS) SendVoucher(ctx context.Context, phone, code, ref string) error {
	text := fmt.Sprintf(voucherTemplate, code)

	// Checked rather than trusted. The code length varies — "NL" plus up to six
	// vanity characters plus eight random ones — so unlike the OTP template
	// this one cannot be measured once and written down. Over the limit the
	// gateway silently sends two messages: the customer sees one, and the
	// supplier is charged twice on every sale.
	if n := smsLength(text); n > oneMessage {
		return fmt.Errorf("%w: the voucher message is %d units, over the %d "+
			"a single Arabic SMS carries", ErrRejected, n, oneMessage)
	}

	return h.send(ctx, phone, text, ref, code, "voucher")
}

// send posts one message and interprets the answer.
//
// secret is removed from any error built out of the gateway's reply — see
// refusal. kind appears in the log line only, so the two kinds of message can
// be told apart when one of them starts failing.
func (h *HTTPSMS) send(ctx context.Context, phone, text, requestID, secret,
	kind string) error {

	code := secret

	body, err := json.Marshal(sendRequest{
		From:      h.from,
		To:        phone,
		Content:   text,
		RequestID: requestID,
	})
	if err != nil {
		return fmt.Errorf("sms: build the request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		h.base+"/v1/messages/send", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("sms: build the request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", h.key)

	resp, err := h.http.Do(req)
	if err != nil {
		h.failed()
		// The URL is in this error and the key is not; http.Client redacts
		// neither, so nothing secret may go into the request URL.
		return fmt.Errorf("sms: the gateway did not answer: %w", err)
	}
	defer resp.Body.Close()

	// Capped. A gateway answering with something enormous must not be able to
	// make this process allocate it.
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))

	if resp.StatusCode != http.StatusOK {
		h.failed()
		// The code is passed in so it can be scrubbed. Not theoretical: a
		// gateway that quotes the request it could not process puts a live OTP
		// in our error, and from there into a log that far more people can read
		// than can read SMS. A test proves this by echoing the body back.
		return h.refusal(resp.StatusCode, raw, code)
	}

	var env envelope
	var sent struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	// A 200 whose body we cannot read is still a 200: the message is queued. So
	// this is logged and not returned as an error — failing here would tell the
	// caller nothing was sent when something was, and the customer would be
	// asked to try again and get two codes.
	if err := json.Unmarshal(raw, &env); err != nil {
		h.log.Warn("the SMS gateway accepted the message but answered with something unreadable",
			slog.String("phone", auth.MaskPhone(phone)),
			slog.Any("err", err))
	} else {
		_ = json.Unmarshal(env.Data, &sent)
	}

	h.metric("netlink_sms_sent_total")

	// Queued, not delivered — the wording is deliberate, so nobody reading the
	// log concludes the customer has the code.
	h.log.Info("message queued with the SMS gateway",
		slog.String("kind", kind),
		slog.String("phone", auth.MaskPhone(phone)),
		slog.String("ref", requestID),
		slog.String("gatewayMessageId", sent.ID),
		slog.String("gatewayStatus", sent.Status))

	return nil
}

// refusal turns a non-200 into an error worth reading.
//
// It uses the gateway's own `message` field, which is prose meant for a human,
// and never the raw body. secret, when not empty, is removed from that message
// before it goes anywhere — see the caller.
func (h *HTTPSMS) refusal(status int, raw []byte, secret string) error {
	var env envelope
	detail := ""
	if err := json.Unmarshal(raw, &env); err == nil {
		detail = strings.TrimSpace(env.Message)
	}
	if detail == "" {
		detail = "no explanation given"
	}

	// Scrubbed before truncating, so a code near the end cannot survive by
	// being cut in half into something still guessable.
	if secret != "" {
		detail = strings.ReplaceAll(detail, secret, "••••••")
	}

	// A gateway with a lot to say must not put all of it in one log line.
	const most = 200
	if len(detail) > most {
		detail = detail[:most] + "…"
	}

	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%w: %s (check SMS_HTTPSMS_API_KEY)",
			ErrGatewayAuth, detail)
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: %s (status %d)", ErrRejected, detail, status)
	default:
		return fmt.Errorf("sms: the gateway answered %d: %s", status, detail)
	}
}

// ─── Is the phone still there? ───────────────────────────────────────────

// Heartbeat is the last time the gateway phone asked for work.
type Heartbeat struct {
	At time.Time

	// Charging matters more than it looks. The phone is the whole SMS system,
	// and one left off charge stops every registration in the country when the
	// battery runs out.
	Charging bool
}

// LastSeen asks the gateway when our phone last checked in.
//
// This is the check that turns the silent failure in this package's opening
// comment into something visible. A phone with no data, no power or a crashed
// app keeps this timestamp still while everything else looks healthy.
func (h *HTTPSMS) LastSeen(ctx context.Context) (Heartbeat, error) {
	u := fmt.Sprintf("%s/v1/heartbeats?owner=%s&limit=1",
		h.base, url.QueryEscape(h.from))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Heartbeat{}, fmt.Errorf("sms: build the request: %w", err)
	}
	req.Header.Set("x-api-key", h.key)

	resp, err := h.http.Do(req)
	if err != nil {
		return Heartbeat{}, fmt.Errorf("sms: the gateway did not answer: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		// No secret to scrub: this request carries no code, only our own number.
		return Heartbeat{}, h.refusal(resp.StatusCode, raw, "")
	}

	var env struct {
		Data []struct {
			Timestamp time.Time `json:"timestamp"`
			Charging  bool      `json:"charging"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return Heartbeat{}, fmt.Errorf("sms: unreadable heartbeat answer: %w", err)
	}

	// Sorted newest first by the gateway, and limit=1 above, so there is either
	// one or none.
	if len(env.Data) == 0 {
		return Heartbeat{}, fmt.Errorf("%w: %s", ErrNoHeartbeat, h.from)
	}

	return Heartbeat{At: env.Data[0].Timestamp, Charging: env.Data[0].Charging}, nil
}

// From is the gateway number, for a log line that has to name it.
func (h *HTTPSMS) From() string { return h.from }

// ─── Metrics ─────────────────────────────────────────────────────────────

func (h *HTTPSMS) metric(name string) {
	if h.metrics != nil {
		h.metrics.Inc(name)
	}
}

func (h *HTTPSMS) failed() { h.metric("netlink_sms_failed_total") }
