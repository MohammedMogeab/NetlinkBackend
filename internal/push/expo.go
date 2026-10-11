// Package push delivers a notification to a phone that is not open.
//
// ─── Why Expo's service and not Firebase directly ────────────────────────
//
// The app is Expo, so every device already has an ExponentPushToken. Sending
// through Expo means one HTTP call with one credential, and Expo relays to
// Firebase for Android and APNs for iOS — so the server never holds a
// Firebase service account, never signs a JWT, and never learns the
// difference between the two platforms.
//
// Talking to Firebase directly would mean a service-account key on the box
// that already holds every RADIUS secret in the country, plus a second code
// path for iOS whenever that ships. The trade is a dependency on Expo's
// relay, which is the same dependency the app already has for its builds.
//
// ─── What a 200 means ────────────────────────────────────────────────────
//
// Accepted, not delivered — the same caveat as internal/sms, and for a
// similar reason. Expo queues it, Firebase queues it, and the handset gets it
// when it next has a network. Nothing here ever knows it arrived.
//
// So push is an ADDITION to the bell and never a replacement. The row in
// notifications is the record; this is a tap on the shoulder that may or may
// not land.
package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
)

// The endpoint. Public, no account needed for unauthenticated sends — the
// token itself is the address, and holding one is what proves the right to
// send to that device.
const endpoint = "https://exp.host/--/api/v2/push/send"

// MaxBatch is how many messages Expo accepts in one request.
//
// Their documented limit is 100. Exceeding it is a 400 for the whole batch,
// so a run with 150 waiting would deliver nothing rather than 100.
const MaxBatch = 100

var (
	// ErrUnreachable is the service not answering. Retryable.
	ErrUnreachable = errors.New("the push service did not answer")

	// ErrRefused is the service answering with a refusal. Not retryable in
	// the same shape — the request is wrong, not the moment.
	ErrRefused = errors.New("the push service refused the request")
)

// Message is one notification going to one device.
type Message struct {
	// To is an ExponentPushToken[...]. One device.
	To string

	Title string
	Body  string

	// Data rides along and is what the app reads when the customer taps.
	// Keep it small: Expo documents a 4 KiB ceiling on the whole message, and
	// the useful content is a deep link and an id.
	Data map[string]string
}

// Receipt is what became of one message, in the order they were sent.
type Receipt struct {
	OK bool

	// Error is Expo's own code when OK is false. The one that matters is
	// DeviceNotRegistered: the app was uninstalled and the token is dead for
	// good, so the caller must stop using it rather than retry.
	Error string
}

// DeviceNotRegistered is the only error worth acting on automatically.
const DeviceNotRegistered = "DeviceNotRegistered"

// Client talks to Expo.
type Client struct {
	http *http.Client
	log  *slog.Logger
	m    *metrics.Registry

	// accessToken is optional and usually empty.
	//
	// Expo accepts unauthenticated sends, because the push token IS the
	// credential for that device. Setting EXPO_ACCESS_TOKEN turns on their
	// "enhanced security" mode, which refuses sends that do not carry it —
	// worth having once somebody could plausibly have scraped a token, and
	// not worth blocking launch on.
	accessToken string
}

type Config struct {
	AccessToken string
	Timeout     time.Duration
	Log         *slog.Logger
	Metrics     *metrics.Registry
}

