package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store/sqlc"
)

// FactsQuery is one point to evaluate (geography slice 8). Its evaluation
// country, whose restrictions apply (decision D1), is CountryID when set;
// else the placement country of the point at 1-based position CountryFrom
// in the same batch when > 0 (a destination judged with its outlet's
// country); else the point's own placement area's country.
type FactsQuery struct {
	Latitude, Longitude float64
	CountryID           string
	CountryFrom         int
}

// PlacedArea is the authorized, non-retired area that holds a point (the
// lowest id on a shared edge).
type PlacedArea struct {
	ID, CountryID, Name, PublicName, Slug, Timezone string
	OutletRegistrationEnabled                       bool
	ExternalPlatformDeliveryEnabled                 bool
	ExternalMerchantDeliveryEnabled                 bool
}

// PlacedZone is the non-retired zone of the placed area that holds the
// point (drafts included; the lowest id if several do).
type PlacedZone struct {
	ID, Name, PublicName                                            string
	Active                                                          bool // activated (a non-retired zone is DRAFT or ACTIVE)
	Ordering, PlatformDelivery, MerchantDelivery, Pickup, MealPlans bool
}

// EvalCountry is the evaluation country's gates.
type EvalCountry struct {
	ID, Name, Code, Status                                 string
	ReadyForMerchantOnboarding, ReadyForCustomerOperations bool
}

// Blocks is the union of the applicable restrictions' effects.
type Blocks struct {
	Registration, Ordering, PlatformDelivery, MerchantDelivery, Pickup bool
}

// AppliedRestriction is one restriction that applies at a point (for the
// admin check only; never sent to Express).
type AppliedRestriction struct {
	ID, TargetKind, TargetID, Category, Reason                 string
	BlocksRegistration, BlocksOrdering, BlocksPlatformDelivery bool
	BlocksMerchantDelivery, BlocksPickup                       bool
	StartsAt                                                   time.Time
	EndsAt                                                     *time.Time
}

// Facts is what lies at one point, read in one statement with the rest of
// its batch.
type Facts struct {
	Area         *PlacedArea  // nil: in no authorized area
	Zone         *PlacedZone  // nil: in no non-retired zone of Area
	Country      *EvalCountry // nil: no evaluation country (or an unknown CountryID)
	Blocks       Blocks
	Restrictions []AppliedRestriction
}

// Policy reads the evaluation facts.
type Policy struct{ q *sqlc.Queries }

// NewPolicy reads through db.
func NewPolicy(db DB) *Policy { return &Policy{q: sqlc.New(db)} }

// Facts returns the facts of every point at the instant at, in input order,
// from one read-only statement.
func (p *Policy) Facts(ctx context.Context, at time.Time, points []FactsQuery) ([]Facts, error) {
	n := len(points)
	arg := sqlc.EvaluationFactsParams{
		At:   pgtype.Timestamp{Time: at.UTC(), Valid: true},
		Lngs: make([]float64, n), Lats: make([]float64, n), CountryIds: make([]string, n), CountryFrom: make([]int32, n),
	}
	for i, q := range points {
		arg.Lngs[i], arg.Lats[i], arg.CountryIds[i], arg.CountryFrom[i] = q.Longitude, q.Latitude, q.CountryID, int32(q.CountryFrom) //nolint:gosec // batch positions are small
	}
	rows, err := p.q.EvaluationFacts(ctx, arg)
	if err != nil {
		return nil, err
	}
	if len(rows) != n {
		return nil, fmt.Errorf("evaluation facts: %d rows for %d points", len(rows), n)
	}
	out := make([]Facts, n)
	for i, r := range rows {
		if int(r.Ord) != i+1 {
			return nil, fmt.Errorf("evaluation facts: row %d has ord %d", i+1, r.Ord)
		}
		f, err := factsFrom(r)
		if err != nil {
			return nil, err
		}
		out[i] = f
	}
	return out, nil
}

