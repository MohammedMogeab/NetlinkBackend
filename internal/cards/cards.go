// Package cards is the customer's code and what is left on it.
//
// This is what the Home screen shows, so the numbers here are the ones a
// customer checks before deciding whether to buy more. Getting them wrong is
// a support call at best and a refund at worst.
package cards

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
)

// ErrNotFound covers both "no such card" and "not yours".
//
// Deliberately one error. A separate "not yours" would confirm that the card
// exists, which turns a card lookup into a way to check whether a guessed id
// is real. There is no code path that distinguishes them, so there is no
// second error to declare.
var ErrNotFound = errors.New("card not found")

// Card is one access code as the app sees it.
type Card struct {
	ID uuid.UUID

	// Username and LoginID are filled in by the service after decrypting.
	// The store cannot produce them: it does not hold the key, so a query
	// cannot leak a code by accident.
	//
	// Both are empty when the stored code cannot be read — see Unreadable.
	Username string // NLAHMEDK7M2PQRS
	Realm    string
	LoginID  string // NLAHMEDK7M2PQRS@nl, precomposed

	// VanityPart is the piece the customer chose. Public by design, so it
	// is stored and returned in the clear.
	VanityPart string

	// CodeSealed and ReplacesSealed are the encrypted forms, as they come
	// out of the database. They never leave this package.
	CodeSealed     []byte
	ReplacesSealed []byte

	// Unreadable is true when a card predates encrypted storage, or the key
	// has been rotated without re-wrapping. The card still authenticates —
	// that path compares HMACs — but the customer cannot be shown the code
	// and has to rotate it. Surfacing this is what keeps it a degraded case
	// rather than a blank field nobody can explain.
	Unreadable bool

	// ReplacesLoginID is set when this code superseded an earlier one, so
	// the app can explain why the old one stopped working rather than
	// leaving the customer to discover it at a captive portal.
	ReplacesLoginID string

	PackageID   *uuid.UUID
	PackageName string

	Status       domain.CardStatus
	ExpireReason *domain.ExpireReason

	// Both nil while the card is unused. Validity starts at the first
	// successful login, not at purchase, so a card in a drawer loses no days.
	ActivatedAt *time.Time
	ExpiresAt   *time.Time

	// ForSomeoneElse is a code the owner bought as a gift.
	//
	// Returned to the app so a list of codes can say which one is his. A
	// customer holding four codes and no way to tell them apart is the
	// problem the list was built to solve, and an unlabelled list would
	// recreate it one screen later.
	ForSomeoneElse bool

	CreatedAt time.Time
}

// Usage is the three remaining calculations from API.md section 2.3.
//
// Every "Remaining" field is nil when the corresponding limit does not
// apply. nil means unlimited, and the app renders it as such; zero would be
// rendered as "nothing left" and send the customer to buy something they
// already have.
type Usage struct {
	CardID uuid.UUID

	DataLimitBytes     *int64
	DataUsedBytes      int64
	DataRemainingBytes *int64

	TimeLimitSeconds     *int64
	TimeUsedSeconds      int64
	TimeRemainingSeconds *int64

	ValiditySeconds          int64
	ValidityRemainingSeconds *int64

	// SyncedAt is when the numbers were last updated from accounting.
	//
	// The app shows it, because interim updates land about once a minute and
	// a balance that looks live but is a minute old causes arguments. A
	// number with a timestamp is honest; one without is a claim.
	SyncedAt time.Time
}

// Record is what the store returns: the card and its balance together.
type Record struct {
	Card     Card
	Balance  domain.Balance
	SyncedAt time.Time
	OwnerID  *uuid.UUID
}

// ClaimResult is what the store reports after a claim.
//
// Declared here rather than in internal/store because internal/store already
// imports this package — a type in the other direction would be an import
// cycle. The same reason domain.Decision lives in internal/domain.
type ClaimResult struct {
	CardID uuid.UUID

	// AlsoHeld is how many live cards the account already had before this one.
	//
	// Passed on to the app because the customer now holds more than one code
	// and the Home screen shows one of them. The store's comment on Claim
	// explains why these are not merged into one.
	AlsoHeld int
}

// Claimed is a successful claim, with the card as the app will render it.
type Claimed struct {
	Card       Card
	OthersHeld int
}

