// Package market is which outlets a customer may be offered, with everything a
// customer is shown of them: the one answer behind the feeds, an outlet's page, an
// item's page and a quote. It decides nothing itself:
//
//	may it trade, is it open, what it presents    Merchant Management
//	what it sells, and what can be had            Catalogue
//	does it deliver to a point                    Delivery & Fulfilment
//	where a point is, which markets there are     Geography
//
// Everything of one answer is read in one snapshot (Read).
package market

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/delivery"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/promotions"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/tax"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// DB is a caller's connection.
type DB = geography.DB

// Pool begins the snapshots.
type Pool interface {
	BeginTx(ctx context.Context, o pgx.TxOptions) (pgx.Tx, error)
}

// Media signs the links to a merchant's own pictures, which are private.
type Media interface {
	PresignGet(ctx context.Context, key string) (string, error)
}

// Sources are the modules asked.
type Sources struct {
	Merchants  *merchant.Module
	Catalogue  *catalogue.Module
	Geography  *geography.Module
	Customers  *customer.Module
	Delivery   *delivery.Module
	Promotions *promotions.Module
	Tax        *tax.Module
	Media      Media // nil: no pictures
	Pool       Pool
	Now        func() time.Time
}

// Clock is now, to the millisecond the database keeps.
func (s *Sources) Clock() time.Time {
	at := time.Now()
	if s.Now != nil {
		at = s.Now()
	}
	return at.UTC().Truncate(time.Millisecond)
}

// Read runs a read in one snapshot: a menu published, or a price changed, while it
// runs is either wholly in the answer or not at all.
func (s *Sources) Read(ctx context.Context, fn func(db DB) error) error {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	return fn(tx)
}

// Outlet is one a customer may be offered.
type Outlet struct {
	merchant.OutletTrading
	Page    merchant.OutletPage
	Profile merchant.OutletProfile
	Shelf   catalogue.Shelf
	// Reach is set where there is a point to deliver to.
	Reach *delivery.Reach
}

// DisplayName is what customers know it by; its own name is the branch's.
func (o Outlet) DisplayName() string {
	if o.Profile.DisplayName != nil {
		return *o.Profile.DisplayName
	}
	return o.Name
}

// Estimate is how long bringing its food takes; nil without a point.
func (o Outlet) Estimate() *Estimate {
	if o.Reach == nil {
		return nil
	}
	slowest := 0
	for _, i := range o.Shelf.Items {
		if i.PrepTimeMinutes != nil {
			slowest = max(slowest, *i.PrepTimeMinutes)
		}
	}
	from, to := delivery.Estimate(o.Reach.Meters, slowest)
	return &Estimate{from, to}
}

// Estimate is a range of minutes.
type Estimate struct {
	MinMinutes int `json:"minMinutes"`
	MaxMinutes int `json:"maxMinutes"`
}

// City is a market as customers are told it.
type City struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Slug     string `json:"slug"`
	Timezone string `json:"timezone"`
}

// City is the market the outlet trades in.
func (o Outlet) City() City {
	return City{o.Place.Area.ID, o.Place.Area.PublicName, o.Place.AreaSlug, o.Timezone}
}

// shown leaves out what no customer is offered. Why is nobody's business here.
func shown(all []merchant.OutletTrading) []merchant.OutletTrading {
	out := all[:0:0]
	for _, o := range all {
		if o.Operational() && o.Place.Area != nil {
			out = append(out, o)
		}
	}
	return out
}

// In is every outlet a customer is offered in a market, open or not.
func (s *Sources) In(ctx context.Context, db DB, m geography.Market, now time.Time) ([]Outlet, error) {
	found, cut, err := s.Merchants.SellableOutlets(ctx, db, merchant.SellableWhere{CountryID: m.CountryID, MarketID: m.ID}, now)
	if err != nil {
		return nil, err
	}
	warn(ctx, cut, "market "+m.ID)
	return s.dress(ctx, db, shown(found), nil, catalogue.ShelfAsk{At: now, Feed: true})
}

// Reaching is every outlet that delivers to a point.
func (s *Sources) Reaching(ctx context.Context, db DB, to delivery.Point, now time.Time) ([]Outlet, error) {
	box := merchant.SellableBox(delivery.Around(to))
	found, cut, err := s.Merchants.SellableOutlets(ctx, db, merchant.SellableWhere{Box: &box}, now)
	if err != nil {
		return nil, err
	}
	warn(ctx, cut, "around a point")
	return s.dress(ctx, db, shown(found), &to, catalogue.ShelfAsk{At: now, Feed: true})
}

