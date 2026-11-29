package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
)

// Editing a package after it exists.
//
// Until this file, a package could be created and retired and nothing else.
// Everything typed at creation was permanent, and the cost of that was not
// hypothetical: a package was created on 7 October with a ten-minute
// re-login interval, every customer on it retyped a fifteen-character code
// six times an hour for six weeks, and the only way to correct it in the end
// was an UPDATE run against the production database by hand.
//
// ─── What editing does NOT change ────────────────────────────────────────
//
// Cards already sold. Their data, time, speeds and timeouts were copied onto
// card_balances when they were bought, and the login reads the copy. A
// customer keeps exactly what he paid for, which is the only behaviour that
// survives being explained to him.
//
// With one exception worth knowing: validity_seconds is read live from the
// package for a card that has not been activated yet, as the fallback when
// there is no expires_at to count from. Shortening validity therefore
// shortens unactivated cards too. Cards already in use are unaffected —
// their clock started at their own activation.
//
// Price is deliberately not here. It has its own endpoint because it has its
// own rule: a price at or below what a gigabyte costs to serve has to be
// acknowledged explicitly, and burying that inside a general edit is how it
// would happen by accident. is_active is not here either; that is retiring.

// OptionalInt64 distinguishes "leave this alone" from "set it to nothing".
//
// Four package columns are nullable, and NULL means unlimited: no data cap,
// no time cap, no forced re-login, no idle cut-off. A plain *int64 cannot
// express both "the caller did not mention this" and "the caller wants
// unlimited", and guessing between those two is how a package quietly
// becomes unlimited.
type OptionalInt64 struct {
	// Set is true when the caller included the field at all.
	Set bool

	// Value is nil when the caller asked for unlimited.
	Value *int64
}

// UnmarshalJSON records that the field was present.
//
// A JSON null is a deliberate request for unlimited. Omitting the key
// entirely leaves the column as it was.
func (o *OptionalInt64) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Value = nil
		return nil
	}
	var v int64
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	o.Value = &v
	return nil
}

// PackageEdit is what may change after a package exists. A nil pointer, or
// an OptionalInt64 that was never Set, leaves that column alone.
type PackageEdit struct {
	NameAR *string
	NameEN *string
	Region *string

	ValiditySeconds *int64
	UploadBPS       *int64
	DownloadBPS     *int64

	DataBytes             OptionalInt64
	TimeSeconds           OptionalInt64
	SessionTimeoutSeconds OptionalInt64
	IdleTimeoutSeconds    OptionalInt64
}