type Store interface {
	// ActiveForUser returns the card the Home screen is about: the active
	// one, or failing that the most recent unused one.
	//
	// locale picks the language of the package name. It is threaded all the
	// way down rather than localised here because the name lives in a jsonb
	// column and the database is the cheapest place to choose a key from it —
	// the same arrangement the orders and notifications queries already use.
	ActiveForUser(ctx context.Context, userID uuid.UUID, locale string) (Record, error)

	ByID(ctx context.Context, id uuid.UUID, locale string) (Record, error)

	ListForUser(ctx context.Context, userID uuid.UUID, status string,
		limit int, cursor string, locale string) ([]Record, string, error)

	// Claim moves an unclaimed card to this customer. The typed code is
	// verified inside the store, against the keyed hash — this package holds
	// the decryption key and not the HMAC one, so it cannot do that check.
	Claim(ctx context.Context, actor audit.Actor, userID uuid.UUID,
		typed string) (ClaimResult, error)

	// Rotate replaces a card's code and returns the new one in the clear. The
	// only time a code is returned by anything other than reveal.
	Rotate(ctx context.Context, actor audit.Actor, userID,
		cardID uuid.UUID) (string, error)
}

type Service struct {
	store Store
	vault *code.Vault
}

func NewService(store Store, vault *code.Vault) *Service {
	return &Service{store: store, vault: vault}
}

// reveal decrypts the stored code and fills in Username and LoginID.
//
// Called on the way out to the customer, never on the authentication path.
// A card whose code cannot be read is returned with Unreadable set rather
// than as an error: the balance is still true and the customer still needs
// to see it.
func (s *Service) reveal(c *Card) {
	if len(c.CodeSealed) == 0 {
		c.Unreadable = true
		return
	}

	plain, err := s.vault.Open(c.ID.String(), c.CodeSealed)
	if err != nil {
		c.Unreadable = true
		return
	}

	c.Username = plain
	c.LoginID = plain + "@" + c.Realm

	if len(c.ReplacesSealed) > 0 {
		// Best effort. The previous code is only there to explain why an
		// old one stopped working, so failing to read it is not worth
		// failing the whole response for.
		if prev, err := s.vault.Open(c.ID.String(), c.ReplacesSealed); err == nil {
			c.ReplacesLoginID = prev + "@" + c.Realm
		}
	}

	// The encrypted forms must not travel any further than this package.
	c.CodeSealed = nil
	c.ReplacesSealed = nil
}

// Active is what the Home screen calls.
//
// A customer who has never bought gets an empty answer, not an error.
// API.md section 7.2: that is a state the app renders as an invitation to
// buy, and a 404 would be shown as something having gone wrong.
func (s *Service) Active(ctx context.Context, userID uuid.UUID,
	locale string) (*Card, *Usage, error) {

	rec, err := s.store.ActiveForUser(ctx, userID, locale)
	if errors.Is(err, ErrNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}

	usage := CalculateUsage(rec, time.Now())
	s.reveal(&rec.Card)
	return &rec.Card, &usage, nil
}

// Get returns one card, and refuses to return somebody else's.
//
// API.md section 12.5: authorise the object, not just the route. Returning
// another customer's card is handing a stranger a working voucher, because
// the code is the whole credential.
func (s *Service) Get(ctx context.Context, userID, cardID uuid.UUID,
	locale string) (Card, error) {

	rec, err := s.store.ByID(ctx, cardID, locale)
	if err != nil {
		return Card{}, err
	}
	if !owns(rec, userID) {
		// Reported as not found, not as forbidden. "Forbidden" confirms the
		// card exists, which turns this endpoint into a way to check
		// whether a guessed id is real.
		return Card{}, ErrNotFound
	}

	s.reveal(&rec.Card)
	return rec.Card, nil
}

// UsageFor returns the three remaining calculations for one card.
func (s *Service) UsageFor(ctx context.Context, userID, cardID uuid.UUID) (Usage, error) {
	// No locale, and it does not need one: Usage carries byte counts and
	// timestamps, never the package name. The empty string makes the COALESCE
	// fall through to English, which nothing here reads.
	rec, err := s.store.ByID(ctx, cardID, "")
	if err != nil {
		return Usage{}, err
	}
	if !owns(rec, userID) {
		return Usage{}, ErrNotFound
	}
	return CalculateUsage(rec, time.Now()), nil
}

