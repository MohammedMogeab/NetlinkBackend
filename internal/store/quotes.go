package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/MohammedMogeab/NetlinkBackend/internal/billing"
)

// A price promised to one customer for a package he built himself.
//
// ─── Why the phone is never believed about a price ───────────────────────
//
// CustomPackageScreen shows a number while the real quote loads, computed on
// the phone from a rate hard-coded there. It is wrong — it says 350 a
// gigabyte, which is nothing anybody set — and it sits in JavaScript on a
// device we do not control. Everything below exists so that neither fact can
// reach an order: the phone sends what the customer WANTS, the server decides
// what it COSTS, and checkout reads that answer back from this table by id.

// CustomPackageID is the catalogue row every custom card points at.
//
// Fixed in migration 0033 rather than looked up by name, because a name is
// something an admin can edit and this is a key.
var CustomPackageID = uuid.MustParse("11111111-1111-4111-8111-111111111111")

// QuoteLifetime is how long a promised price stands.
//
// Short because the standard rate behind it moves, and a quote is a promise
// made at one. Long enough to choose a payment method and type a code, which
// is all that happens between the quote and the order.
const QuoteLifetime = 15 * time.Minute

// Quote is a price promised for a package somebody specified.
type Quote struct {
	ID     uuid.UUID
	UserID uuid.UUID

	DataBytes       int64
	ValiditySeconds int64
	Quantity        int

	DesiredCode string

	UnitPriceMinor int64
	TotalMinor     int64
	Currency       string

	// CostMinor is what the promise costs us at the standard rate in force
	// when it was made. nil when weighting is off and there is no such rate.
	CostMinor *int64

	UploadBps   int64
	DownloadBps int64

	CreatedAt time.Time
	ExpiresAt time.Time
}

// QuoteRequest is what a customer asked for.
type QuoteRequest struct {
	UserID uuid.UUID

	// DataBytes is a real byte count, already converted from whatever the app
	// called it. The conversion lives in the handler, next to the field name
	// it is converting, rather than here where the unit would be ambiguous
	// again.
	DataBytes       int64
	ValiditySeconds int64
	Quantity        int
	DesiredCode     string
}

// CreateQuote prices what a customer asked for and records the promise.
func (p *Postgres) CreateQuote(ctx context.Context, in QuoteRequest) (Quote, error) {
	if in.UserID == uuid.Nil {
		return Quote{}, invalid("a quote belongs to somebody")
	}
	if in.Quantity < 1 {
		in.Quantity = 1
	}
	if in.Quantity > 500 {
		return Quote{}, invalid(
			"%d cards is more than one quote may cover", in.Quantity)
	}
	if in.ValiditySeconds <= 0 || in.ValiditySeconds%86400 != 0 {
		return Quote{}, invalid("a card lasts a whole number of days")
	}

	pricing, err := p.Admin().CustomPricing(ctx)
	if err != nil {
		return Quote{}, err
	}

	days := int(in.ValiditySeconds / 86400)

	// Priced by the same function the admin screen prices its example table
	// with. A second implementation here is exactly how the price a customer
	// is shown and the price an admin was shown begin to disagree.
	unit, err := pricing.Quote(in.DataBytes, days)
	if err != nil {
		return Quote{}, err
	}

	q := Quote{
		ID:              uuid.New(),
		UserID:          in.UserID,
		DataBytes:       in.DataBytes,
		ValiditySeconds: in.ValiditySeconds,
		Quantity:        in.Quantity,
		DesiredCode:     in.DesiredCode,
		UnitPriceMinor:  unit,
		TotalMinor:      unit * int64(in.Quantity),
		Currency:        pricing.Currency,
		ExpiresAt:       time.Now().Add(QuoteLifetime),
	}

	// What the promise costs us, at the rate in force right now. Stored so a
	// quote honoured after a rate change can be told apart from one priced
	// under the new rate, which is the only way the margin on a late order is
	// explainable afterwards.
	if policy, err := p.Admin().Policy(ctx); err == nil && policy.Enabled() {
		c := billing.Amount(in.DataBytes, *policy.StandardMinorPerGB) *
			int64(q.Quantity)
		q.CostMinor = &c
	}

	// The speeds come from the custom package row, so that what a customer is
	// quoted and what his card actually runs at are one number read once.
	const speeds = `SELECT upload_bps, download_bps FROM packages WHERE id = $1`
	if err := p.db.QueryRow(ctx, speeds, CustomPackageID).
		Scan(&q.UploadBps, &q.DownloadBps); err != nil {
		return Quote{}, fmt.Errorf("read custom package speeds: %w", err)
	}

	const ins = `
		INSERT INTO package_quotes
		    (id, user_id, data_bytes, validity_seconds, quantity,
		     desired_code, unit_price_minor, total_minor, currency,
		     cost_minor, upload_bps, download_bps, expires_at)
		VALUES ($1, $2, $3, $4, $5,
		        NULLIF($6, ''), $7, $8, $9,
		        $10, $11, $12, $13)
		RETURNING created_at`
	if err := p.db.QueryRow(ctx, ins,
		q.ID, q.UserID, q.DataBytes, q.ValiditySeconds, q.Quantity,
		q.DesiredCode, q.UnitPriceMinor, q.TotalMinor, q.Currency,
		q.CostMinor, q.UploadBps, q.DownloadBps, q.ExpiresAt,
	).Scan(&q.CreatedAt); err != nil {
		return Quote{}, fmt.Errorf("record quote: %w", err)
	}
	return q, nil
}

