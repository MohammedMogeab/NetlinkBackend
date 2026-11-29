package store

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/MohammedMogeab/NetlinkBackend/internal/cards"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
)

// Cards is the PostgreSQL side of the customer's code and balance.
//
// It holds the two code keys because of the writes in cards_write.go: claiming
// a voucher has to verify a typed code against code_mac, and rotating one has
// to generate, hash and seal a new code inside the same transaction that ends
// whatever session the old one was being used on.
//
// The reads do not use them. A query cannot leak a code by accident, because
// the columns it selects are ciphertext and the decryption happens a layer up
// in cards.Service.
type Cards struct {
	p      *Postgres
	hasher *code.Hasher
	vault  *code.Vault
}

func NewCardsStore(p *Postgres, hasher *code.Hasher, vault *code.Vault) *Cards {
	return &Cards{p: p, hasher: hasher, vault: vault}
}

// The card, its balance and its package name in one query.
//
// ─── $2 is always the locale ─────────────────────────────────────────────
//
// Same convention as orderListColumns in customer.go, and it is a convention
// rather than a parameter because this is a const spliced into three
// different queries: every caller must therefore pass the locale second, and
// number its own placeholders around that.
//
// This read `pk.name ->> 'ar'` with no fallback to the caller's language, so
// every card in the app showed its package name in Arabic — "1 غيغا" sitting
// in an English list, and in all eight of the other languages too. The orders
// query and the notifications query both took a locale; only this one was
// missed, which is why nobody spotted it: the same package name was correct
// on one screen and wrong on the next.
//
// This is what the Home screen reads, so it is one round trip. The balance
// comes from card_balances rather than being added up from usage, which is
// what keeps it O(1) as history grows.
const cardColumns = `
	c.id, c.owner_user_id, c.vanity_part, c.code_encrypted, c.realm,
	c.status, c.expire_reason, c.activated_at, c.expires_at, c.created_at,
	c.for_someone_else, c.package_id,
	COALESCE(pk.name ->> $2, pk.name ->> 'en', pk.name ->> 'ar', '') AS package_name,
	prev.code_encrypted                                    AS replaces_code,

	b.data_entitled, b.data_used,
	b.time_entitled, b.time_used,
	-- The entitlement first, for the same reason as in the login query: a
	-- custom card's days live on the card, not on the shared placeholder
	-- package every custom card points at. Reading only the package showed
	-- a 7-day purchase as 1 day on the customer's own Home screen.
	COALESCE(ent.validity_seconds, pk.validity_seconds, 0) AS validity_seconds,
	b.upload_bps, b.download_bps,
	COALESCE(b.session_timeout_seconds, 0),
	COALESCE(b.idle_timeout_seconds, 0),
	b.updated_at`

const cardFrom = `
	FROM cards c
	JOIN card_balances b ON b.card_id = c.id
	LEFT JOIN packages pk ON pk.id = c.package_id
	LEFT JOIN cards prev ON prev.id = c.replaces_card_id

	-- LATERAL, earliest grant, LIMIT 1. A plain join would multiply every
	-- row in the list query once a card has had a top-up, so a customer
	-- with one card would see two.
	LEFT JOIN LATERAL (
		SELECT e.validity_seconds
		  FROM card_entitlements e
		 WHERE e.card_id = c.id AND e.validity_seconds IS NOT NULL
		 ORDER BY e.granted_at
		 LIMIT 1
	) ent ON true`

func scanCard(row pgx.Row) (cards.Record, error) {
	var (
		rec       cards.Record
		status    string
		reason    *string
		vanity    *string
		replaces  []byte
		packageID *uuid.UUID
		updatedAt time.Time
	)

	err := row.Scan(
		&rec.Card.ID, &rec.OwnerID, &vanity, &rec.Card.CodeSealed, &rec.Card.Realm,
		&status, &reason, &rec.Card.ActivatedAt, &rec.Card.ExpiresAt,
		&rec.Card.CreatedAt, &rec.Card.ForSomeoneElse,
		&packageID, &rec.Card.PackageName, &replaces,

		&rec.Balance.DataEntitled, &rec.Balance.DataUsed,
		&rec.Balance.TimeEntitled, &rec.Balance.TimeUsed,
		&rec.Balance.ValiditySeconds,
		&rec.Balance.UploadBps, &rec.Balance.DownloadBps,
		&rec.Balance.SessionTimeoutSeconds, &rec.Balance.IdleTimeoutSeconds,
		&updatedAt,
	)
	if err != nil {
		return cards.Record{}, err
	}

	rec.Card.Status = domain.CardStatus(status)
	rec.Card.PackageID = packageID
	rec.SyncedAt = updatedAt

	if reason != nil {
		r := domain.ExpireReason(*reason)
		rec.Card.ExpireReason = &r
	}

	if vanity != nil {
		rec.Card.VanityPart = *vanity
	}
	rec.Card.ReplacesSealed = replaces

	// Username and LoginID are filled in by the service, which holds the
	// key. The store deliberately cannot read a code: keeping the key out
	// of this layer means a query cannot leak one by accident.
	return rec, nil
}

