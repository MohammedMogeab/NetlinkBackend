package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
)

// Who may sign in as an operator, and who has asked to become one.
//
// Two separate things that both end at the same place:
//
//	LinkOperatorContact   the team creates the login directly — the path that
//	                      already existed for everything else
//	ReviewApplication     somebody applied on netlinks.dev and the team said yes
//
// The second calls the first. There is one implementation of "this login speaks
// for this operator", because two would eventually disagree about who may read
// a statement.

var (
	ErrNoApplication      = errors.New("application does not exist")
	ErrAlreadyReviewed    = errors.New("that application has already been decided")
	ErrContactAlreadySet  = errors.New("this operator already has a login")
	ErrContactNotSet      = errors.New("this operator has no login yet")
	ErrUserIsNotAvailable = errors.New("that account cannot be an operator contact")
)

// ─── The login ───────────────────────────────────────────────────────────

// NewContact is the person at the operator who will sign in.
type NewContact struct {
	Phone        string
	FullName     string
	PasswordHash string
}

// LinkOperatorContact creates the one login that may read an operator's money.
//
// ─── This is the only way to become an operator ──────────────────────────
//
// Registration hard-codes role = "customer" and ignores what the client asks
// for; SetUserRole's promotable list is {customer, supplier}; CreateStaff
// refuses anything but staff and admin. So this function is the single door,
// and it is admin-only at the HTTP layer.
//
// ─── Replacing a contact is deliberate and explicit ──────────────────────
//
// The person at the shop changes. But this refuses when a contact already
// exists, and ReplaceOperatorContact is the call that says so out loud.
// Silently overwriting would mean a mistyped operator id moves somebody else's
// login, and the old contact keeps the 'operator' role with nothing to read —
// a token that authenticates and resolves to no operator, which is the shape of
// a bug nobody can reproduce.
func (a *Admin) LinkOperatorContact(ctx context.Context, actor audit.Actor,
	operatorID uuid.UUID, in NewContact, phoneHash []byte) (uuid.UUID, error) {

	return a.linkContact(ctx, actor, operatorID, in, phoneHash, false)
}

// ReplaceOperatorContact swaps an operator's login for a new one.
//
// The old user keeps their account and is demoted to 'customer' in the same
// transaction — they are often a real customer too, and deleting an account to
// remove an operator's access would take their cards with it. The audit entry
// records who it was.
func (a *Admin) ReplaceOperatorContact(ctx context.Context, actor audit.Actor,
	operatorID uuid.UUID, in NewContact, phoneHash []byte) (uuid.UUID, error) {

	return a.linkContact(ctx, actor, operatorID, in, phoneHash, true)
}

