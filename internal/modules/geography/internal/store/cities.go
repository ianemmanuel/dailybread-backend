package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// Cities is Geography's City store (geography slice 11): a City is a locality
// with a name, an optional map centre and a status (Go ADR-0003 §2.3).
// Geography is the only writer of "City".
type Cities struct {
	q  *sqlc.Queries
	tx TxDB // nil when db cannot open a transaction (the writes then fail)
}

// NewCities reads through db, and writes through it when it can open a
// transaction (a pool, or a transaction in tests).
func NewCities(db DB) *Cities {
	c := &Cities{q: sqlc.New(db)}
	if t, ok := db.(TxDB); ok {
		c.tx = t
	}
	return c
}

// City is a city with its country, as read.
type City struct {
	ID, CountryID, CountryName, CountryCode, CountrySlug string
	Name, Status                                         string
	Latitude, Longitude                                  *float64
	CreatedByAdminID                                     string
	DeactivatedAt                                        *time.Time
	DeactivatedByAdminID, DeactivationReason             string
	DeactivatedByName                                    string
	CreatedAt                                            time.Time
	UpdatedAt                                            Version
}

func float(p pgtype.Float8) *float64 {
	if !p.Valid {
		return nil
	}
	return &p.Float64
}

func timePtr(p pgtype.Timestamp) *time.Time {
	if !p.Valid {
		return nil
	}
	t := p.Time.UTC()
	return &t
}

// CityFilter is the list's filters and window. Sort is "name" (the default) or
// "status"; Take 0 = every row.
type CityFilter struct {
	CountryID, Status, Search, Sort string
	Descending                      bool
	Skip, Take                      int
}

const allRows = 1 << 30

// List is a page of cities inside the scope and the total of the filter.
func (c *Cities) List(ctx context.Context, s Scope, f CityFilter) ([]City, int, error) {
	take := f.Take
	if take <= 0 {
		take = allRows
	}
	sc := scopeArgs(s)
	rows, err := c.q.CityList(ctx, sqlc.CityListParams{
		CountryID: f.CountryID, Status: f.Status, Search: f.Search, ScopeGlobal: sc.Global,
		ScopeCountryIds: sc.CountryIDs, ScopeMarketCountryIds: sc.MarketCountryIDs, Sort: f.Sort, Descending: f.Descending,
		Skip: int32(f.Skip), Take: int32(take),
	})
	if err != nil {
		return nil, 0, err
	}
	total, err := c.q.CityCount(ctx, sqlc.CityCountParams{
		CountryID: f.CountryID, Status: f.Status, Search: f.Search, ScopeGlobal: sc.Global,
		ScopeCountryIds: sc.CountryIDs, ScopeMarketCountryIds: sc.MarketCountryIDs,
	})
	if err != nil {
		return nil, 0, err
	}
	out := make([]City, len(rows))
	for i, r := range rows {
		out[i] = City{ID: r.ID, CountryID: r.CountryId, CountryName: r.CountryName, CountryCode: r.CountryCode,
			CountrySlug: r.CountrySlug, Name: r.Name, Status: r.Status, Latitude: float(r.Latitude), Longitude: float(r.Longitude),
			CreatedByAdminID: r.CreatedByAdminId.String, DeactivatedAt: timePtr(r.DeactivatedAt),
			DeactivatedByAdminID: r.DeactivatedByAdminId.String, DeactivationReason: r.DeactivationReason,
			DeactivatedByName: r.DeactivatedByName, CreatedAt: r.CreatedAt.Time.UTC(), UpdatedAt: r.UpdatedAt}
	}
	return out, int(total), nil
}

// scopeArgs makes the nil slices the queries' ANY(...) arguments need empty.
func scopeArgs(s Scope) Scope {
	if s.CountryIDs == nil {
		s.CountryIDs = []string{}
	}
	if s.MarketCountryIDs == nil {
		s.MarketCountryIDs = []string{}
	}
	if s.AreaIDs == nil {
		s.AreaIDs = []string{}
	}
	return s
}

// Get is one city; database.ErrNotFound when there is none. The caller
// applies the scope.
func (c *Cities) Get(ctx context.Context, id string) (City, error) {
	r, err := c.q.CityByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return City{}, database.ErrNotFound
	}
	if err != nil {
		return City{}, err
	}
	return City{ID: r.ID, CountryID: r.CountryId, CountryName: r.CountryName, CountryCode: r.CountryCode,
		CountrySlug: r.CountrySlug, Name: r.Name, Status: r.Status, Latitude: float(r.Latitude), Longitude: float(r.Longitude),
		CreatedByAdminID: r.CreatedByAdminId.String, DeactivatedAt: timePtr(r.DeactivatedAt),
		DeactivatedByAdminID: r.DeactivatedByAdminId.String, DeactivationReason: r.DeactivationReason,
		DeactivatedByName: r.DeactivatedByName, CreatedAt: r.CreatedAt.Time.UTC(), UpdatedAt: r.UpdatedAt}, nil
}

