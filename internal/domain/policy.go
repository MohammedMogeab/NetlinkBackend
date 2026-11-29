package domain

import "time"

// Evaluate answers one question: may this card connect right now?
//
// This is the decision engine from the architecture report §45, written as a
// pure function so every rule can be tested. Same input, same answer, always.
// No database, no clock of its own, no network.
//
// The order of the checks matters. Cheapest and most certain first, so that a
// disabled card is never told "no data left".
func Evaluate(in Input) Decision {
	// 1. Does the code exist at all?
	if !in.CardFound {
		return reject(ReasonUnknownCode)
	}

	c := in.Card

	// 2. Card states that are a flat no.
	switch c.Status {
	case CardDisabled:
		return reject(ReasonCardDisabled)
	case CardReplaced:
		// The customer topped up. The balance moved to a new code.
		// This one must not work any more.
		return reject(ReasonCardReplaced)
	case CardExpired:
		return reject(ReasonCardExpired)
	}

	// There is deliberately no check here on whether the package is still on
	// sale.
	//
	// There used to be, and it contradicted the function that sets the flag.
	// RetirePackage's own comment says it "takes a package off sale... Cards
	// already sold reference it for their speed limits and validity, and a
	// card whose package vanished is a card that cannot be authenticated" —
	// the author was protecting cards already sold. This check cancelled
	// them: one click in the dashboard and every customer who had paid for
	// that package stopped working, instantly, with no warning and no refund.
	//
	// Retiring means stop selling. A customer who paid keeps what he bought
	// until his card expires on its own terms. Abuse is handled a card at a
	// time, by CardDisabled above, which is the right granularity for it:
	// cancelling everybody because one person cheated is not a policy
	// anybody would choose out loud.
	//
	// This also removes the special case for the custom package, which was
	// is_active false on purpose so one shared row would stay out of the
	// catalogue, and was therefore rejected here on every login.

	// 4. Validity — wall-clock life, counted from first login.
	//
	// A card that has never been used has not started its clock, so it
	// cannot have run out. This is why an unused voucher loses no days.
	if c.ExpiresAt != nil && !in.Now.Before(*c.ExpiresAt) {
		return expire(ReasonValidityOver, ExpiredByValidity)
	}

	// 5. Data.
	dataLeft, dataLimited := in.Balance.DataRemaining()
	if dataLimited && dataLeft <= 0 {
		return expire(ReasonNoData, ExpiredByData)
	}

	// 6. Cumulative connected time. Not the same as validity.
	timeLeft, timeLimited := in.Balance.TimeRemaining()
	if timeLimited && timeLeft <= 0 {
		return expire(ReasonNoTime, ExpiredByTime)
	}

	// 7. Is another router already using this card?
	//
	// An expired lease does not count. That is what releases a card left
	// behind by a router that lost power.
	if in.Lease.HeldByAnother(in.RouterID, in.Now) {
		return reject(ReasonInUseElsewhere)
	}

	// Allowed. Now work out what to tell the router.
	d := Decision{
		Allow:       true,
		Activate:    c.Status == CardUnused,
		UploadBps:   in.Balance.UploadBps,
		DownloadBps: in.Balance.DownloadBps,
	}

	// Mikrotik-Total-Limit. Left nil for an unlimited package, so the
	// attribute is not sent at all — sending zero would cut the customer
	// off immediately.
	if dataLimited {
		v := dataLeft
		d.DataLimit = &v
	}

	d.SessionTimeout = sessionTimeout(in, timeLeft, timeLimited)
	d.IdleTimeout = time.Duration(in.Balance.IdleTimeoutSeconds) * time.Second
	return d
}

// sessionTimeout is the smallest of everything that could end the session.
//
// The router must come back to us before any limit is passed, so that we get
// the chance to say no.
//
// The starting point is the package's own setting, because the right value
// depends on what the router can enforce by itself. A package with a data
// limit gives the router Mikrotik-Total-Limit to enforce, so a long timeout
// costs nothing. An unlimited package gives it nothing, so this is the only
// control left and should be short.
func sessionTimeout(in Input, timeLeft int64, timeLimited bool) time.Duration {
	best := time.Duration(in.Balance.SessionTimeoutSeconds) * time.Second

	// No setting on the package: fall back to the server default.
	if best <= 0 {
		best = in.MaxSession
	}
	if best <= 0 {
		best = 24 * time.Hour
	}

	// A badly configured package must not let a router stay away for a week.
	if in.MaxSession > 0 && best > in.MaxSession {
		best = in.MaxSession
	}

	if timeLimited {
		if d := time.Duration(timeLeft) * time.Second; d < best {
			best = d
		}
	}

	// Validity, for a card that has already been activated.
	if in.Card.ExpiresAt != nil {
		if d := in.Card.ExpiresAt.Sub(in.Now); d > 0 && d < best {
			best = d
		}
	}

	// An unused card is about to be activated, so its validity starts now.
	if in.Card.Status == CardUnused && in.Balance.ValiditySeconds > 0 {
		if d := time.Duration(in.Balance.ValiditySeconds) * time.Second; d < best {
			best = d
		}
	}

	if best < time.Second {
		best = time.Second
	}
	return best
}

func reject(r RejectReason) Decision {
	return Decision{Allow: false, Reason: r}
}

// expire rejects and also tells the caller to move the card to expired.
func expire(r RejectReason, why ExpireReason) Decision {
	return Decision{
		Allow:        false,
		Reason:       r,
		Expire:       true,
		ExpireReason: why,
	}
}
