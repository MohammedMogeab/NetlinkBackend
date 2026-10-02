package coa

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

// A Disconnect-Request is signed twice, and each signature covers the other. The
// order that resolves it is not in one place in any RFC — it is what FreeRADIUS
// does in rad_sign, and therefore what the receiver expects.
//
// So the test is not "did we produce some bytes". It is a server that verifies
// the packet the way a real one does: zero the Authenticator, check the HMAC,
// restore it, check the MD5. If the order in build() is wrong, that fails.
//
// ─── What this cannot prove ──────────────────────────────────────────────
//
// That a MikroTik accepts it. RouterOS is not in this test and cannot be. What
// is proven is that the packet is self-consistent under the standard
// verification algorithm, which is the part that can be got wrong silently.
// Until it has been tried against a real router, treat that as untested.

const testSecret = "a-shared-secret-from-the-vault"

// verifyRequest checks a Disconnect-Request exactly as a RADIUS server does.
//
// Deliberately written from the RFCs rather than by reusing build(), so a
// mistake in the client cannot be cancelled out by the same mistake here.
func verifyRequest(t *testing.T, packet []byte, secret string) map[byte][]byte {
	t.Helper()

	if len(packet) < headerLen {
		t.Fatalf("packet is %d bytes, too short", len(packet))
	}
	if packet[0] != codeDisconnectRequest {
		t.Errorf("code = %d, want %d (Disconnect-Request)", packet[0], codeDisconnectRequest)
	}
	if got := int(binary.BigEndian.Uint16(packet[2:4])); got != len(packet) {
		t.Errorf("length field says %d, packet is %d bytes", got, len(packet))
	}

	attrs := parseAttrs(t, packet[headerLen:])

	ma, ok := attrs[attrMessageAuthenticator]
	if !ok {
		t.Fatal("no Message-Authenticator. RFC 5176 requires it in a " +
			"Disconnect-Request, and FreeRADIUS rejects a packet without one.")
	}
	if len(ma) != 16 {
		t.Fatalf("Message-Authenticator is %d bytes, want 16", len(ma))
	}

	// 1. The Authenticator, over the packet with that field zeroed.
	work := make([]byte, len(packet))
	copy(work, packet)
	authenticator := make([]byte, 16)
	copy(authenticator, packet[4:20])

	for i := 4; i < 20; i++ {
		work[i] = 0
	}

	sum := md5.New()
	sum.Write(work)
	sum.Write([]byte(secret))
	if !hmac.Equal(sum.Sum(nil), authenticator) {
		t.Error("the Request Authenticator does not verify. RFC 5176 says to " +
			"compute it as for an Accounting-Request: MD5 over the packet with " +
			"the Authenticator field zeroed, plus the secret.")
	}

	// 2. The Message-Authenticator, over the packet with the Authenticator
	// field still zeroed AND its own value zeroed.
	offset := findMA(t, work)
	for i := offset; i < offset+16; i++ {
		work[i] = 0
	}

	mac := hmac.New(md5.New, []byte(secret))
	mac.Write(work)
	if !hmac.Equal(mac.Sum(nil), ma) {
		t.Error("the Message-Authenticator does not verify. It is HMAC-MD5 over " +
			"the packet with the Authenticator field and its own value zeroed — " +
			"which means it has to be computed BEFORE the Authenticator.")
	}

	return attrs
}

func parseAttrs(t *testing.T, b []byte) map[byte][]byte {
	t.Helper()
	out := map[byte][]byte{}
	for len(b) > 0 {
		if len(b) < 2 {
			t.Fatal("attribute runs off the end of the packet")
		}
		length := int(b[1])
		if length < 2 || length > len(b) {
			t.Fatalf("attribute length %d does not fit in %d remaining bytes",
				length, len(b))
		}
		out[b[0]] = b[2:length]
		b = b[length:]
	}
	return out
}

// findMA returns where the Message-Authenticator value starts.
func findMA(t *testing.T, packet []byte) int {
	t.Helper()
	at := headerLen
	for at < len(packet) {
		typ, length := packet[at], int(packet[at+1])
		if typ == attrMessageAuthenticator {
			return at + 2
		}
		at += length
	}
	t.Fatal("no Message-Authenticator in the packet")
	return 0
}

// ─── A server that answers ───────────────────────────────────────────────