func factsFrom(r sqlc.EvaluationFactsRow) (Facts, error) {
	f := Facts{Blocks: Blocks{Registration: r.BlocksRegistration, Ordering: r.BlocksOrdering,
		PlatformDelivery: r.BlocksPlatformDelivery, MerchantDelivery: r.BlocksMerchantDelivery, Pickup: r.BlocksPickup}}
	if r.AreaId != "" {
		f.Area = &PlacedArea{ID: r.AreaId, CountryID: r.AreaCountryId, Name: r.AreaName, PublicName: r.AreaPublicName,
			Slug: r.AreaSlug, Timezone: r.AreaTimezone, OutletRegistrationEnabled: r.AreaRegistration,
			ExternalPlatformDeliveryEnabled: r.AreaExtPlatform, ExternalMerchantDeliveryEnabled: r.AreaExtMerchant}
	}
	if r.ZoneId != "" {
		f.Zone = &PlacedZone{ID: r.ZoneId, Name: r.ZoneName, PublicName: r.ZonePublicName, Active: r.ZoneActive,
			Ordering: r.ZoneOrdering, PlatformDelivery: r.ZonePlatform, MerchantDelivery: r.ZoneMerchant,
			Pickup: r.ZonePickup, MealPlans: r.ZoneMealPlans}
	}
	if r.EvalCountryId != "" {
		f.Country = &EvalCountry{ID: r.EvalCountryId, Name: r.EvalCountryName, Code: r.EvalCountryCode,
			Status: r.EvalCountryStatus, ReadyForMerchantOnboarding: r.EvalCountryMerchantReady,
			ReadyForCustomerOperations: r.EvalCountryCustomerReady}
	}
	var rs []struct {
		ID                     string  `json:"id"`
		TargetKind             string  `json:"targetKind"`
		TargetID               *string `json:"targetId"`
		Category               string  `json:"category"`
		Reason                 string  `json:"reason"`
		BlocksRegistration     bool    `json:"blocksRegistration"`
		BlocksOrdering         bool    `json:"blocksOrdering"`
		BlocksPlatformDelivery bool    `json:"blocksPlatformDelivery"`
		BlocksMerchantDelivery bool    `json:"blocksMerchantDelivery"`
		BlocksPickup           bool    `json:"blocksPickup"`
		StartsAt               string  `json:"startsAt"`
		EndsAt                 *string `json:"endsAt"`
	}
	if err := json.Unmarshal(r.Restrictions, &rs); err != nil {
		return Facts{}, fmt.Errorf("evaluation facts: restrictions: %w", err)
	}
	for _, x := range rs {
		a := AppliedRestriction{ID: x.ID, TargetKind: x.TargetKind, Category: x.Category, Reason: x.Reason,
			BlocksRegistration: x.BlocksRegistration, BlocksOrdering: x.BlocksOrdering,
			BlocksPlatformDelivery: x.BlocksPlatformDelivery, BlocksMerchantDelivery: x.BlocksMerchantDelivery,
			BlocksPickup: x.BlocksPickup}
		if x.TargetID != nil {
			a.TargetID = *x.TargetID
		}
		var err error
		if a.StartsAt, err = jsonbTime(x.StartsAt); err != nil {
			return Facts{}, err
		}
		if x.EndsAt != nil {
			t, err := jsonbTime(*x.EndsAt)
			if err != nil {
				return Facts{}, err
			}
			a.EndsAt = &t
		}
		f.Restrictions = append(f.Restrictions, a)
	}
	return f, nil
}

// jsonbTime parses a TIMESTAMP(3) as to_jsonb writes it (UTC, no zone).
func jsonbTime(s string) (time.Time, error) {
	t, err := time.ParseInLocation("2006-01-02T15:04:05.999999", s, time.UTC)
	if err != nil {
		return time.Time{}, fmt.Errorf("evaluation facts: time %q: %w", s, err)
	}
	return t, nil
}

// TakesMerchants is the country gate for merchant onboarding.
func (p *Policy) TakesMerchants(ctx context.Context, countryID string) (bool, error) {
	return p.q.CountryTakesMerchants(ctx, countryID)
}