func warn(ctx context.Context, cut bool, where string) {
	if cut {
		logger.FromContext(ctx).Warn("storefront: more outlets than one feed weighs; the rest were left out", "where", where)
	}
}

// One is one outlet, for an order had at at (now, or later). It must be one a
// customer is offered now; whether it takes orders is judged at at. nil when a
// customer may not be offered it. offerings narrows what is read of its shelf.
func (s *Sources) One(ctx context.Context, db DB, id string, offerings []string, now, at time.Time) (*Outlet, error) {
	found, err := s.Merchants.OutletTrading(ctx, db, []string{id}, now)
	if err != nil {
		return nil, err
	}
	if found = shown(found); len(found) == 0 {
		return nil, nil
	}
	if !at.Equal(now) {
		then, err := s.Merchants.OutletTrading(ctx, db, []string{id}, at)
		if err != nil {
			return nil, err
		}
		if len(then) == 0 {
			return nil, nil
		}
		found[0].State = then[0].State
		found[0].AcceptingOrders = then[0].AcceptingOrders && then[0].Operational()
	}
	all, err := s.dress(ctx, db, found, nil, catalogue.ShelfAsk{At: at, Offerings: offerings})
	if err != nil {
		return nil, err
	}
	return &all[0], nil
}

// Bring sets whether the outlet delivers to a point at at.
func (s *Sources) Bring(ctx context.Context, db DB, o *Outlet, to delivery.Point, at time.Time) error {
	r, err := s.Delivery.Reach(ctx, db, to, []delivery.Outlet{from(*o)}, at)
	if err != nil {
		return err
	}
	o.Reach = &r[0]
	return nil
}

func from(o Outlet) delivery.Outlet {
	return delivery.Outlet{ID: o.ID, Point: delivery.Point{Latitude: o.Latitude, Longitude: o.Longitude}, RadiusKm: o.Page.DeliveryRadiusKm}
}

// dress adds what is shown of the outlets; with a point, only those that deliver
// there are kept.
func (s *Sources) dress(ctx context.Context, db DB, found []merchant.OutletTrading, to *delivery.Point, ask catalogue.ShelfAsk) ([]Outlet, error) {
	if len(found) == 0 {
		return nil, nil
	}
	ids := make([]string, len(found))
	for i, o := range found {
		ids[i] = o.ID
	}
	pages, err := s.Merchants.OutletPages(ctx, db, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Outlet, len(found))
	for i, o := range found {
		out[i] = Outlet{OutletTrading: o, Page: pages[o.ID]}
	}
	if to != nil {
		places := make([]delivery.Outlet, len(out))
		for i, o := range out {
			places[i] = from(o)
		}
		reach, err := s.Delivery.Reach(ctx, db, *to, places, ask.At)
		if err != nil {
			return nil, err
		}
		near := out[:0:0]
		for i, o := range out {
			if reach[i].Delivers {
				o.Reach = &reach[i]
				near = append(near, o)
			}
		}
		out = near
	}
	trading := make([]merchant.OutletTrading, len(out))
	for i, o := range out {
		trading[i] = o.OutletTrading
		ask.Places = append(ask.Places, catalogue.ShelfPlace{ID: o.ID, Timezone: o.Timezone, Open: o.Schedule.Week()})
	}
	profiles, err := s.Merchants.OutletProfiles(ctx, db, trading)
	if err != nil {
		return nil, err
	}
	shelves, err := s.Catalogue.Shelves(ctx, db, ask)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Profile, out[i].Shelf = profiles[out[i].ID], shelves[out[i].ID]
	}
	return out, nil
}

// Picture is a link to one of a merchant's own pictures; nil when there is none,
// or it cannot be signed: a page does not fail for a picture.
func (s *Sources) Picture(ctx context.Context, key *string) *string {
	if key == nil || *key == "" || s.Media == nil {
		return nil
	}
	url, err := s.Media.PresignGet(ctx, *key)
	if err != nil {
		logger.FromContext(ctx).Warn("storefront: a picture could not be signed", "err", err)
		return nil
	}
	return &url
}

// ErrNoOutlet is the answer for an outlet that customers are not offered: the same
// as for one that never was.
var ErrNoOutlet = httpx.NewError(http.StatusNotFound, "OUTLET_NOT_FOUND", "Restaurant not found.")

// Market is one by its slug.
func (s *Sources) Market(ctx context.Context, db DB, slug string) (geography.Market, error) {
	m, err := s.Geography.MarketBySlug(ctx, db, slug)
	if errors.Is(err, geography.ErrNoMarket) {
		return m, httpx.NewError(http.StatusNotFound, "CITY_NOT_FOUND", "We do not have a market for that city.")
	}
	return m, err
}
