package domain

// This file exists because of one bug that is losing money today.
//
// RADIUS counts bytes in a 32-bit field. It wraps every 4 GiB. The number of
// times it wrapped arrives in a SEPARATE field called Gigawords (RFC 2869).
//
//	real bytes = gigawords × 4 GiB + octets
//
// Anything that reads only the octets field undercounts every session above
// 4 GiB. The 5 GB and 10 GB packages — the ones worth selling — are exactly
// the ones counted wrong.
//
// The same trap exists going the other way. Mikrotik-Total-Limit is also
// 32-bit, so a 5 GB quota cannot fit in it. It must be split across
// Mikrotik-Total-Limit and Mikrotik-Total-Limit-Gigawords.

// gigaword is 2^32 — one full turn of a 32-bit counter.
const gigaword int64 = 1 << 32

// CombineCounter rebuilds the real byte count from the two RADIUS fields.
//
// Use this for Acct-Input-Octets + Acct-Input-Gigawords, and again for the
// output pair. Never use the octets field on its own.
func CombineCounter(octets, gigawords uint32) int64 {
	return int64(gigawords)*gigaword + int64(octets)
}

// SplitCounter is the other direction: turn a real byte count into the pair
// of values MikroTik expects.
//
// Send BOTH. Sending only low, for anything above 4 GiB, gives the router a
// wrapped and much smaller quota, and the customer is cut off early.
func SplitCounter(bytes int64) (low uint32, gigawords uint32) {
	if bytes < 0 {
		return 0, 0
	}
	return uint32(bytes % gigaword), uint32(bytes / gigaword)
}

// SessionCounters is what one Accounting-Request tells us about a session.
//
// Fields are the raw RADIUS values. Use Bytes() rather than reading them.
type SessionCounters struct {
	InputOctets     uint32
	InputGigawords  uint32
	OutputOctets    uint32
	OutputGigawords uint32
	SessionSeconds  int64
}

// InputBytes is the real number of bytes received, both fields combined.
func (c SessionCounters) InputBytes() int64 {
	return CombineCounter(c.InputOctets, c.InputGigawords)
}

// OutputBytes is the real number of bytes sent, both fields combined.
func (c SessionCounters) OutputBytes() int64 {
	return CombineCounter(c.OutputOctets, c.OutputGigawords)
}

// TotalBytes is what the customer's quota is actually charged.
func (c SessionCounters) TotalBytes() int64 {
	return c.InputBytes() + c.OutputBytes()
}

// Delta is how much was used since the last accounting message.
type Delta struct {
	InputBytes  int64
	OutputBytes int64
	Seconds     int64

	// Restarted is true when the router's counters went backwards. That
	// means the session restarted — for example the router rebooted and
	// reused the session id. We charge the new absolute value, never a
	// negative number.
	Restarted bool
}

// TotalBytes is the amount to remove from the balance.
func (d Delta) TotalBytes() int64 { return d.InputBytes + d.OutputBytes }

// DeltaSince works out what to charge, given the last counters we saw and the
// ones that just arrived.
//
// Routers repeat accounting packets, lose them, and sometimes restart a
// session while reusing its id. All three must be safe:
//
//   - a repeated packet gives a delta of zero
//   - a lost packet is caught up by the next one, because counters are
//     absolute rather than incremental
//   - a restart is detected and charged from zero, never as a negative
func DeltaSince(prev, now SessionCounters) Delta {
	var d Delta

	if now.InputBytes() < prev.InputBytes() ||
		now.OutputBytes() < prev.OutputBytes() ||
		now.SessionSeconds < prev.SessionSeconds {
		// Counters went backwards. Treat what arrived as the whole
		// session so far.
		d.Restarted = true
		d.InputBytes = now.InputBytes()
		d.OutputBytes = now.OutputBytes()
		d.Seconds = now.SessionSeconds
		return d
	}

	d.InputBytes = now.InputBytes() - prev.InputBytes()
	d.OutputBytes = now.OutputBytes() - prev.OutputBytes()
	d.Seconds = now.SessionSeconds - prev.SessionSeconds
	return d
}
