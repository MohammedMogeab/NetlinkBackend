// Package coa ends a live session on a router.
//
// This is RADIUS Dynamic Authorization (RFC 5176) — a Disconnect-Request sent to
// the router on UDP 3799. It is the thing internal/aaa.Disconnector has described
// since it was written and nothing implemented, which meant:
//
//   - a card an admin disabled kept browsing until it reconnected
//   - rotate-code could not drop the session it promises to drop
//   - time and validity running out mid-session were not enforced at all
//   - an unlimited package had nothing bounding it but Session-Timeout
//
// Data running out was already enforced, by the router, from
// Mikrotik-Total-Limit at login. Everything else in that list needed this.
//
// The router side is already on: every script internal/provision generates sets
// `/radius incoming set accept=yes port=3799`.
//
// ─── Why the packet is built by hand ─────────────────────────────────────
//
// A Disconnect-Request is a fixed 20-byte header and three attributes. Taking a
// dependency for that means auditing somebody else's MD5 ordering anyway, on the
// one code path whose failure mode is "the customer stays online" — quiet, and
// invisible in any log that only records what we sent.
package coa

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"time"
)

// RADIUS packet codes from RFC 5176.
const (
	codeDisconnectRequest = 40
	codeDisconnectACK     = 41
	codeDisconnectNAK     = 42
)

// Attribute types from RFC 2865 and RFC 2869.
const (
	attrUserName             = 1
	attrNASIdentifier        = 32
	attrAcctSessionID        = 44
	attrEventTimestamp       = 55
	attrMessageAuthenticator = 80
)

const headerLen = 20

var (
	// ErrRefused is a Disconnect-NAK: the router understood and declined,
	// almost always because it has no such session any more. That is a normal
	// answer and not a fault — the customer already left.
	ErrRefused = errors.New("the router refused the disconnect")

	// ErrForged is a reply whose authenticator does not match the shared
	// secret. Either the secret is wrong or somebody is answering for the
	// router, and both are worth the same alarm.
	ErrForged = errors.New("the reply was not signed with the shared secret")
)

// Target is one router, as reachable as it needs to be to take a packet.
type Target struct {
	// Addr is the router's address inside the tunnel. Port 3799 is added if
	// none is given.
	Addr string

	// NASIdentifier must be exactly what the router calls itself in its own
	// RADIUS configuration. A Disconnect-Request naming a different NAS is
	// silently ignored by RouterOS, which looks identical to a lost packet.
	NASIdentifier string

	// Secret is the RADIUS shared secret for this router, from the vault.
	Secret string
}

// Client sends Disconnect-Requests.
//
// Safe for concurrent use: every call opens its own socket. That is deliberate —
// a shared socket needs the identifier space managed across goroutines, and at a
// few disconnects a minute a socket per call costs nothing and removes the whole
// class of mismatched-reply bugs.
type Client struct {
	// Timeout bounds one attempt. Short: the router is on the other end of a
	// tunnel we control, and a slow answer is a lost packet.
	Timeout time.Duration

	// Retries is how many times to resend before giving up. UDP, so a lost
	// packet is ordinary.
	Retries int

	// now and dial exist for the tests.
	now  func() time.Time
	dial func(network, addr string) (net.Conn, error)
}

func New() *Client {
	return &Client{
		Timeout: 2 * time.Second,
		Retries: 2,
		now:     time.Now,
		dial:    net.Dial,
	}
}

// Disconnect asks the router to end one session.
//
// Returns nil on a Disconnect-ACK. ErrRefused on a NAK, which normally means the
// session had already ended and should be treated as success by the caller.
func (c *Client) Disconnect(ctx context.Context, t Target, acctSessionID string) error {
	if t.Addr == "" {
		return errors.New("coa: no router address")
	}
	if t.Secret == "" {
		return errors.New("coa: no shared secret")
	}
	if acctSessionID == "" {
		return errors.New("coa: no session to disconnect")
	}

	addr := t.Addr
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, "3799")
	}

	var last error
	for attempt := 0; attempt <= c.Retries; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		// A new identifier each attempt, so a late reply to the previous one
		// cannot be mistaken for an answer to this one.
		id := byte(attempt + 1)
		packet := c.build(id, t, acctSessionID)

		err := c.exchange(ctx, addr, packet, t.Secret, id)
		if err == nil {
			return nil
		}
		// A NAK is a real answer. Resending cannot change it.
		if errors.Is(err, ErrRefused) || errors.Is(err, ErrForged) {
			return err
		}
		last = err
	}
	return fmt.Errorf("coa: no answer from %s after %d attempts: %w",
		addr, c.Retries+1, last)
}