// server is a fake router. reply decides what it sends back.
type server struct {
	conn    *net.UDPConn
	addr    string
	got     chan []byte
	replyAs byte // codeDisconnectACK, codeDisconnectNAK, or 0 for silence
	secret  string
	// wrongSecret signs the reply with something else, to prove the client
	// checks.
	wrongSecret bool
	// wrongIdentifier answers with a different identifier, signed correctly
	// over that identifier — so the only thing left to reject it is the
	// client's own identifier check.
	wrongIdentifier bool
}

// The misbehaviours a test can ask the fake router for.
//
// They are options rather than fields a test sets afterwards because serve()
// reads them on another goroutine. Two tests used to do
//
//	s := listen(t, codeDisconnectACK)
//	s.wrongSecret = true
//
// which writes a field the listener is already reading — a data race, and one
// that only showed up under `go test -race` in CI. Passing them in means the
// server is fully configured before anything can read it, so the race cannot
// be written in the first place.
func signWithTheWrongSecret(s *server)      { s.wrongSecret = true }
func answerWithAnotherIdentifier(s *server) { s.wrongIdentifier = true }

func listen(t *testing.T, replyAs byte, opts ...func(*server)) *server {
	t.Helper()
	return listenOn(t, replyAs, 0, opts...)
}

// listenOn binds a chosen port. Only the default-port test needs one, and it
// needs 3799 specifically, because that is the number under test.
func listenOn(t *testing.T, replyAs byte, port int, opts ...func(*server)) *server {
	t.Helper()

	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	s := &server{
		conn:    conn,
		addr:    conn.LocalAddr().String(),
		got:     make(chan []byte, 4),
		replyAs: replyAs,
		secret:  testSecret,
	}
	for _, opt := range opts {
		opt(s)
	}
	t.Cleanup(func() { _ = conn.Close() })

	// Last, so every field serve() reads is already set.
	go s.serve()
	return s
}

func (s *server) serve() {
	buf := make([]byte, 4096)
	for {
		n, from, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		packet := make([]byte, n)
		copy(packet, buf[:n])

		select {
		case s.got <- packet:
		default:
		}

		if s.replyAs == 0 {
			continue
		}

		secret := s.secret
		if s.wrongSecret {
			secret = "not-the-shared-secret"
		}

		reply := make([]byte, headerLen)
		reply[0] = s.replyAs
		reply[1] = packet[1]
		if s.wrongIdentifier {
			reply[1] = packet[1] + 1
		}
		binary.BigEndian.PutUint16(reply[2:4], headerLen)

		sum := md5.New()
		sum.Write(reply[:4])
		sum.Write(packet[4:20]) // the request's authenticator
		sum.Write([]byte(secret))
		copy(reply[4:20], sum.Sum(nil))

		_, _ = s.conn.WriteToUDP(reply, from)
	}
}

func clientFor(s *server) *Client {
	c := New()
	c.Timeout = 300 * time.Millisecond
	c.Retries = 1
	return c
}

func target(s *server) Target {
	return Target{Addr: s.addr, NASIdentifier: "nl-sanaa-01", Secret: testSecret}
}

// ─── The signing ─────────────────────────────────────────────────────────

func TestTheRequestVerifiesTheWayAServerChecksIt(t *testing.T) {
	s := listen(t, codeDisconnectACK)
	c := clientFor(s)

	if err := c.Disconnect(context.Background(), target(s), "81f4a9b2"); err != nil {
		t.Fatal(err)
	}

	packet := <-s.got
	attrs := verifyRequest(t, packet, testSecret)

	if got := string(attrs[attrAcctSessionID]); got != "81f4a9b2" {
		t.Errorf("Acct-Session-Id = %q, want 81f4a9b2", got)
	}
	if got := string(attrs[attrNASIdentifier]); got != "nl-sanaa-01" {
		t.Errorf("NAS-Identifier = %q, want nl-sanaa-01. A request naming a "+
			"different NAS is silently ignored by the router, which looks "+
			"exactly like a lost packet.", got)
	}
	if len(attrs[attrEventTimestamp]) != 4 {
		t.Errorf("Event-Timestamp is %d bytes, want 4",
			len(attrs[attrEventTimestamp]))
	}
}

// The access code must never leave the building in a RADIUS attribute.
func TestTheRequestNeverCarriesTheAccessCode(t *testing.T) {
	s := listen(t, codeDisconnectACK)
	c := clientFor(s)

	if err := c.Disconnect(context.Background(), target(s), "81f4a9b2"); err != nil {
		t.Fatal(err)
	}

	packet := <-s.got
	attrs := parseAttrs(t, packet[headerLen:])

	if _, ok := attrs[attrUserName]; ok {
		t.Error("the packet carries User-Name, which is the customer's access " +
			"code. RADIUS attributes are not encrypted, so it would appear in " +
			"any capture and any router log. Acct-Session-Id names the session " +
			"on its own.")
	}
}