// ActiveForUser is the card the Home screen is about.
//
// The customer's own card: the active one, or failing that the most recent
// unused one. API.md section 7.2.
//
// A customer holds one usable code at a time, but they may also have older
// expired and replaced ones, so the ordering has to be explicit rather than
// relying on there being only one row.
//
// ─── Why a gift is sorted last, and not filtered out ─────────────────────
//
// for_someone_else leads the ORDER BY, so a code bought for a brother can
// never displace the buyer's own — which it did, and silently. His own card
// sits at 'unused' until he first connects, the gift he buys afterwards is
// newer, and `created_at DESC` handed him the brother's code on his own Home
// screen with his own code nowhere in the app.
//
// It is a sort key and not a WHERE clause because somebody can own nothing
// else. A customer who buys a gift before ever buying for himself has one
// card and it is the gift; showing him an empty Home screen with a code he
// paid for hidden behind it would be a worse bug than the one being fixed.
// The ordering says "prefer mine", which is true in both cases. A filter
// would say "a gift is not a card", which is not.
func (c *Cards) ActiveForUser(ctx context.Context, userID uuid.UUID,
	locale string) (cards.Record, error) {
	const q = `
		SELECT ` + cardColumns + cardFrom + `
		WHERE c.owner_user_id = $1
		  AND c.status IN ('active','unused')
		ORDER BY
			c.for_someone_else,
			CASE c.status WHEN 'active' THEN 0 ELSE 1 END,
			c.created_at DESC
		LIMIT 1`

	rec, err := scanCard(c.p.db.QueryRow(ctx, q, userID, locale))
	if errors.Is(err, pgx.ErrNoRows) {
		return cards.Record{}, cards.ErrNotFound
	}
	return rec, err
}

func (c *Cards) ByID(ctx context.Context, id uuid.UUID, locale string) (cards.Record, error) {
	const q = `SELECT ` + cardColumns + cardFrom + ` WHERE c.id = $1`

	rec, err := scanCard(c.p.db.QueryRow(ctx, q, id, locale))
	if errors.Is(err, pgx.ErrNoRows) {
		return cards.Record{}, cards.ErrNotFound
	}
	return rec, err
}

// ListForUser returns the customer's cards, newest first.
//
// The cursor is an offset, and it is opaque to the client — API.md section
// 1.5 says the client passes it back and never interprets it. Keeping it
// opaque means it can become a keyset cursor later, when offset paging
// starts to hurt, without the app changing.
func (c *Cards) ListForUser(ctx context.Context, userID uuid.UUID, status string,
	limit int, cursor string, locale string) ([]cards.Record, string, error) {

	offset := 0
	if cursor != "" {
		n, err := strconv.Atoi(cursor)
		if err != nil || n < 0 {
			// A cursor we did not issue. Start from the beginning rather
			// than failing: the customer sees their cards, which is better
			// than an error they cannot act on.
			n = 0
		}
		offset = n
	}

	// $2 is the locale, so status, limit and offset all shift up one. That is
	// the cost of cardColumns being a const: the placeholder numbers in this
	// query are decided by a string declared sixty lines above it.
	const q = `
		SELECT ` + cardColumns + cardFrom + `
		WHERE c.owner_user_id = $1
		  AND ($3 = '' OR c.status = $3)
		ORDER BY c.created_at DESC
		LIMIT $4 OFFSET $5`

	// One extra row, to find out whether there is another page without
	// running a second count query.
	rows, err := c.p.db.Query(ctx, q, userID, locale, status, limit+1, offset)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var out []cards.Record
	for rows.Next() {
		rec, err := scanCard(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = strconv.Itoa(offset + limit)
	}
	return out, next, nil
}