// List returns the customer's cards, newest first.
func (s *Service) List(ctx context.Context, userID uuid.UUID, status string,
	limit int, cursor string, locale string) ([]Card, string, error) {

	if limit <= 0 || limit > 100 {
		limit = 20 // API.md section 1.5
	}

	recs, next, err := s.store.ListForUser(ctx, userID, status, limit, cursor, locale)
	if err != nil {
		return nil, "", err
	}

	out := make([]Card, 0, len(recs))
	for _, r := range recs {
		s.reveal(&r.Card)
		out = append(out, r.Card)
	}
	return out, next, nil
}

func owns(rec Record, userID uuid.UUID) bool {
	return rec.OwnerID != nil && *rec.OwnerID == userID
}

// CalculateUsage implements API.md section 2.3 exactly.
//
//	dataRemaining     = entitled − used          nil when unlimited
//	timeRemaining     = entitled − used          nil when unlimited
//	validityRemaining = expiresAt − now          nil while unused
//
// Each is clamped at zero. A negative remaining balance is arithmetic
// leaking into the UI: accounting can overshoot a limit slightly between
// interim updates, and "−40 MB" on a customer's screen is not a number
// anybody can act on.
//
// It is a free function, not a method, so it can be tested on its own —
// this is the arithmetic customers argue about.
func CalculateUsage(rec Record, now time.Time) Usage {
	b := rec.Balance

	u := Usage{
		CardID:           rec.Card.ID,
		DataLimitBytes:   b.DataEntitled,
		DataUsedBytes:    b.DataUsed,
		TimeLimitSeconds: b.TimeEntitled,
		TimeUsedSeconds:  b.TimeUsed,
		ValiditySeconds:  b.ValiditySeconds,
		SyncedAt:         rec.SyncedAt,
	}

	if left, limited := b.DataRemaining(); limited {
		u.DataRemainingBytes = &left
	}
	if left, limited := b.TimeRemaining(); limited {
		u.TimeRemainingSeconds = &left
	}

	// Validity has not started until the first successful login, so an
	// unused card has nothing to count down. The app shows it as not yet
	// started rather than as expiring today.
	if rec.Card.ExpiresAt != nil {
		left := int64(rec.Card.ExpiresAt.Sub(now).Seconds())
		if left < 0 {
			left = 0
		}
		u.ValidityRemainingSeconds = &left
	}

	return u
}

// ─── Writes ──────────────────────────────────────────────────────────────

// Claim adds a voucher somebody else bought to this account.
//
// The typed code is normalised first, because it arrives from a keyboard on a
// phone: a customer reading a code off a scrap of paper types lower case, adds
// a space, or includes the realm. Normalize handles all three, and the store
// then verifies what is left against the keyed hash.
//
// The card comes back with its code revealed, because the customer has just
// proved they hold it — and the app shows it immediately so they can use it
// without hunting for the paper again.
func (s *Service) Claim(ctx context.Context, actor audit.Actor,
	userID uuid.UUID, typed string, locale string) (Claimed, error) {

	normalised := code.Normalize(typed)

	res, err := s.store.Claim(ctx, actor, userID, normalised)
	if err != nil {
		return Claimed{}, err
	}

	// Read back rather than assembled from what we know, so the response is
	// the same shape as every other card the app receives — with the package
	// name, the balance's expiry and the status the database actually holds.
	rec, err := s.store.ByID(ctx, res.CardID, locale)
	if err != nil {
		return Claimed{}, err
	}

	s.reveal(&rec.Card)
	return Claimed{Card: rec.Card, OthersHeld: res.AlsoHeld}, nil
}

// Rotate issues a new code for a card the customer owns.
//
// Returns the card with the NEW code already revealed. This is the one place a
// freshly generated code is handed back in a response body rather than read
// out of the vault, and it is deliberate: a customer rotating a leaked code is
// standing somewhere needing to get online, and making them re-fetch the card
// to discover their own new code is a round trip they may not have the signal
// for.
func (s *Service) Rotate(ctx context.Context, actor audit.Actor,
	userID, cardID uuid.UUID, locale string) (Card, error) {

	plain, err := s.store.Rotate(ctx, actor, userID, cardID)
	if err != nil {
		return Card{}, err
	}

	rec, err := s.store.ByID(ctx, cardID, locale)
	if err != nil {
		return Card{}, err
	}

	// Filled in from what Rotate returned rather than by decrypting what was
	// just written. Same value either way, and this cannot report Unreadable
	// for a code we are holding in a variable.
	c := rec.Card
	c.Username = plain
	c.LoginID = plain + "@" + c.Realm
	c.Unreadable = false
	c.CodeSealed = nil
	c.ReplacesSealed = nil

	return c, nil
}