// UpdatePackage changes a package without touching the cards sold from it.
func (a *Admin) UpdatePackage(ctx context.Context, actor audit.Actor,
	id uuid.UUID, in PackageEdit) (Package, error) {

	if !actor.Valid() {
		return Package{}, ErrBadActor
	}
	if err := in.validate(); err != nil {
		return Package{}, err
	}

	var p Package
	err := a.inTx(ctx, func(tx pgx.Tx) error {
		// Read and locked first, so the audit entry can say what it was.
		// "somebody changed the validity" is a far worse answer in six
		// months than "somebody changed it from 30 days to 1".
		var (
			beforeName     []byte
			beforeValidity int64
			beforeData     *int64
			beforeTime     *int64
		)
		const before = `
			SELECT name, data_limit_bytes, time_limit_seconds, validity_seconds
			FROM packages WHERE id = $1 FOR UPDATE`

		if err := tx.QueryRow(ctx, before, id).Scan(
			&beforeName, &beforeData, &beforeTime, &beforeValidity); err != nil {

			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: %s", ErrNoPackage, id)
			}
			return err
		}

		nameJSON, err := in.mergedName(beforeName)
		if err != nil {
			return err
		}

		// COALESCE on a parameter, rather than a statement assembled from
		// whichever fields happened to arrive. One statement, one plan, no
		// string building, and a column nobody mentioned is written back as
		// itself.
		//
		// The nullable four cannot use COALESCE, because NULL is a value
		// there rather than an absence. Each carries a boolean saying
		// whether to apply it at all.
		const q = `
			UPDATE packages SET
			    name                    = COALESCE($2, name),
			    region                  = COALESCE($3, region),
			    validity_seconds        = COALESCE($4, validity_seconds),
			    upload_bps              = COALESCE($5, upload_bps),
			    download_bps            = COALESCE($6, download_bps),
			    data_limit_bytes        = CASE WHEN $7  THEN $8  ELSE data_limit_bytes END,
			    time_limit_seconds      = CASE WHEN $9  THEN $10 ELSE time_limit_seconds END,
			    session_timeout_seconds = CASE WHEN $11 THEN $12 ELSE session_timeout_seconds END,
			    idle_timeout_seconds    = CASE WHEN $13 THEN $14 ELSE idle_timeout_seconds END
			WHERE id = $1
			RETURNING id, name, price_minor, currency, region, data_limit_bytes,
			          time_limit_seconds, validity_seconds, upload_bps,
			          download_bps, session_timeout_seconds, idle_timeout_seconds,
			          is_active, sort_order, created_at`

		var raw []byte
		if err := tx.QueryRow(ctx, q, id, nameJSON, in.Region,
			in.ValiditySeconds, in.UploadBPS, in.DownloadBPS,
			in.DataBytes.Set, in.DataBytes.Value,
			in.TimeSeconds.Set, in.TimeSeconds.Value,
			in.SessionTimeoutSeconds.Set, in.SessionTimeoutSeconds.Value,
			in.IdleTimeoutSeconds.Set, in.IdleTimeoutSeconds.Value).
			Scan(&p.ID, &raw, &p.Price, &p.Currency, &p.Region, &p.DataBytes,
				&p.TimeSeconds, &p.ValiditySeconds, &p.UploadBPS, &p.DownloadBPS,
				&p.SessionTimeoutSeconds, &p.IdleTimeoutSeconds, &p.Active,
				&p.SortOrder, &p.CreatedAt); err != nil {

			return fmt.Errorf("update package: %w", err)
		}

		names := map[string]string{}
		_ = json.Unmarshal(raw, &names)
		p.NameAR, p.NameEN = names["ar"], names["en"]

		e := actor.Entry(audit.PackageUpdated)
		e.TargetType = "package"
		e.TargetID = &p.ID
		e.Before = map[string]any{
			"limit":    describePackageLimit(beforeData, beforeTime),
			"validity": beforeValidity,
		}
		e.After = map[string]any{
			"nameAr":   p.NameAR,
			"limit":    describePackageLimit(p.DataBytes, p.TimeSeconds),
			"validity": p.ValiditySeconds,
		}
		return audit.Log(ctx, tx, e)
	})
	return p, err
}

// validate applies the same rules CreatePackage does.
//
// A package wrong in these ways cannot be sold, and letting an edit produce
// what a create would have refused is exactly how the two drift apart.
func (in PackageEdit) validate() error {
	switch {
	case in.NameAR != nil && *in.NameAR == "":
		return invalid("an Arabic name is required")
	case in.ValiditySeconds != nil && *in.ValiditySeconds <= 0:
		return invalid("validity is required: a card must expire eventually")
	case in.UploadBPS != nil && *in.UploadBPS <= 0:
		return invalid("upload speed must be positive")
	case in.DownloadBPS != nil && *in.DownloadBPS <= 0:
		return invalid("download speed must be positive")
	}

	// Zero is not unlimited, and the database refuses it. Saying so here
	// means the person sees which field and what to send instead, rather
	// than a constraint name.
	for _, f := range []struct {
		opt  OptionalInt64
		what string
	}{
		{in.DataBytes, "a data limit"},
		{in.TimeSeconds, "a time limit"},
		{in.SessionTimeoutSeconds, "a re-login interval"},
		{in.IdleTimeoutSeconds, "an idle timeout"},
	} {
		if f.opt.Set && f.opt.Value != nil && *f.opt.Value <= 0 {
			return invalid("%s of zero is not unlimited; send null for unlimited", f.what)
		}
	}
	return nil
}

// mergedName folds the new names into the existing jsonb.
//
// Returns nil when neither name was sent, which the COALESCE above reads as
// "leave the column alone". An empty English name removes it rather than
// storing a blank, because the app falls back to Arabic on absence and shows
// an empty line on a blank.
func (in PackageEdit) mergedName(existing []byte) (any, error) {
	if in.NameAR == nil && in.NameEN == nil {
		return nil, nil
	}

	name := map[string]string{}
	_ = json.Unmarshal(existing, &name)

	if in.NameAR != nil {
		name["ar"] = *in.NameAR
	}
	if in.NameEN != nil {
		if *in.NameEN == "" {
			delete(name, "en")
		} else {
			name["en"] = *in.NameEN
		}
	}
	return json.Marshal(name)
}
