package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The rest of what the phone app reads: what it is connected to right now,
// what it has ordered, and the support screens.
//
// Same rule as me.go — the user id comes from the token, every query is scoped
// by it, and no handler takes "whose?" as a parameter.

// ─── The Connect tab ─────────────────────────────────────────────────────

// LiveSession is the one session a card may have open, as the Connect screen
// shows it.
//
// Architecture §31 allows exactly one session per card, which is why this is a
// single row and not a list — and why a second one appearing would be a bug
// worth seeing rather than a list to render.
type LiveSession struct {
	SessionID   string
	CardID      uuid.UUID
	NetworkName string
	RouterID    uuid.UUID
	StartedAt   time.Time
	InBytes     int64
	OutBytes    int64
	Seconds     int64
	FramedIP    string
	UploadBps   int64
	DownloadBps int64

	// CostWeightBps is how much balance one byte here spends, in basis
	// points. 10000 is 1.0 and means nothing unusual is happening.
	//
	// The app needs it to tell the customer, BEFORE they use the connection,
	// that their balance goes faster in this coverage. A weighting somebody
	// discovers afterwards is indistinguishable from being cheated.
	CostWeightBps int

	// DataRemaining is what is left on the card, at the standard rate.
	// nil for an unlimited card — there is nothing to count down.
	DataRemaining *int64
}

// LiveSessionFor returns what this customer is connected to, or ErrNoSuchRow
// when they are not connected to anything.
//
// ─── The zombie session this must not show ───────────────────────────────
//
// `ended_at IS NULL` is doing more work than it looks. The reaper closes a
// session three minutes after the last accounting packet by setting ended_at
// = last_seen_at. If the router then re-announces the same acct_session_id,
// OpenSession's ON CONFLICT only bumps last_seen_at and never clears ended_at
// — so the row stays closed for ever while traffic keeps arriving on it.
//
// Filtering on ended_at is therefore correct for "is a session live", and it
// is also why a customer whose router has done that sees "not connected"
// while browsing. That is a known bug in session reopening, not in this
// query, and it is recorded here so the next person does not decide this
// filter is the thing to loosen.
func (m *Me) LiveSessionFor(ctx context.Context, userID uuid.UUID) (LiveSession, error) {
	const q = `
		SELECT s.acct_session_id, s.card_id,
		       COALESCE(si.name, o.legal_name, ''),
		       s.router_id, s.started_at,
		       s.input_bytes, s.output_bytes, s.duration_seconds,
		       COALESCE(host(s.framed_ip), ''),
		       COALESCE(b.upload_bps, 0), COALESCE(b.download_bps, 0),
		       COALESCE(o.cost_weight_bps, 10000),
		       CASE WHEN b.data_entitled IS NULL THEN NULL
		            ELSE GREATEST(b.data_entitled - b.data_used, 0) END
		FROM sessions s
		JOIN cards c         ON c.id = s.card_id
		LEFT JOIN card_balances b ON b.card_id = c.id
		LEFT JOIN routers r  ON r.id = s.router_id
		LEFT JOIN sites si   ON si.id = r.site_id
		LEFT JOIN operators o ON o.id = s.operator_id
		WHERE c.owner_user_id = $1
		  AND s.ended_at IS NULL
		ORDER BY s.started_at DESC
		LIMIT 1`

	var ls LiveSession
	err := m.p.db.QueryRow(ctx, q, userID).Scan(
		&ls.SessionID, &ls.CardID, &ls.NetworkName, &ls.RouterID, &ls.StartedAt,
		&ls.InBytes, &ls.OutBytes, &ls.Seconds, &ls.FramedIP,
		&ls.UploadBps, &ls.DownloadBps, &ls.CostWeightBps, &ls.DataRemaining)

	if errors.Is(err, pgx.ErrNoRows) {
		return LiveSession{}, ErrNoSuchRow
	}
	return ls, err
}

// ─── Orders ──────────────────────────────────────────────────────────────

