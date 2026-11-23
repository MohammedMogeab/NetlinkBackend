package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
)

// The other side of the help button.
//
// Customers have been able to file tickets since migration 0023 and nobody
// could read them. A ticket landed with a reference the customer could quote
// down the phone, and the only way to find it again was a database shell —
// which means the help button has been collecting complaints into a hole.
//
// That is worse than having no help button, because the customer believes
// somebody is reading.
//
// ─── What this is not ────────────────────────────────────────────────────
//
// Not a messaging system. ApiTicket in the app's contract is four fields —
// id, reference, status, createdAt — so the customer never sees a reply in
// the app, and support answers over the channels in ApiSupportChannel: phone,
// WhatsApp, email. Building a thread the customer cannot read would be
// building it for ourselves.
//
// So the team side is: find it, read it, say where it got to. An internal note
// is for the next agent, not for the customer, and says so.

// TicketSummary is one row of the queue.
type TicketSummary struct {
	ID        uuid.UUID
	Reference string
	Subject   string
	Category  string
	Status    string

	// Who asked. Support's first action is almost always to call them back,
	// so the number is on the list and not one click away.
	UserID   uuid.UUID
	FullName string
	Phone    string
	UserRole string

	HasOrder bool
	HasCard  bool

	CreatedAt time.Time
	UpdatedAt time.Time
}

// TicketDetail is one ticket, opened.
type TicketDetail struct {
	TicketSummary

	Body string

	// What they were doing when it went wrong, if the app attached it. The
	// reason these are ON DELETE SET NULL rather than CASCADE: a complaint
	// about an order has to outlive the order.
	OrderID *uuid.UUID
	CardID  *uuid.UUID

	// OrderStatus and CardStatus are read along with the ids, so an agent
	// opening a ticket about a failed purchase can see what became of it
	// without going to look.
	OrderStatus string
	CardStatus  string

	// InternalNote is for the next agent. Never shown to the customer —
	// nothing in the app's contract can carry it, which is the only guarantee
	// that matters here.
	InternalNote string

	// Screenshot is a JPEG the API re-encoded from what the customer sent.
	// Read only on the detail, never in the queue listing: a few hundred
	// kilobytes per row would make the list of open tickets the heaviest
	// query in the dashboard, for a picture nobody has asked to see yet.
	Screenshot []byte
}