// ErrQuoteGone is returned when a quote cannot be spent any more.
var ErrQuoteGone = errors.New("quote is no longer good")

// QuoteFor reads back a quote this customer may still spend.
//
// ─── Why the owner is checked in the query ───────────────────────────────
//
// Because a quote id is the only thing standing between one customer and
// another customer's price. Checked in the handler it would be one forgotten
// `if` away from leaking; checked here there is no version of this function
// that returns somebody else's promise.
func (p *Postgres) QuoteFor(ctx context.Context, id, userID uuid.UUID) (Quote, error) {
	const q = `
		SELECT id, user_id, data_bytes, validity_seconds, quantity,
		       COALESCE(desired_code, ''), unit_price_minor, total_minor,
		       currency, cost_minor, upload_bps, download_bps,
		       created_at, expires_at,
		       consumed_by_order_id IS NOT NULL
		  FROM package_quotes
		 WHERE id = $1 AND user_id = $2`

	var out Quote
	var spent bool
	switch err := p.db.QueryRow(ctx, q, id, userID).Scan(
		&out.ID, &out.UserID, &out.DataBytes, &out.ValiditySeconds,
		&out.Quantity, &out.DesiredCode, &out.UnitPriceMinor, &out.TotalMinor,
		&out.Currency, &out.CostMinor, &out.UploadBps, &out.DownloadBps,
		&out.CreatedAt, &out.ExpiresAt, &spent,
	); {
	case errors.Is(err, pgx.ErrNoRows):
		// Deliberately the same answer for "no such quote" and "not yours".
		// Telling those two apart tells a stranger which ids exist.
		return Quote{}, fmt.Errorf("%w: no such quote", ErrQuoteGone)
	case err != nil:
		return Quote{}, err
	}

	if spent {
		return Quote{}, fmt.Errorf("%w: it has already been used", ErrQuoteGone)
	}
	if time.Now().After(out.ExpiresAt) {
		return Quote{}, fmt.Errorf("%w: it expired, ask for a new price",
			ErrQuoteGone)
	}
	return out, nil
}

// spendQuote marks a quote as bought, inside the caller's transaction.
//
// The WHERE clause is the lock. Two orders racing the same quote both see an
// unconsumed row when they read it; only one of them updates a row here, and
// the loser is told the quote is gone rather than issuing a second card at a
// price that was promised once.
func spendQuote(ctx context.Context, tx pgx.Tx, quoteID, orderID uuid.UUID) error {
	const upd = `
		UPDATE package_quotes
		   SET consumed_by_order_id = $2, consumed_at = now()
		 WHERE id = $1
		   AND consumed_by_order_id IS NULL
		   AND expires_at > now()`

	tag, err := tx.Exec(ctx, upd, quoteID, orderID)
	if err != nil {
		return fmt.Errorf("spend quote: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: it was used or expired while you were paying",
			ErrQuoteGone)
	}
	return nil
}