// build assembles and signs one Disconnect-Request.
//
// ─── The signing order, which is not obvious ─────────────────────────────
//
// Two things sign this packet and each covers the other, so the order matters
// and getting it wrong produces a packet that looks right and is rejected:
//
//	Request Authenticator   MD5(Code|ID|Length|16 zeros|Attributes|Secret)
//	                        RFC 5176 says compute it as for an Accounting-Request
//
//	Message-Authenticator   HMAC-MD5(Code|ID|Length|Authenticator|Attributes)
//	                        RFC 3579, and RFC 5176 requires it to be present
//
// The Authenticator covers the attributes, which include Message-Authenticator;
// Message-Authenticator covers the Authenticator field. The way out — and what
// FreeRADIUS does in rad_sign, so it is what the other end expects — is:
//
//  1. write Message-Authenticator as 16 zero bytes
//  2. leave the Authenticator field as 16 zero bytes
//  3. HMAC the whole packet, write the result into Message-Authenticator
//  4. MD5 the whole packet plus the secret, write that into the Authenticator
//
// A verifier undoes it in the same order: zero the Authenticator, check the
// HMAC, then restore and check the MD5.
func (c *Client) build(id byte, t Target, acctSessionID string) []byte {
	var attrs []byte

	// Acct-Session-Id identifies which session to end. RFC 5176 permits a
	// session to be named by this alone, which is the whole reason User-Name is
	// left out below.
	attrs = appendAttr(attrs, attrAcctSessionID, []byte(acctSessionID))

	// NAS-Identifier, because a router ignores a request that names a different
	// NAS — and ignoring is indistinguishable from a lost packet.
	if t.NASIdentifier != "" {
		attrs = appendAttr(attrs, attrNASIdentifier, []byte(t.NASIdentifier))
	}

	// Event-Timestamp, so a captured packet cannot be replayed indefinitely.
	// RouterOS may not check it; sending it costs six bytes.
	ts := make([]byte, 4)
	binary.BigEndian.PutUint32(ts, uint32(c.now().Unix()))
	attrs = appendAttr(attrs, attrEventTimestamp, ts)

	// Deliberately NO User-Name.
	//
	// It would be the access code — the customer's working credential — and it
	// is not needed: Acct-Session-Id names the session on its own. RADIUS
	// attributes are not encrypted, so this would put a live credential on the
	// wire and into any packet capture or router log that records the request.
	_ = attrUserName

	// Message-Authenticator, zeroed for now. Step 1.
	maOffset := headerLen + len(attrs) + 2
	attrs = appendAttr(attrs, attrMessageAuthenticator, make([]byte, 16))

	packet := make([]byte, headerLen+len(attrs))
	packet[0] = codeDisconnectRequest
	packet[1] = id
	binary.BigEndian.PutUint16(packet[2:4], uint16(len(packet)))
	// packet[4:20] is the Authenticator, left as zeros. Step 2.
	copy(packet[headerLen:], attrs)

	// Step 3: HMAC over the packet as it stands — zeroed Authenticator, zeroed
	// Message-Authenticator — and write it in.
	mac := hmac.New(md5.New, []byte(t.Secret))
	mac.Write(packet)
	copy(packet[maOffset:maOffset+16], mac.Sum(nil))

	// Step 4: MD5 over the packet with the real Message-Authenticator, plus the
	// secret, into the Authenticator field.
	sum := md5.New()
	sum.Write(packet)
	sum.Write([]byte(t.Secret))
	copy(packet[4:20], sum.Sum(nil))

	return packet
}

// exchange sends one packet and checks the reply.
func (c *Client) exchange(ctx context.Context, addr string, packet []byte,
	secret string, id byte) error {

	conn, err := c.dial("udp", addr)
	if err != nil {
		return fmt.Errorf("coa: dial %s: %w", addr, err)
	}
	defer conn.Close()

	deadline := c.now().Add(c.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	if _, err := conn.Write(packet); err != nil {
		return fmt.Errorf("coa: send: %w", err)
	}

	// 4096 is generous for a reply that is a header and maybe one attribute.
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		return fmt.Errorf("coa: read: %w", err)
	}
	return verifyReply(buf[:n], packet, secret, id)
}

// verifyReply checks that the answer came from something holding the secret.
//
// Without this, anything on the tunnel could answer ACK and we would record a
// session as disconnected while the customer kept browsing — the exact failure
// this package exists to remove, reintroduced one layer up.
func verifyReply(reply, request []byte, secret string, id byte) error {
	if len(reply) < headerLen {
		return fmt.Errorf("coa: reply is %d bytes, too short to be RADIUS", len(reply))
	}
	if reply[1] != id {
		return fmt.Errorf("coa: reply is for identifier %d, not %d", reply[1], id)
	}

	length := int(binary.BigEndian.Uint16(reply[2:4]))
	if length < headerLen || length > len(reply) {
		return fmt.Errorf("coa: reply says it is %d bytes and arrived as %d",
			length, len(reply))
	}
	reply = reply[:length]

	// Response Authenticator = MD5(Code|ID|Length|Request Authenticator|
	//                              Attributes|Secret)
	sum := md5.New()
	sum.Write(reply[:4])
	sum.Write(request[4:20])
	sum.Write(reply[headerLen:])
	sum.Write([]byte(secret))

	if !hmac.Equal(sum.Sum(nil), reply[4:20]) {
		return ErrForged
	}

	switch reply[0] {
	case codeDisconnectACK:
		return nil
	case codeDisconnectNAK:
		return ErrRefused
	default:
		return fmt.Errorf("coa: unexpected reply code %d", reply[0])
	}
}

// appendAttr writes one type-length-value attribute.
//
// RADIUS length is one byte and covers the type and length bytes too, so a value
// cannot exceed 253. Longer is truncated rather than refused: the only field that
// can approach it is Acct-Session-Id, and disconnecting the session with a
// truncated id fails loudly at the router, while refusing to build the packet
// would leave the session up with nothing sent.
func appendAttr(dst []byte, typ byte, value []byte) []byte {
	if len(value) > 253 {
		value = value[:253]
	}
	dst = append(dst, typ, byte(len(value)+2))
	return append(dst, value...)
}