func (a *Admin) linkContact(ctx context.Context, actor audit.Actor,
	operatorID uuid.UUID, in NewContact, phoneHash []byte,
	replace bool) (uuid.UUID, error) {

	if !actor.Valid() {
		return uuid.Nil, ErrBadActor
	}
	switch {
	case operatorID == uuid.Nil:
		return uuid.Nil, invalid("which operator is required")
	case !strings.HasPrefix(in.Phone, "+"):
		return uuid.Nil, invalid("a phone number in +country form is required")
	case in.FullName == "":
		return uuid.Nil, invalid("a name is required")
	case in.PasswordHash == "":
		return uuid.Nil, invalid("a password hash is required")
	case len(phoneHash) != 32:
		return uuid.Nil, invalid("a phone hash must be 32 bytes (sha-256)")
	}

	id := uuid.New()
	err := a.inTx(ctx, func(tx pgx.Tx) error {
		// Lock the operator row first. Two admins creating a login for the same
		// operator at the same moment would otherwise both pass the "has no
		// contact" check and the second would fail on the unique index with a
		// message about an index, which is not a sentence anybody can act on.
		var existing *uuid.UUID
		var name string
		if err := tx.QueryRow(ctx, `
			SELECT contact_user_id, legal_name FROM operators
			WHERE id = $1 FOR UPDATE`, operatorID).Scan(&existing, &name); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: %s", ErrNoOperator, operatorID)
			}
			return err
		}

		switch {
		case existing != nil && !replace:
			return fmt.Errorf("%w: %s", ErrContactAlreadySet, name)
		case existing == nil && replace:
			return fmt.Errorf("%w: %s", ErrContactNotSet, name)
		}

		const create = `
			INSERT INTO users (id, phone_e164, phone_hash, full_name, role,
			                   status, password_hash, locale)
			VALUES ($1, $2, $3, $4, 'operator', 'active', $5, 'ar')`

		if _, err := tx.Exec(ctx, create, id, in.Phone, phoneHash,
			in.FullName, in.PasswordHash); err != nil {

			var pge *pgconn.PgError
			if errors.As(err, &pge) && pge.Code == "23505" {
				return fmt.Errorf("%w: %s", ErrPhoneTaken, in.Phone)
			}
			return fmt.Errorf("insert contact: %w", err)
		}

		// The old contact becomes an ordinary account rather than being
		// deleted. They may well be a customer with cards, and a cascade from
		// "this person left the shop" to "their balance is gone" is not a
		// cascade anybody authorised.
		if existing != nil {
			if _, err := tx.Exec(ctx,
				`UPDATE users SET role = 'customer' WHERE id = $1 AND role = 'operator'`,
				*existing); err != nil {
				return fmt.Errorf("demote old contact: %w", err)
			}
		}

		if _, err := tx.Exec(ctx,
			`UPDATE operators SET contact_user_id = $2 WHERE id = $1`,
			operatorID, id); err != nil {
			return fmt.Errorf("link contact: %w", err)
		}

		e := actor.Entry(audit.OperatorContactLinked)
		e.TargetType = "operator"
		e.TargetID = &operatorID
		if existing != nil {
			e.Before = map[string]any{"contactUserId": existing.String()}
		}
		// The name, not the phone number. The number is on the user row, and
		// this table is exported for disputes — spreading it further buys
		// nothing a reader needs.
		e.After = map[string]any{
			"contactUserId": id.String(),
			"fullName":      in.FullName,
		}
		return audit.Log(ctx, tx, e)
	})
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

// ResetOperatorContactPassword sets a new password for an operator's login.
//
// Needed because there is no SMS provider yet, so an operator who forgets their
// password has no self-service way back in. When one exists this stays, as the
// path for an operator whose phone number changed.
//
// Recorded, because between this call and the operator changing it, somebody on
// our team knows the password to an account that reads money.
func (a *Admin) ResetOperatorContactPassword(ctx context.Context,
	actor audit.Actor, operatorID uuid.UUID, passwordHash string) error {

	if !actor.Valid() {
		return ErrBadActor
	}
	if passwordHash == "" {
		return invalid("a password hash is required")
	}

	return a.inTx(ctx, func(tx pgx.Tx) error {
		var contact *uuid.UUID
		if err := tx.QueryRow(ctx, `
			SELECT contact_user_id FROM operators WHERE id = $1 FOR UPDATE`,
			operatorID).Scan(&contact); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: %s", ErrNoOperator, operatorID)
			}
			return err
		}
		if contact == nil {
			return fmt.Errorf("%w: %s", ErrContactNotSet, operatorID)
		}

		// Bounded to the operator role. If this user has somehow become
		// something else, resetting their password from an operator screen is
		// not what the caller meant.
		tag, err := tx.Exec(ctx, `
			UPDATE users SET password_hash = $2
			WHERE id = $1 AND role = 'operator'`, *contact, passwordHash)
		if err != nil {
			return fmt.Errorf("set password: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("%w: %s", ErrUserIsNotAvailable, *contact)
		}

		e := actor.Entry(audit.OperatorContactPasswordReset)
		e.TargetType = "operator"
		e.TargetID = &operatorID
		e.After = map[string]any{"contactUserId": contact.String()}
		return audit.Log(ctx, tx, e)
	})
}

// OperatorContact is what the team's screen shows about an operator's login.
type OperatorContact struct {
	UserID   uuid.UUID
	FullName string
	Phone    string
	Status   string
	Role     string
}

// ContactOf returns the operator's login, or ok=false when there is none.
func (a *Admin) ContactOf(ctx context.Context, operatorID uuid.UUID) (OperatorContact, bool, error) {
	const q = `
		SELECT u.id, u.full_name, u.phone_e164, u.status, u.role
		FROM operators o JOIN users u ON u.id = o.contact_user_id
		WHERE o.id = $1`

	var c OperatorContact
	err := a.p.db.QueryRow(ctx, q, operatorID).Scan(&c.UserID, &c.FullName,
		&c.Phone, &c.Status, &c.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return OperatorContact{}, false, nil
	}
	if err != nil {
		return OperatorContact{}, false, err
	}
	return c, true, nil
}

