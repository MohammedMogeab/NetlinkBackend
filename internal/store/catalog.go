package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/MohammedMogeab/NetlinkBackend/internal/catalog"
)

// Catalog is the PostgreSQL side of what NetLink sells.
type Catalog struct{ p *Postgres }

func (p *Postgres) Catalog() *Catalog { return &Catalog{p: p} }

const packageColumns = `
	id, name, price_minor, currency, region,
	data_limit_bytes, time_limit_seconds, validity_seconds,
	upload_bps, download_bps,
	session_timeout_seconds, idle_timeout_seconds,
	is_active, COALESCE(badge,''), COALESCE(icon_type,''), sort_order`

func scanPackage(row pgx.Row) (catalog.Package, error) {
	var (
		p      catalog.Package
		nameJS []byte
		region *string
	)

	err := row.Scan(
		&p.ID, &nameJS, &p.Price.Amount, &p.Price.Currency, &region,
		&p.DataLimitBytes, &p.TimeLimitSeconds, &p.ValiditySeconds,
		&p.UploadBps, &p.DownloadBps,
		&p.SessionTimeoutSeconds, &p.IdleTimeoutSeconds,
		&p.IsActive, &p.Badge, &p.IconType, &p.SortOrder,
	)
	if err != nil {
		return catalog.Package{}, err
	}

	if region != nil {
		p.Region = *region
	}
	if err := json.Unmarshal(nameJS, &p.Name); err != nil {
		return catalog.Package{}, err
	}
	return p, nil
}

// ActivePackages returns what is on sale, for a region.
//
// A package with no region is national and is offered everywhere. That is
// what makes regional pricing possible later without a migration: add a
// row with a region and it takes precedence for customers there.
func (c *Catalog) ActivePackages(ctx context.Context, region string) ([]catalog.Package, error) {
	const q = `
		SELECT ` + packageColumns + `
		FROM packages
		WHERE is_active
		  AND (region IS NULL OR region = NULLIF($1,''))
		ORDER BY sort_order, price_minor`

	rows, err := c.p.db.Query(ctx, q, region)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []catalog.Package
	for rows.Next() {
		p, err := scanPackage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (c *Catalog) PackageByID(ctx context.Context, id uuid.UUID) (catalog.Package, error) {
	const q = `SELECT ` + packageColumns + ` FROM packages WHERE id = $1`

	p, err := scanPackage(c.p.db.QueryRow(ctx, q, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return catalog.Package{}, catalog.ErrNotFound
	}
	return p, err
}