// OrderSummary is one row of the order list.
type OrderSummary struct {
	ID          uuid.UUID
	Status      string
	PackageID   *uuid.UUID
	PackageName string
	Quantity    int
	UnitMinor   int64
	TotalMinor  int64
	Currency    string
	Method      string
	IsTopUp     bool
	CardID      *uuid.UUID
	FailureCode string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

const orderListColumns = `
	o.id, o.status, o.package_id,
	COALESCE(pk.name ->> $2, pk.name ->> 'en', pk.name ->> 'ar', '') AS package_name,
	o.quantity, o.unit_price_minor, o.total_minor, o.currency,
	o.payment_method, o.is_top_up, c.id, COALESCE(o.failure_code, ''),
	o.created_at, o.updated_at`

const orderListFrom = `
	FROM orders o
	LEFT JOIN packages pk
	       ON pk.id = COALESCE(o.package_id,
	                           '11111111-1111-4111-8111-111111111111'::uuid)
	LEFT JOIN cards c ON c.issued_by_order_id = o.id`

func scanOrderSummary(row pgx.Row) (OrderSummary, error) {
	var s OrderSummary
	err := row.Scan(&s.ID, &s.Status, &s.PackageID, &s.PackageName, &s.Quantity,
		&s.UnitMinor, &s.TotalMinor, &s.Currency, &s.Method, &s.IsTopUp,
		&s.CardID, &s.FailureCode, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return OrderSummary{}, ErrNoSuchRow
	}
	return s, err
}

// Orders lists this customer's orders, newest first. Same keyset paging as
// Transactions, for the same reason.
func (m *Me) Orders(ctx context.Context, userID uuid.UUID, locale, status,
	cursor string, limit int) ([]OrderSummary, string, error) {

	limit = clampPageSize(limit)

	after, afterID, err := decodeCursor(cursor)
	if err != nil {
		return nil, "", err
	}

	q := `SELECT ` + orderListColumns + orderListFrom + `
		WHERE o.user_id = $1
		  AND ($3::text IS NULL OR o.status = $3)
		  AND ($4::timestamptz IS NULL OR (o.created_at, o.id) < ($4, $5))
		ORDER BY o.created_at DESC, o.id DESC
		LIMIT $6`

	var (
		st  *string
		cur *time.Time
		cid *uuid.UUID
	)
	if status != "" {
		st = &status
	}
	if !after.IsZero() {
		cur, cid = &after, &afterID
	}

	rows, err := m.p.db.Query(ctx, q, userID, localeKey(locale), st, cur, cid, limit+1)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	out := []OrderSummary{}
	for rows.Next() {
		s, err := scanOrderSummary(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	next := ""
	if len(out) > limit {
		last := out[limit-1]
		out = out[:limit]
		next = encodeCursor(last.CreatedAt, last.ID)
	}
	return out, next, nil
}

func (m *Me) Order(ctx context.Context, userID, id uuid.UUID, locale string) (OrderSummary, error) {
	q := `SELECT ` + orderListColumns + orderListFrom + `
	      WHERE o.user_id = $1 AND o.id = $3`
	return scanOrderSummary(m.p.db.QueryRow(ctx, q, userID, localeKey(locale), id))
}

// ErrOrderNotCancellable is an order that has gone too far to stop.
var ErrOrderNotCancellable = errors.New("order cannot be cancelled now")

// CancelOrder stops an order the customer has not paid for.
//
// Only from pending or awaitingPayment, and that list is the whole safety of
// this method. An order that reached 'paid' has money against it, and one
// that reached 'fulfilled' has issued a card someone may already be using —
// cancelling either from a phone would be a refund decision made by a tap.
// Those go to support, which is why the app's cancel button only appears on
// the payment screen.
//
// The status is checked inside the UPDATE rather than read first. Two taps
// arriving together would both read 'pending'; only one finds a row to change.
func (m *Me) CancelOrder(ctx context.Context, userID, id uuid.UUID) error {
	const q = `
		UPDATE orders
		   SET status = 'cancelled', updated_at = now()
		 WHERE id = $2 AND user_id = $1
		   AND status IN ('pending', 'awaitingPayment')`

	tag, err := m.p.db.Exec(ctx, q, userID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return nil
	}

	// Nothing changed. Either it is not theirs, or it has moved on. Tell
	// those apart, because the app shows a different thing for each: "that
	// is not here" versus "too late, it is already paid".
	var exists bool
	if err := m.p.db.QueryRow(ctx,
		`SELECT true FROM orders WHERE id = $2 AND user_id = $1`,
		userID, id).Scan(&exists); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoSuchRow
		}
		return err
	}
	return ErrOrderNotCancellable
}

// ─── Support ─────────────────────────────────────────────────────────────

type Ticket struct {
	ID        uuid.UUID
	Reference string
	Status    string
	Subject   string
	Category  string
	CreatedAt time.Time
}

type NewTicket struct {
	UserID   uuid.UUID
	Subject  string
	Body     string
	Category string
	OrderID  *uuid.UUID
	CardID   *uuid.UUID

	// Screenshot is a JPEG the API re-encoded, never what was uploaded.
	// Nil when the customer attached nothing, which is most of the time.
	Screenshot []byte
}

// CreateTicket records a support request and returns the reference to show.
//
// The reference is what the customer reads out on the phone, so it is short
// and from a sequence rather than a uuid. Nobody has ever successfully read a
// uuid aloud.
func (m *Me) CreateTicket(ctx context.Context, t NewTicket) (Ticket, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Ticket{}, err
	}

	const q = `
		INSERT INTO support_tickets
			(id, user_id, subject, body, category, order_id, card_id,
			 screenshot, screenshot_content_type)
		VALUES ($1, $2, $3, $4, $5, $6, $7,
		        $8, CASE WHEN $8::bytea IS NULL THEN NULL ELSE 'image/jpeg' END)
		RETURNING id, reference, status, subject, category, created_at`

	// nil rather than an empty slice, so the column is NULL and the paired
	// CHECK holds. An empty []byte would be a zero-length bytea, which the
	// size constraint refuses — correctly, since that is not a screenshot.
	var shot []byte
	if len(t.Screenshot) > 0 {
		shot = t.Screenshot
	}

	var out Ticket
	err = m.p.db.QueryRow(ctx, q, id, t.UserID, t.Subject, t.Body, t.Category,
		t.OrderID, t.CardID, shot).Scan(&out.ID, &out.Reference, &out.Status,
		&out.Subject, &out.Category, &out.CreatedAt)

	return out, err
}

func (m *Me) Tickets(ctx context.Context, userID uuid.UUID) ([]Ticket, error) {
	const q = `
		SELECT id, reference, status, subject, category, created_at
		FROM support_tickets
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT 50`

	rows, err := m.p.db.Query(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Ticket{}
	for rows.Next() {
		var t Ticket
		if err := rows.Scan(&t.ID, &t.Reference, &t.Status, &t.Subject,
			&t.Category, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
