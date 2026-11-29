package store_test

import (
	"context"
	"testing"
	"time"
)

// The custom package is one shared row, so a custom card's days are its own.
//
// ─── What this protects ──────────────────────────────────────────────────
//
// Every custom card points at a single placeholder package whose
// validity_seconds is one fixed value — 86400, one day. What the customer
// actually bought and paid for is on the card, in card_entitlements.
//
// The login query fell straight through to the package, and this is the value
// ActivateCard turns into expires_at a moment later. So it did not merely
// display a wrong number, it wrote one: a card sold as 25 GB for 7 days, for
// 6,986 rials, activated with one day on it and the other six gone. 7.4 MB of
// 25 GB had been used when it was found, with hours left.
const customPackage = "11111111-1111-4111-8111-111111111111"

func TestACustomCardActivatesWithTheDaysItWasBought(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	const week = int64(7 * 24 * 3600)
	lookup := []byte("custom-lookup-1b")
	card := id()

	// Unused: no activated_at and no expires_at, which is the only state in
	// which this value is read — and the state in which it is written.
	exec(t, f.pool, `INSERT INTO cards
	                 (id, code_mac, code_lookup, realm, status, package_id)
	                 VALUES ($1, $2, $3, 'nl', 'unused', $4::uuid)`,
		card, []byte("custom-mac"), lookup, customPackage)

	exec(t, f.pool, `INSERT INTO card_balances
	                 (card_id, data_entitled, data_used, upload_bps, download_bps)
	                 VALUES ($1, $2, 0, 2000000, 4000000)`,
		card, int64(25)*1000*1000*1000)

	exec(t, f.pool, `INSERT INTO card_entitlements
	                 (id, card_id, data_bytes, validity_seconds, note)
	                 VALUES ($1, $2, $3, $4, 'custom quote')`,
		id(), card, int64(25)*1000*1000*1000, week)

	rec, err := f.pg.CardByLookup(ctx, lookup)
	if err != nil {
		t.Fatal(err)
	}

	if rec.Balance.ValiditySeconds != week {
		t.Errorf("validity = %d seconds (%.0f days), want %d (7 days) — "+
			"this is what ActivateCard is about to write as the expiry, so "+
			"%d means six of the seven days paid for are gone",
			rec.Balance.ValiditySeconds,
			float64(rec.Balance.ValiditySeconds)/86400,
			week, rec.Balance.ValiditySeconds)
	}
}

// An ordinary card still takes its validity from its package.
//
// Most cards have no per-card validity at all, so the package has to stay as
// the fallback. A fix that read only the entitlement would give every normal
// card a validity of zero.
func TestAnOrdinaryCardStillTakesValidityFromItsPackage(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	lookup := []byte("plain-lookup-16b")
	card := id()

	exec(t, f.pool, `INSERT INTO cards
	                 (id, code_mac, code_lookup, realm, status, package_id)
	                 VALUES ($1, $2, $3, 'nl', 'unused', $4)`,
		card, []byte("plain-mac"), lookup, f.pkg)

	exec(t, f.pool, `INSERT INTO card_balances
	                 (card_id, data_entitled, data_used, upload_bps, download_bps)
	                 VALUES ($1, $2, 0, 2000000, 4000000)`,
		card, int64(5)<<30)

	rec, err := f.pg.CardByLookup(ctx, lookup)
	if err != nil {
		t.Fatal(err)
	}

	// The seeded package is 7 days.
	if rec.Balance.ValiditySeconds != 7*24*3600 {
		t.Errorf("validity = %d, want %d from the package",
			rec.Balance.ValiditySeconds, 7*24*3600)
	}
}

// An activated card answers from its own dates, whatever else exists.
//
// Once a card is running, the clock already started. Neither the entitlement
// nor the package may move it, or a package edit would retroactively change
// what a customer already holds.
func TestAnActivatedCardIgnoresBothEntitlementAndPackage(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	lookup := []byte("running-lookup16")
	card := id()
	activated := time.Now().Add(-48 * time.Hour)

	exec(t, f.pool, `INSERT INTO cards
	                 (id, code_mac, code_lookup, realm, status, package_id,
	                  activated_at, expires_at)
	                 VALUES ($1, $2, $3, 'nl', 'active', $4::uuid, $5,
	                         $5::timestamptz + interval '3 days')`,
		card, []byte("running-mac"), lookup, customPackage, activated)

	exec(t, f.pool, `INSERT INTO card_balances
	                 (card_id, data_entitled, data_used, upload_bps, download_bps)
	                 VALUES ($1, $2, 0, 2000000, 4000000)`,
		card, int64(1)<<30)

	// Says 30 days. Must not be read: the card has been running for two.
	exec(t, f.pool, `INSERT INTO card_entitlements
	                 (id, card_id, validity_seconds) VALUES ($1, $2, $3)`,
		id(), card, int64(30*24*3600))

	rec, err := f.pg.CardByLookup(ctx, lookup)
	if err != nil {
		t.Fatal(err)
	}

	if want := int64(3 * 24 * 3600); rec.Balance.ValiditySeconds != want {
		t.Errorf("validity = %d, want %d — an activated card's own dates "+
			"decide, or editing a package would change cards already sold",
			rec.Balance.ValiditySeconds, want)
	}
}

// A top-up must not shorten a card, and must not duplicate it either.
//
// card_entitlements is one row per grant. A plain join would return two rows
// to a QueryRow, making the validity depend on which the planner handed back
// first; LIMIT 1 over the earliest makes the purchase decide.
func TestATopUpDoesNotChangeTheValidityTheCardWasSoldWith(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	const week = int64(7 * 24 * 3600)
	lookup := []byte("topped-up-lookup")
	card := id()

	exec(t, f.pool, `INSERT INTO cards
	                 (id, code_mac, code_lookup, realm, status, package_id)
	                 VALUES ($1, $2, $3, 'nl', 'unused', $4::uuid)`,
		card, []byte("topup-mac"), lookup, customPackage)

	exec(t, f.pool, `INSERT INTO card_balances
	                 (card_id, data_entitled, data_used, upload_bps, download_bps)
	                 VALUES ($1, $2, 0, 2000000, 4000000)`,
		card, int64(30)*1000*1000*1000)

	grant := func(at time.Time, validity int64) {
		exec(t, f.pool, `INSERT INTO card_entitlements
		                 (id, card_id, granted_at, data_bytes, validity_seconds)
		                 VALUES ($1, $2, $3, $4, $5)`,
			id(), card, at, int64(5)*1000*1000*1000, validity)
	}

	now := time.Now()
	grant(now.Add(-time.Hour), week) // the purchase: 7 days
	grant(now, int64(1*24*3600))     // a later top-up claiming 1 day

	rec, err := f.pg.CardByLookup(ctx, lookup)
	if err != nil {
		t.Fatal(err)
	}

	if rec.Balance.ValiditySeconds != week {
		t.Errorf("validity = %d, want %d — a top-up adding data must not "+
			"shorten a card that was sold with seven days",
			rec.Balance.ValiditySeconds, week)
	}
}