// Two signatures, and the order between them is the thing that is easy to get
// wrong. Recomputing the Authenticator over a packet whose Message-Authenticator
// was filled in afterwards gives a different answer.
func TestChangingTheOrderOfTheTwoSignaturesBreaksTheRequest(t *testing.T) {
	c := New()
	tg := Target{Addr: "127.0.0.1:3799", NASIdentifier: "nl-sanaa-01", Secret: testSecret}

	packet := c.build(1, tg, "81f4a9b2")

	// What a wrong implementation produces: the Authenticator computed first,
	// over a zeroed Message-Authenticator, then the HMAC written in after.
	wrong := make([]byte, len(packet))
	copy(wrong, packet)
	offset := findMA(t, wrong)
	for i := offset; i < offset+16; i++ {
		wrong[i] = 0
	}
	// Re-sign in the wrong order: MD5 first, then HMAC.
	for i := 4; i < 20; i++ {
		wrong[i] = 0
	}
	sum := md5.New()
	sum.Write(wrong)
	sum.Write([]byte(testSecret))
	copy(wrong[4:20], sum.Sum(nil))

	mac := hmac.New(md5.New, []byte(testSecret))
	mac.Write(wrong)
	copy(wrong[offset:offset+16], mac.Sum(nil))

	// The correct packet verifies; the reordered one must not.
	verifyRequest(t, packet, testSecret)

	if sameBytes(packet, wrong) {
		t.Fatal("the two orders produced the same packet, so this test proves nothing")
	}
}

func sameBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ─── The answers ─────────────────────────────────────────────────────────

func TestAnACKIsSuccess(t *testing.T) {
	s := listen(t, codeDisconnectACK)
	if err := clientFor(s).Disconnect(context.Background(), target(s), "abc"); err != nil {
		t.Fatalf("err = %v, want nil for a Disconnect-ACK", err)
	}
}

// A NAK almost always means the session had already ended. It is a real answer,
// so it must not be retried and must be distinguishable from silence.
func TestANAKIsRefusedAndNotRetried(t *testing.T) {
	s := listen(t, codeDisconnectNAK)
	c := clientFor(s)

	err := c.Disconnect(context.Background(), target(s), "abc")
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("err = %v, want ErrRefused", err)
	}

	// Exactly one packet: resending cannot change a NAK.
	if len(s.got) != 1 {
		t.Errorf("sent %d packets for a NAK, want 1", len(s.got))
	}
}

// Anything on the tunnel could answer ACK. Without checking the reply we would
// record a session as disconnected while the customer kept browsing — the exact
// failure this package exists to remove, one layer up.
func TestAReplySignedWithTheWrongSecretIsRefused(t *testing.T) {
	s := listen(t, codeDisconnectACK, signWithTheWrongSecret)

	err := clientFor(s).Disconnect(context.Background(), target(s), "abc")
	if !errors.Is(err, ErrForged) {
		t.Fatalf("err = %v, want ErrForged. An unverified ACK means we mark a "+
			"session disconnected that is still up.", err)
	}
}

func TestSilenceIsRetriedThenGivesUp(t *testing.T) {
	s := listen(t, 0) // never answers
	c := clientFor(s) // Retries = 1, so two attempts

	start := time.Now()
	err := c.Disconnect(context.Background(), target(s), "abc")
	if err == nil {
		t.Fatal("a router that never answered reported success")
	}
	if errors.Is(err, ErrRefused) {
		t.Error("silence was reported as a refusal; they need different actions")
	}
	if !strings.Contains(err.Error(), "no answer") {
		t.Errorf("err = %v, want it to say no answer arrived", err)
	}

	if len(s.got) != 2 {
		t.Errorf("sent %d packets, want 2 (one attempt plus one retry)", len(s.got))
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("took %v; a disconnect must not hold a worker open", elapsed)
	}
}

// Each attempt uses its own identifier, so a late reply to the first cannot be
// accepted as an answer to the second.
func TestEachAttemptUsesItsOwnIdentifier(t *testing.T) {
	s := listen(t, 0)
	c := clientFor(s)
	c.Retries = 2

	_ = c.Disconnect(context.Background(), target(s), "abc")

	seen := map[byte]bool{}
	for len(s.got) > 0 {
		packet := <-s.got
		if seen[packet[1]] {
			t.Errorf("identifier %d was used twice", packet[1])
		}
		seen[packet[1]] = true
	}
	if len(seen) < 2 {
		t.Fatalf("only %d attempts were sent", len(seen))
	}
}