// ─── Applications ────────────────────────────────────────────────────────

// Application is somebody asking to join, from the public form.
//
// Nothing in here is trusted. Every string was typed by a stranger on the open
// internet, and the counts are claims. See migration 0020.
type Application struct {
	ID uuid.UUID

	LegalName   string
	ContactName string
	Phone       string
	Email       string
	City        string
	District    string

	Shops    int
	Routers  int
	Upstream string
	Note     string
	Locale   string

	Status     string
	OperatorID *uuid.UUID

	ReviewedBy *uuid.UUID
	ReviewedAt *time.Time
	ReviewNote string

	CreatedAt time.Time
}

// ErrApplicationPending is a second application from a phone number that
// already has one open.
var ErrApplicationPending = errors.New("there is already an open application for that number")

// Apply records a request to join. No actor: this is the public form.
//
// It returns only the id. Nothing about an application is readable without a
// staff token — an endpoint that let anyone fetch an application by id would be
// a way to read a stranger's phone number and the name of their business.
func (a *Admin) Apply(ctx context.Context, in Application) (uuid.UUID, error) {
	in.LegalName = strings.TrimSpace(in.LegalName)
	in.ContactName = strings.TrimSpace(in.ContactName)
	in.Phone = strings.TrimSpace(in.Phone)
	in.City = strings.TrimSpace(in.City)

	switch {
	case in.LegalName == "":
		return uuid.Nil, invalid("a business name is required")
	case in.ContactName == "":
		return uuid.Nil, invalid("a contact name is required")
	case !strings.HasPrefix(in.Phone, "+"):
		return uuid.Nil, invalid("a phone number in +country form is required")
	case in.City == "":
		return uuid.Nil, invalid("a city is required")
	}

	// Clamped rather than refused. Somebody typing 0 shops means one, and
	// refusing the whole form over it loses an operator to a validation
	// message. The CHECK in the migration is the backstop for absurd values.
	if in.Shops < 1 {
		in.Shops = 1
	}
	if in.Routers < 1 {
		in.Routers = 1
	}
	if in.Shops > 10000 || in.Routers > 100000 {
		return uuid.Nil, invalid("those numbers are not a real network")
	}
	if in.Locale != "en" {
		in.Locale = "ar"
	}

	// Lengths bounded here as well as in the handler, because this is reachable
	// from the CLI too and text columns have no limit of their own.
	for _, f := range []struct {
		name  string
		value string
		max   int
	}{
		{"business name", in.LegalName, 200},
		{"contact name", in.ContactName, 200},
		{"phone number", in.Phone, 20},
		{"email", in.Email, 200},
		{"city", in.City, 100},
		{"district", in.District, 100},
		{"upstream", in.Upstream, 200},
		{"note", in.Note, 2000},
	} {
		if len(f.value) > f.max {
			return uuid.Nil, invalid("that %s is too long", f.name)
		}
	}

	id := uuid.New()
	const q = `
		INSERT INTO operator_applications
			(id, legal_name, contact_name, phone, email, city, district,
			 shops, routers, upstream, note, locale)
		VALUES ($1,$2,$3,$4,NULLIF($5,''),$6,NULLIF($7,''),$8,$9,
		        NULLIF($10,''),NULLIF($11,''),$12)`

	if _, err := a.p.db.Exec(ctx, q, id, in.LegalName, in.ContactName, in.Phone,
		in.Email, in.City, in.District, in.Shops, in.Routers, in.Upstream,
		in.Note, in.Locale); err != nil {

		var pge *pgconn.PgError
		if errors.As(err, &pge) && pge.Code == "23505" {
			// Reported as the real thing, so the form can say "we already have
			// your request and will call you" instead of an error that makes an
			// applicant try again from a different number.
			return uuid.Nil, ErrApplicationPending
		}
		return uuid.Nil, fmt.Errorf("insert application: %w", err)
	}
	return id, nil
}

