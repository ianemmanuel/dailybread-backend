package store

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store/sqlc"
)

// Located is a point with the caller's id for it (an outlet id supplied by
// Merchant Management; Geography never reads Outlet).
type Located struct {
	ID                  string
	Latitude, Longitude float64
}

func located(ps []Located) (ids []string, lats, lngs []float64) {
	ids, lats, lngs = make([]string, len(ps)), make([]float64, len(ps)), make([]float64, len(ps))
	for i, p := range ps {
		ids[i], lats[i], lngs[i] = p.ID, p.Latitude, p.Longitude
	}
	return ids, lats, lngs
}

// MerchantCity is an ACTIVE city a merchant may give as an outlet's locality.
type MerchantCity struct {
	ID, Name string
	Code     *string
}

// CoverageArea is an authorized, non-retired area as a merchant sees it.
type CoverageArea struct {
	ID, PublicName            string
	Boundaries                []byte // GeoJSON as stored
	OutletRegistrationEnabled bool
}

// MerchantGeo reads what the merchant geography routes and the outlets-outside
// list need (slice 9).
type MerchantGeo struct{ q *sqlc.Queries }

// NewMerchantGeo reads through db.
func NewMerchantGeo(db DB) *MerchantGeo { return &MerchantGeo{q: sqlc.New(db)} }

// Cities lists a country's ACTIVE cities by name.
func (m *MerchantGeo) Cities(ctx context.Context, countryID string) ([]MerchantCity, error) {
	rows, err := m.q.MerchantCities(ctx, countryID)
	if err != nil {
		return nil, err
	}
	out := make([]MerchantCity, len(rows))
	for i, r := range rows {
		out[i] = MerchantCity{ID: r.ID, Name: r.Name}
		if r.Code.Valid {
			c := r.Code.String
			out[i].Code = &c
		}
	}
	return out, nil
}

// CoverageAreas lists a country's authorized, non-retired areas.
func (m *MerchantGeo) CoverageAreas(ctx context.Context, countryID string) ([]CoverageArea, error) {
	rows, err := m.q.CoverageAreas(ctx, countryID)
	if err != nil {
		return nil, err
	}
	out := make([]CoverageArea, len(rows))
	for i, r := range rows {
		out[i] = CoverageArea{ID: r.ID, PublicName: r.PublicName, Boundaries: r.Boundaries,
			OutletRegistrationEnabled: r.OutletRegistrationEnabled}
	}
	return out, nil
}

// OutsideEveryArea returns the ids of the points no authorized, non-retired
// area covers, sorted.
func (m *MerchantGeo) OutsideEveryArea(ctx context.Context, ps []Located) ([]string, error) {
	return outsideEveryArea(ctx, m.q, ps)
}

// CoveredByArea returns the ids of the points area id's current boundary
// covers, sorted. Inside the area write, before the change.
func (t *AreaTx) CoveredByArea(ctx context.Context, id string, ps []Located) ([]string, error) {
	if len(ps) == 0 {
		return []string{}, nil
	}
	ids, lats, lngs := located(ps)
	out, err := t.q.PointsCoveredByArea(ctx, sqlc.PointsCoveredByAreaParams{Ids: ids, AreaID: id, Lats: lats, Lngs: lngs})
	if out == nil {
		out = []string{}
	}
	return out, err
}

// OutsideEveryArea is MerchantGeo.OutsideEveryArea inside the area write,
// after the change.
func (t *AreaTx) OutsideEveryArea(ctx context.Context, ps []Located) ([]string, error) {
	return outsideEveryArea(ctx, t.q, ps)
}

func outsideEveryArea(ctx context.Context, q *sqlc.Queries, ps []Located) ([]string, error) {
	if len(ps) == 0 {
		return []string{}, nil
	}
	ids, lats, lngs := located(ps)
	out, err := q.PointsOutsideEveryArea(ctx, sqlc.PointsOutsideEveryAreaParams{Ids: ids, Lats: lats, Lngs: lngs})
	if out == nil {
		out = []string{}
	}
	return out, err
}

// CountryIDs lists every country.
func (m *MerchantGeo) CountryIDs(ctx context.Context) ([]string, error) {
	return m.q.AllCountryIDs(ctx)
}