func New(cfg Config) *Client {
	if cfg.Timeout <= 0 {
		// Longer than it sounds. This is one request carrying up to a hundred
		// messages, over a Yemeni uplink, to a service in another continent.
		cfg.Timeout = 20 * time.Second
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	return &Client{
		http:        &http.Client{Timeout: cfg.Timeout},
		log:         cfg.Log,
		m:           cfg.Metrics,
		accessToken: cfg.AccessToken,
	}
}

type outgoing struct {
	To    string            `json:"to"`
	Title string            `json:"title"`
	Body  string            `json:"body"`
	Data  map[string]string `json:"data,omitempty"`

	// Android only, and it is what makes the phone make a noise rather than
	// appear silently in the shade.
	Sound string `json:"sound,omitempty"`

	// How long Expo should keep trying if the device is off. A day: a phone
	// that has been off longer than that will see the bell when it opens the
	// app, and a week-old "your data is nearly finished" is noise.
	TTL int `json:"ttl,omitempty"`

	// 'high' so Android delivers it in Doze. Without it, a warning that the
	// customer is about to be cut off can wait hours for the phone to wake,
	// which is the entire window it was useful in.
	Priority string `json:"priority,omitempty"`
}

type response struct {
	Data   []ticket     `json:"data"`
	Errors []expoFailed `json:"errors"`
}

type ticket struct {
	Status  string `json:"status"`
	ID      string `json:"id"`
	Message string `json:"message"`
	Details struct {
		Error string `json:"error"`
	} `json:"details"`
}

type expoFailed struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Send delivers a batch and reports what became of each message.
//
// The returned slice is the same length and order as the input, so a caller
// can map a receipt back to the device it was for. A transport failure
// returns an error and no receipts — nothing was sent and the whole batch
// should be retried.
func (c *Client) Send(ctx context.Context, msgs []Message) ([]Receipt, error) {
	if len(msgs) == 0 {
		return nil, nil
	}
	if len(msgs) > MaxBatch {
		return nil, fmt.Errorf("%w: %d messages, the limit is %d",
			ErrRefused, len(msgs), MaxBatch)
	}

	out := make([]outgoing, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, outgoing{
			To:       m.To,
			Title:    m.Title,
			Body:     m.Body,
			Data:     m.Data,
			Sound:    "default",
			TTL:      int((24 * time.Hour).Seconds()),
			Priority: "high",
		})
	}

	body, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("push: build the request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint,
		bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("push: build the request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.accessToken)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		c.count("netlink_push_failures_total", int64(len(msgs)))
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()

	// Capped. A service answering with something enormous must not be able to
	// make this process allocate it.
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	if resp.StatusCode != http.StatusOK {
		c.count("netlink_push_failures_total", int64(len(msgs)))
		return nil, fmt.Errorf("%w: HTTP %d", ErrRefused, resp.StatusCode)
	}

	var parsed response
	if err := json.Unmarshal(raw, &parsed); err != nil {
		// A 200 we cannot read. Treated as unreachable rather than as success:
		// claiming delivery we cannot see would mark the notification pushed
		// and nobody would ever find out it was not.
		c.count("netlink_push_failures_total", int64(len(msgs)))
		return nil, fmt.Errorf("%w: unreadable answer: %v", ErrUnreachable, err)
	}

	if len(parsed.Errors) > 0 {
		c.count("netlink_push_failures_total", int64(len(msgs)))
		return nil, fmt.Errorf("%w: %s", ErrRefused, parsed.Errors[0].Message)
	}

	// Expo returns one ticket per message, in order. A shorter list means the
	// request was understood differently from how it was built, and guessing
	// which message got which ticket would attribute a dead token to the
	// wrong device.
	if len(parsed.Data) != len(msgs) {
		c.count("netlink_push_failures_total", int64(len(msgs)))
		return nil, fmt.Errorf("%w: %d tickets for %d messages",
			ErrRefused, len(parsed.Data), len(msgs))
	}

	receipts := make([]Receipt, 0, len(msgs))
	var ok, bad int64
	for _, t := range parsed.Data {
		if t.Status == "ok" {
			receipts = append(receipts, Receipt{OK: true})
			ok++
			continue
		}
		receipts = append(receipts, Receipt{OK: false, Error: t.Details.Error})
		bad++
	}

	c.count("netlink_push_sent_total", ok)
	c.count("netlink_push_failures_total", bad)

	// Accepted, not delivered — the wording is deliberate, so nobody reading
	// the log concludes a customer saw it.
	c.log.Info("push batch accepted by the service",
		slog.Int64("accepted", ok),
		slog.Int64("rejected", bad))

	return receipts, nil
}

func (c *Client) count(name string, n int64) {
	if c.m != nil && n > 0 {
		c.m.Add(name, n)
	}
}
