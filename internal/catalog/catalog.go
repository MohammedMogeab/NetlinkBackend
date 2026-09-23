// Package catalog is what NetLink sells.
//
// Three independent limits, any of which ends a card: total data, cumulative
// connected time, and wall-clock validity. They are three different counters
// and either of the first two can run out before the third.
//
// A nil limit means unlimited. Zero means zero. That distinction is the fix
// for the monthly package, where data_limit_bytes = 0 was read as "no data
// left" instead of "no limit".
package catalog

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

var ErrNotFound = errors.New("package not found")

// Money is an integer in minor units plus a currency.
//
// API.md section 1.2: never a float, never a formatted string. 150000 is
// 1500.00 YER. Floats lose fractions of a rial in ways that only show up
// when somebody reconciles a month of sales.
type Money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

// Package is one sellable unit of internet.
type Package struct {
	ID   uuid.UUID
	Name map[string]string // by locale: "ar", "en"

	Price          Money
	WholesalePrice *Money // suppliers only; omitted entirely for everyone else
	Region         string

	// nil means unlimited. Zero is not a valid limit and the database
	// refuses it, so zero can never be mistaken for "no limit".
	DataLimitBytes   *int64
	TimeLimitSeconds *int64
	ValiditySeconds  int64

	UploadBps   int64
	DownloadBps int64

	// Session rules, decided per package. What the right value is depends on
	// what the router can enforce on its own: with a data limit it holds
	// Mikrotik-Total-Limit and enforces that itself, so a long session
	// timeout costs nothing. An unlimited package gives it nothing to
	// enforce, so the timeout is the only control left.
	SessionTimeoutSeconds *int64
	IdleTimeoutSeconds    *int64

	IsActive  bool
	Badge     string
	IconType  string
	SortOrder int
}

// Unlimited reports whether this package has no data limit at all.
func (p Package) Unlimited() bool { return p.DataLimitBytes == nil }

// NameFor returns the name in the requested locale, falling back to Arabic
// and then to whatever exists.
//
// Arabic is the primary language, so it is the fallback rather than English.
func (p Package) NameFor(locale string) string {
	if n, ok := p.Name[locale]; ok && n != "" {
		return n
	}
	if n, ok := p.Name["ar"]; ok && n != "" {
		return n
	}
	for _, n := range p.Name {
		if n != "" {
			return n
		}
	}
	return ""
}

// Store is what the catalog needs from the database.
type Store interface {
	ActivePackages(ctx context.Context, region string) ([]Package, error)
	PackageByID(ctx context.Context, id uuid.UUID) (Package, error)
}

type Service struct{ store Store }

func NewService(store Store) *Service { return &Service{store: store} }

// List returns what this caller may buy.
//
// Packages the caller cannot buy are left out rather than shown disabled.
// SRS FR-PKG-07: a customer who cannot see a package does not ask why it is
// greyed out.
//
// wholesale is only true for a supplier. API.md section 5.1 says the
// wholesale price must be omitted entirely for everyone else, not zeroed —
// a zero would be rendered as a real price.
func (s *Service) List(ctx context.Context, region string, wholesale bool) ([]Package, error) {
	out, err := s.store.ActivePackages(ctx, region)
	if err != nil {
		return nil, err
	}

	if !wholesale {
		for i := range out {
			out[i].WholesalePrice = nil
		}
	}
	return out, nil
}

// Get returns one package.
//
// A package that has been withdrawn is reported as not found. It is not
// buyable, and saying so plainly is better than returning something the app
// then has to decide how to hide.
func (s *Service) Get(ctx context.Context, id uuid.UUID, wholesale bool) (Package, error) {
	p, err := s.store.PackageByID(ctx, id)
	if err != nil {
		return Package{}, err
	}
	if !p.IsActive {
		return Package{}, ErrNotFound
	}
	if !wholesale {
		p.WholesalePrice = nil
	}
	return p, nil
}