// ListApplications returns the queue, oldest first for anything still open and
// newest first for anything decided.
//
// status "" means everything still open, which is what the screen opens on.
func (a *Admin) ListApplications(ctx context.Context, status string) ([]Application, error) {
	const q = `
		SELECT id, legal_name, contact_name, phone, COALESCE(email,''), city,
		       COALESCE(district,''), shops, routers, COALESCE(upstream,''),
		       COALESCE(note,''), locale, status, operator_id,
		       reviewed_by, reviewed_at, COALESCE(review_note,''), created_at
		FROM operator_applications
		WHERE ($1 = '' AND status IN ('new','contacted')) OR status = $1
		ORDER BY
			CASE WHEN status IN ('new','contacted') THEN 0 ELSE 1 END,
			CASE WHEN status IN ('new','contacted') THEN created_at END ASC,
			created_at DESC`

	rows, err := a.p.db.Query(ctx, q, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Application{}
	for rows.Next() {
		var p Application
		if err := rows.Scan(&p.ID, &p.LegalName, &p.ContactName, &p.Phone,
			&p.Email, &p.City, &p.District, &p.Shops, &p.Routers, &p.Upstream,
			&p.Note, &p.Locale, &p.Status, &p.OperatorID, &p.ReviewedBy,
			&p.ReviewedAt, &p.ReviewNote, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Approval is what the team fills in when they say yes.
//
// The login is created here rather than later, because an approved operator
// with no way to sign in is the state this whole change exists to remove.
type Approval struct {
	ApplicationID uuid.UUID

	// LegalName as corrected by whoever reviewed it. The applicant's own
	// spelling is a claim; this is what goes on an invoice.
	LegalName string

	// RateMinorPerGB may be zero, meaning "agree the price later". An operator
	// with no rate cannot be invoiced, and compute() refuses the month rather
	// than billing at zero — so this is a safe thing to leave open, and a
	// deliberate one.
	RateMinorPerGB int64

	Contact   NewContact
	PhoneHash []byte

	Note string
}

// ApproveApplication creates the operator and their login, in one transaction.
//
// Sites and routers are NOT created from the form. "shops: 3" is a claim, and
// three sites called "shop 1", "shop 2", "shop 3" in an unverified city is data
// somebody has to clean up before the first router can be enrolled. The team
// adds them through the screen that already exists, with the names the operator
// actually uses.
func (a *Admin) ApproveApplication(ctx context.Context, actor audit.Actor,
	in Approval) (operatorID, contactID uuid.UUID, err error) {

	if !actor.Valid() {
		return uuid.Nil, uuid.Nil, ErrBadActor
	}
	switch {
	case strings.TrimSpace(in.LegalName) == "":
		return uuid.Nil, uuid.Nil, invalid("a legal name is required")
	case in.RateMinorPerGB < 0:
		return uuid.Nil, uuid.Nil, invalid("a rate of %d is not a price", in.RateMinorPerGB)
	case !strings.HasPrefix(in.Contact.Phone, "+"):
		return uuid.Nil, uuid.Nil, invalid("a phone number in +country form is required")
	case in.Contact.FullName == "":
		return uuid.Nil, uuid.Nil, invalid("a contact name is required")
	case in.Contact.PasswordHash == "":
		return uuid.Nil, uuid.Nil, invalid("a password hash is required")
	case len(in.PhoneHash) != 32:
		return uuid.Nil, uuid.Nil, invalid("a phone hash must be 32 bytes (sha-256)")
	}

	opID := uuid.New()
	userID := uuid.New()

	err = a.inTx(ctx, func(tx pgx.Tx) error {
		// Lock the application and check it is still open. Two reviewers with
		// the screen open is ordinary; two operators created from one
		// application is not.
		var status string
		var phone string
		if err := tx.QueryRow(ctx, `
			SELECT status, phone FROM operator_applications
			WHERE id = $1 FOR UPDATE`, in.ApplicationID).Scan(&status, &phone); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: %s", ErrNoApplication, in.ApplicationID)
			}
			return err
		}
		if status == "approved" || status == "rejected" {
			return fmt.Errorf("%w: it is %s", ErrAlreadyReviewed, status)
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO operators (id, legal_name, status, onboarded_at)
			VALUES ($1, $2, 'active', now())`, opID, in.LegalName); err != nil {
			return fmt.Errorf("insert operator: %w", err)
		}

		if in.RateMinorPerGB > 0 {
			if _, err := tx.Exec(ctx, `
				INSERT INTO operator_rates
					(id, operator_id, minor_per_gb, currency, effective_from, note)
				VALUES ($1, $2, $3, 'YER', $4::date, $5)`,
				uuid.New(), opID, in.RateMinorPerGB, dateArg(Today()),
				"agreed when the application was approved"); err != nil {
				return fmt.Errorf("insert rate: %w", err)
			}
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO users (id, phone_e164, phone_hash, full_name, role,
			                   status, password_hash, locale)
			VALUES ($1, $2, $3, $4, 'operator', 'active', $5, 'ar')`,
			userID, in.Contact.Phone, in.PhoneHash, in.Contact.FullName,
			in.Contact.PasswordHash); err != nil {

			var pge *pgconn.PgError
			if errors.As(err, &pge) && pge.Code == "23505" {
				return fmt.Errorf("%w: %s", ErrPhoneTaken, in.Contact.Phone)
			}
			return fmt.Errorf("insert contact: %w", err)
		}

		if _, err := tx.Exec(ctx,
			`UPDATE operators SET contact_user_id = $2 WHERE id = $1`,
			opID, userID); err != nil {
			return fmt.Errorf("link contact: %w", err)
		}

		if _, err := tx.Exec(ctx, `
			UPDATE operator_applications
			SET status = 'approved', operator_id = $2, reviewed_by = $3,
			    reviewed_at = now(), review_note = NULLIF($4, '')
			WHERE id = $1`, in.ApplicationID, opID, actor.ID, in.Note); err != nil {
			return fmt.Errorf("close application: %w", err)
		}

		e := actor.Entry(audit.OperatorApplicationReviewed)
		e.TargetType = "operator"
		e.TargetID = &opID
		e.After = map[string]any{
			"applicationId":  in.ApplicationID.String(),
			"decision":       "approved",
			"legalName":      in.LegalName,
			"contactUserId":  userID.String(),
			"rateMinorPerGB": in.RateMinorPerGB,
		}
		return audit.Log(ctx, tx, e)
	})
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	return opID, userID, nil
}

// RejectApplication closes a request without creating anything.
//
// A reason is required. "Rejected" with no reason is a row that cannot answer
// the phone call it causes, and the applicant is a shop owner who will ring.
func (a *Admin) RejectApplication(ctx context.Context, actor audit.Actor,
	id uuid.UUID, reason string) error {

	if !actor.Valid() {
		return ErrBadActor
	}
	if strings.TrimSpace(reason) == "" {
		return invalid("a reason is required to reject an application")
	}

	return a.inTx(ctx, func(tx pgx.Tx) error {
		var status string
		if err := tx.QueryRow(ctx, `
			SELECT status FROM operator_applications WHERE id = $1 FOR UPDATE`,
			id).Scan(&status); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: %s", ErrNoApplication, id)
			}
			return err
		}
		if status == "approved" || status == "rejected" {
			return fmt.Errorf("%w: it is %s", ErrAlreadyReviewed, status)
		}

		if _, err := tx.Exec(ctx, `
			UPDATE operator_applications
			SET status = 'rejected', reviewed_by = $2, reviewed_at = now(),
			    review_note = $3
			WHERE id = $1`, id, actor.ID, reason); err != nil {
			return err
		}

		e := actor.Entry(audit.OperatorApplicationReviewed)
		e.TargetType = "application"
		e.TargetID = &id
		e.After = map[string]any{"decision": "rejected"}
		e.Reason = reason
		return audit.Log(ctx, tx, e)
	})
}

// MarkApplicationContacted records that somebody rang them.
//
// Not a decision — it stops two people calling the same shop on the same day,
// which is the only thing a queue of applications actually needs beyond approve
// and reject.
func (a *Admin) MarkApplicationContacted(ctx context.Context, actor audit.Actor,
	id uuid.UUID, note string) error {

	if !actor.Valid() {
		return ErrBadActor
	}
	tag, err := a.p.db.Exec(ctx, `
		UPDATE operator_applications
		SET status = 'contacted', review_note = NULLIF($2, '')
		WHERE id = $1 AND status = 'new'`, id, note)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", ErrNoApplication, id)
	}
	return nil
}