// CountryOf is a country a city may be created in; database.ErrNotFound when
// there is none.
type CityCountry struct{ ID, Name, Code, Slug string }

// Country reads the country a city is created in.
func (c *Cities) Country(ctx context.Context, id string) (CityCountry, error) {
	r, err := c.q.CityCountry(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return CityCountry{}, database.ErrNotFound
	}
	return CityCountry{ID: r.ID, Name: r.Name, Code: r.Code, Slug: r.Slug}, err
}

// CityTx is one City write's transaction.
type CityTx struct {
	q *sqlc.Queries
}

// ErrCountryInactive: the country a city is created in is not ACTIVE.
var ErrCountryInactive = errors.New("the country is not active")

// ErrNameTaken: another city of the country has the name, ignoring case.
var ErrNameTaken = errors.New("another city of this country has this name")

// Write runs fn in one transaction: the City write and its AuditLog row
// commit or roll back together.
func (c *Cities) Write(ctx context.Context, fn func(tx *CityTx) error) error {
	if c.tx == nil {
		return errors.New("geography: the city store was built without a transaction-capable DB")
	}
	return database.WithTx(ctx, c.tx, func(tx pgx.Tx) error { return fn(&CityTx{q: sqlc.New(tx)}) })
}

// RequireActiveCountry share-locks the country row and refuses (ErrCountryInactive)
// unless it is ACTIVE, so the check holds until this transaction commits.
func (t *CityTx) RequireActiveCountry(ctx context.Context, countryID string) error {
	status, err := t.q.CityCountryStatusShared(ctx, countryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return database.ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != "ACTIVE" {
		return ErrCountryInactive
	}
	return nil
}

// CheckName takes the country's name lock and refuses a name another city
// (not exceptID) already has, ignoring case.
func (t *CityTx) CheckName(ctx context.Context, countryID, name, exceptID string) error {
	if err := t.q.CityNameLock(ctx, countryID); err != nil {
		return err
	}
	taken, err := t.q.CityNameTaken(ctx, sqlc.CityNameTakenParams{CountryID: countryID, Name: name, ExceptID: exceptID})
	if err != nil {
		return err
	}
	if taken {
		return ErrNameTaken
	}
	return nil
}

func float8(p *float64) pgtype.Float8 {
	if p == nil {
		return pgtype.Float8{}
	}
	return pgtype.Float8{Float64: *p, Valid: true}
}

// Insert creates an ACTIVE city and returns its id.
func (t *CityTx) Insert(ctx context.Context, countryID, name string, lat, lng *float64, actorID string, now time.Time) (string, error) {
	return t.q.InsertCity(ctx, sqlc.InsertCityParams{CountryID: countryID, Name: name, Latitude: float8(lat),
		Longitude: float8(lng), CreatedByAdminID: pgtype.Text{String: actorID, Valid: true}, Now: ts(now)})
}

// Update changes the name and map centre that are set (nil keeps the value).
func (t *CityTx) Update(ctx context.Context, id string, expected Version, now time.Time, name *string, lat, lng *float64) error {
	return stale(t.q.UpdateCity(ctx, sqlc.UpdateCityParams{ID: id, Expected: expected, Now: ts(now),
		Name: text(name), Latitude: float8(lat), Longitude: float8(lng)}))
}

// Activate sets status ACTIVE. The deactivation facts live in the AuditLog
// (slice 12, D1): a reactivated city's are kept there as history.
func (t *CityTx) Activate(ctx context.Context, id string, expected Version, now time.Time) error {
	return stale(t.q.ActivateCity(ctx, sqlc.ActivateCityParams{ID: id, Expected: expected, Now: ts(now)}))
}

// Deactivate sets status INACTIVE. Who, when and why are the caller's
// "city.deactivated" AuditLog row in the same transaction (slice 12, D1).
func (t *CityTx) Deactivate(ctx context.Context, id string, expected Version, now time.Time) error {
	return stale(t.q.DeactivateCity(ctx, sqlc.DeactivateCityParams{ID: id, Expected: expected, Now: ts(now)}))
}

// Audit is the write's AuditLog row (entityType City).
func (t *CityTx) Audit(ctx context.Context, actorID, action, cityID string, changes, metadata any, at time.Time) error {
	enc := func(v any) ([]byte, error) {
		if v == nil {
			return nil, nil
		}
		return json.Marshal(v)
	}
	ch, err := enc(changes)
	if err != nil {
		return err
	}
	md, err := enc(metadata)
	if err != nil {
		return err
	}
	return t.q.InsertCityAudit(ctx, sqlc.InsertCityAuditParams{
		AdminUserID: pgtype.Text{String: actorID, Valid: true}, Action: action,
		EntityID: pgtype.Text{String: cityID, Valid: true}, Changes: ch, Metadata: md, CreatedAt: ts(at)})
}