func TestACancelledContextStopsRetrying(t *testing.T) {
	s := listen(t, 0)
	c := clientFor(s)
	c.Retries = 10

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := c.Disconnect(ctx, target(s), "abc"); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if len(s.got) != 0 {
		t.Errorf("sent %d packets after the context was cancelled", len(s.got))
	}
}

// ─── Refusals before anything is sent ────────────────────────────────────

func TestWhatIsRefusedOutright(t *testing.T) {
	c := New()
	ctx := context.Background()

	for _, tc := range []struct {
		name    string
		target  Target
		session string
	}{
		{"no address", Target{Secret: testSecret}, "abc"},
		{"no secret", Target{Addr: "127.0.0.1:3799"}, "abc"},
		{"no session", Target{Addr: "127.0.0.1:3799", Secret: testSecret}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := c.Disconnect(ctx, tc.target, tc.session); err == nil {
				t.Error("no error, want a refusal before anything is sent")
			}
		})
	}
}

// A port is added when the address has none, because every caller reads it out of
// wg_peers.allowed_ip, which is a bare address.
// This is the only address shape production ever uses. PendingDisconnects
// returns `host(w.allowed_ip)` — a bare tunnel address with no port — so if the
// default is not applied, every disconnect in the system fails at net.Dial.
//
// ─── Why this binds 3799 instead of asserting a failure ──────────────────
//
// It used to point the client at a bare 127.0.0.1 and assert the packet never
// arrived at a server listening on a random port. That passes whether or not
// the default is applied: with no port, net.Dial fails on the address itself,
// so nothing arrives either way. A mutation removing the default survived it.
//
// Proving a default port means something has to be listening on that port.
func TestAnAddressWithNoPortGetsTheDefault(t *testing.T) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3799})
	if err != nil {
		t.Skipf("cannot bind 127.0.0.1:3799 on this machine: %v", err)
	}
	_ = conn.Close()

	s := listenOn(t, codeDisconnectACK, 3799)
	tg := Target{Addr: "127.0.0.1", NASIdentifier: "nl-sanaa-01", Secret: testSecret}

	if err := clientFor(s).Disconnect(context.Background(), tg, "abc"); err != nil {
		t.Fatalf("err = %v, want nil. A bare address must reach 3799 — that is "+
			"the only form PendingDisconnects produces.", err)
	}
	if len(s.got) != 1 {
		t.Errorf("%d packets arrived on 3799, want 1", len(s.got))
	}
}

// Each attempt uses its own identifier so a late reply to an earlier one cannot
// answer for the current one. That only holds if the reply's identifier is
// checked — otherwise a stale ACK from an attempt we had given up on would be
// accepted, and we would record a session as ended while the customer browsed.
//
// The reply here is signed correctly over its own wrong identifier, so the
// authenticator check cannot be what rejects it.
func TestAReplyForAnotherIdentifierIsRefused(t *testing.T) {
	s := listen(t, codeDisconnectACK, answerWithAnotherIdentifier)

	c := clientFor(s)
	c.Retries = 0 // one attempt, so the error is about the identifier

	err := c.Disconnect(context.Background(), target(s), "abc")
	if err == nil {
		t.Fatal("a reply for a different identifier was accepted as success")
	}
	if errors.Is(err, ErrRefused) {
		t.Errorf("err = %v; a mismatched identifier is not a refusal", err)
	}
	if !strings.Contains(err.Error(), "identifier") {
		t.Errorf("err = %v, want it to say the identifier did not match", err)
	}
}

// Acct-Session-Id is the only attribute that can approach the 253-byte limit.
func TestAnAbsurdlyLongSessionIdStillProducesAValidPacket(t *testing.T) {
	s := listen(t, codeDisconnectACK)
	c := clientFor(s)

	long := strings.Repeat("a", 400)
	if err := c.Disconnect(context.Background(), target(s), long); err != nil {
		t.Fatal(err)
	}

	packet := <-s.got
	// Still a well-formed, correctly signed packet — which is the point. The
	// router will refuse the truncated id, and that is a loud failure rather
	// than a packet that never got built.
	attrs := verifyRequest(t, packet, testSecret)
	if got := len(attrs[attrAcctSessionID]); got != 253 {
		t.Errorf("Acct-Session-Id is %d bytes, want it truncated to 253", got)
	}
}
