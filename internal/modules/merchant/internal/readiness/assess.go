package readiness

import (
	"context"
	"errors"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/trading"
)

// ErrNoOutlet: no such outlet, or it is deleted.
var ErrNoOutlet = errors.New("merchant: no such outlet")

// Assessor gathers an outlet's facts from their owners and judges them.
type Assessor struct {
	Trading    *trading.Service
	Compliance ports.Compliance
	Finance    ports.Finance
}

// Assessment is an outlet's readiness with the facts behind it.
type Assessment struct {
	Facts
	Result
}

// Assess reads everything on db: activation asks inside its own transaction,
// holding the outlet. A fact that cannot be read is an error, never readiness.
func (a *Assessor) Assess(ctx context.Context, db store.DB, outletID string, at time.Time) (Assessment, error) {
	o, ok, err := a.Trading.Outlet(ctx, db, outletID, at)
	if err != nil {
		return Assessment{}, err
	}
	if !ok {
		return Assessment{}, ErrNoOutlet
	}
	return a.Of(ctx, db, o, at)
}

// Of assesses an outlet whose trading is already read.
func (a *Assessor) Of(ctx context.Context, db store.DB, o trading.Outlet, at time.Time) (Assessment, error) {
	f := Facts{Outlet: o}
	var err error
	if a.Compliance == nil {
		return Assessment{}, &trading.Unavailable{Of: "compliance", Err: trading.ErrNotWired}
	}
	if f.Clearance, err = a.Compliance.Clearance(ctx, db, o.ID, at); err != nil {
		return Assessment{}, &trading.Unavailable{Of: "compliance", Err: err}
	}
	if a.Finance == nil {
		return Assessment{}, &trading.Unavailable{Of: "finance", Err: trading.ErrNotWired}
	}
	fin, err := a.Finance.Prerequisites(ctx, db, []string{o.MerchantID})
	if err != nil {
		return Assessment{}, &trading.Unavailable{Of: "finance", Err: err}
	}
	f.Finance = fin[o.MerchantID]
	if f.Country, err = a.Trading.Geography.CountryRules(ctx, db, o.CountryID); err != nil {
		return Assessment{}, &trading.Unavailable{Of: "geography", Err: err}
	}
	rows, err := sqlc.New(db).MatchingReadinessPolicies(ctx, sqlc.MatchingReadinessPoliciesParams{
		CountryID: o.CountryID, CityID: store.Text(o.CityID), MerchantTypeID: store.Text(o.MerchantTypeID), OperatingFormatID: store.Text(o.FormatID)})
	if err != nil {
		return Assessment{}, err
	}
	stated := make([]Stated, len(rows))
	for i, r := range rows {
		stated[i] = Stated{Activation: r.Activation.String, Finance: r.Finance.String, Catalogue: r.Catalogue.String, Inspection: r.Inspection.String}
	}
	f.Policy = Resolve(stated)
	return Assessment{Facts: f, Result: Check(f)}, nil
}