// Tickets lists the support queue, oldest first.
//
// ─── Why oldest first ────────────────────────────────────────────────────
//
// The opposite of every other list in this codebase, which are newest first
// because they are somebody's own history. A queue is not a history: newest
// first means the oldest complaint is on the last page and is never answered,
// and the customer who has waited longest waits longest.
func (a *Admin) Tickets(ctx context.Context, status, category, search,
	cursor string, limit int) ([]TicketSummary, string, error) {

	limit = clampPageSize(limit)

	after, afterID, err := decodeCursor(cursor)
	if err != nil {
		return nil, "", err
	}
	cur, cid := cursorArgs(after, afterID)

	const q = `
		SELECT t.id, t.reference, t.subject, t.category, t.status,
		       t.user_id, u.full_name, u.phone_e164, u.role,
		       t.order_id IS NOT NULL, t.card_id IS NOT NULL,
		       t.created_at, t.updated_at
		FROM support_tickets t
		JOIN users u ON u.id = t.user_id
		WHERE ($1::text = '' OR t.status = $1)
		  AND ($2::text = '' OR t.category = $2)
		  AND ($3::text = '' OR t.reference ILIKE '%' || $3 || '%'
		       OR t.subject ILIKE '%' || $3 || '%'
		       OR u.phone_e164 ILIKE '%' || $3 || '%')
		  AND ($4::timestamptz IS NULL OR (t.created_at, t.id) > ($4, $5))
		ORDER BY t.created_at, t.id
		LIMIT $6`

	rows, err := a.p.db.Query(ctx, q, status, category, search, cur, cid, limit+1)
	if err != nil {
		return nil, "", fmt.Errorf("read the support queue: %w", err)
	}
	defer rows.Close()

	out := []TicketSummary{}
	for rows.Next() {
		var t TicketSummary
		if err := rows.Scan(&t.ID, &t.Reference, &t.Subject, &t.Category,
			&t.Status, &t.UserID, &t.FullName, &t.Phone, &t.UserRole,
			&t.HasOrder, &t.HasCard, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, "", err
		}
		out = append(out, t)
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

// Ticket opens one.
//
// No ownership check, unlike every customer-facing read in this codebase.
// That is the point of the route: a staff member is reading somebody else's
// complaint, which is their job. The protection is the role and the audience
// on the route, plus the fact that every status change below is recorded.
func (a *Admin) Ticket(ctx context.Context, id uuid.UUID) (TicketDetail, error) {
	const q = `
		SELECT t.id, t.reference, t.subject, t.category, t.status,
		       t.user_id, u.full_name, u.phone_e164, u.role,
		       t.order_id IS NOT NULL, t.card_id IS NOT NULL,
		       t.created_at, t.updated_at,
		       t.body, t.order_id, t.card_id,
		       COALESCE(o.status, ''), COALESCE(c.status, ''),
		       COALESCE(t.internal_note, ''), t.screenshot
		FROM support_tickets t
		JOIN users u          ON u.id = t.user_id
		LEFT JOIN orders o    ON o.id = t.order_id
		LEFT JOIN cards c     ON c.id = t.card_id
		WHERE t.id = $1`

	var d TicketDetail
	err := a.p.db.QueryRow(ctx, q, id).Scan(
		&d.ID, &d.Reference, &d.Subject, &d.Category, &d.Status,
		&d.UserID, &d.FullName, &d.Phone, &d.UserRole,
		&d.HasOrder, &d.HasCard, &d.CreatedAt, &d.UpdatedAt,
		&d.Body, &d.OrderID, &d.CardID,
		&d.OrderStatus, &d.CardStatus, &d.InternalNote, &d.Screenshot)

	if errors.Is(err, pgx.ErrNoRows) {
		return TicketDetail{}, ErrNoSuchRow
	}
	if err != nil {
		return TicketDetail{}, fmt.Errorf("read the ticket: %w", err)
	}
	return d, nil
}

// TicketCounts is the queue at a glance.
type TicketCounts struct {
	Open     int
	Pending  int
	Resolved int

	// OldestOpenAt is when the longest-waiting open ticket arrived. Zero when
	// there are none.
	//
	// The number that actually says whether support is keeping up. A count of
	// open tickets can sit at five for ever with the same five, and look fine.
	OldestOpenAt time.Time
}

// TicketQueueCounts is the badge on the dashboard.
func (a *Admin) TicketQueueCounts(ctx context.Context) (TicketCounts, error) {
	const q = `
		SELECT
			count(*) FILTER (WHERE status = 'open')::int,
			count(*) FILTER (WHERE status = 'pending')::int,
			count(*) FILTER (WHERE status = 'resolved')::int,
			COALESCE(min(created_at) FILTER (WHERE status = 'open'),
			         'epoch'::timestamptz)
		FROM support_tickets`

	var c TicketCounts
	if err := a.p.db.QueryRow(ctx, q).Scan(
		&c.Open, &c.Pending, &c.Resolved, &c.OldestOpenAt); err != nil {
		return TicketCounts{}, fmt.Errorf("count the support queue: %w", err)
	}

	// 'epoch' stands in for "none", because min() over an empty set is NULL
	// and a nullable time in the response is one more thing every caller has
	// to handle. Turned back into the zero time here, once.
	if c.OldestOpenAt.Year() <= 1970 {
		c.OldestOpenAt = time.Time{}
	}
	return c, nil
}

// SetTicketStatus moves a ticket through the queue.
//
// ─── Why a note is required to resolve ───────────────────────────────────
//
// Resolving is the one transition that makes a ticket disappear from the
// queue, and "resolved" with no words is indistinguishable from "closed
// because the list was long". The note is for the next agent, who will be
// asked about it by a customer who does not agree it was resolved.
//
// Reopening does not need one: the reason is usually that the customer called
// back, and demanding an explanation to undo a mistake is how mistakes get
// left alone.
func (a *Admin) SetTicketStatus(ctx context.Context, actor audit.Actor,
	id uuid.UUID, status, note string) (TicketDetail, error) {

	if !actor.Valid() {
		return TicketDetail{}, fmt.Errorf("set ticket status: no actor")
	}

	switch status {
	case "open", "pending", "resolved":
	default:
		return TicketDetail{}, fmt.Errorf("%w: %q is not a ticket status",
			ErrInvalid, status)
	}

	note = strings.TrimSpace(note)
	if status == "resolved" && note == "" {
		return TicketDetail{}, fmt.Errorf(
			"%w: say what was done before resolving a ticket", ErrInvalid)
	}

	tx, err := a.p.db.Begin(ctx)
	if err != nil {
		return TicketDetail{}, err
	}
	defer tx.Rollback(ctx)

	// Read and locked before the write, so the audit row can say what changed.
	// "set to resolved" is a much weaker record than "open -> resolved", which
	// is the one that answers "was this ever actually looked at".
	//
	// Two statements rather than one with a subquery in RETURNING: a subquery
	// there reads the statement's own snapshot, and whether that is the old or
	// the new value is the kind of thing nobody should have to be sure about
	// in the code that writes an audit trail.
	var before string
	err = tx.QueryRow(ctx,
		`SELECT status FROM support_tickets WHERE id = $1 FOR UPDATE`, id).
		Scan(&before)
	if errors.Is(err, pgx.ErrNoRows) {
		return TicketDetail{}, ErrNoSuchRow
	}
	if err != nil {
		return TicketDetail{}, fmt.Errorf("read the ticket: %w", err)
	}

	const upd = `
		UPDATE support_tickets
		SET status = $2,
		    internal_note = CASE WHEN $3::text = '' THEN internal_note ELSE $3 END,
		    updated_at = now()
		WHERE id = $1`

	if _, err := tx.Exec(ctx, upd, id, status, note); err != nil {
		return TicketDetail{}, fmt.Errorf("update the ticket: %w", err)
	}

	e := actor.Entry(audit.TicketStatusChanged)
	e.TargetType = "support_ticket"
	e.TargetID = &id
	e.Before = map[string]any{"status": before}
	e.After = map[string]any{"status": status}
	if note != "" {
		e.Reason = note
	}
	if err := audit.Log(ctx, tx, e); err != nil {
		return TicketDetail{}, fmt.Errorf("record the status change: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return TicketDetail{}, fmt.Errorf("commit: %w", err)
	}
	return a.Ticket(ctx, id)
}
