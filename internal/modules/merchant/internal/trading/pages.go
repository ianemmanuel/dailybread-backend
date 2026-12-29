package trading

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
)

// Page is what customers read about an outlet beside its profile.
type Page struct {
	AddressLine1        string
	Neighborhood, Phone *string
	Rating              float64
	Reviews             int
	Featured            bool
	// DeliveryRadiusKm is what the merchant chose; what it means is Delivery's.
	DeliveryRadiusKm *float64
	// DeliveryFeeMinor and MinimumOrderMinor: nil is "not set", which is not zero.
	DeliveryFeeMinor, MinimumOrderMinor *int
	DietaryTagIDs                       []string // what the merchant says of itself
}

// Pages are those of outlets, by outlet id.
func Pages(ctx context.Context, db store.DB, ids []string) (map[string]Page, error) {
	rows, err := sqlc.New(db).OutletPages(ctx, ids)
	out := make(map[string]Page, len(rows))
	for _, r := range rows {
		p := Page{AddressLine1: r.AddressLine1, Rating: r.Ratings, Reviews: int(r.TotalReviews), Featured: r.IsFeatured, DietaryTagIDs: r.DietaryTagIds}
		if r.Neighborhood.Valid {
			p.Neighborhood = &r.Neighborhood.String
		}
		if r.Phone.Valid {
			p.Phone = &r.Phone.String
		}
		if r.DeliveryRadius.Valid {
			p.DeliveryRadiusKm = &r.DeliveryRadius.Float64
		}
		if r.DeliveryFeeMinor.Valid {
			n := int(r.DeliveryFeeMinor.Int32)
			p.DeliveryFeeMinor = &n
		}
		if r.MinimumOrderMinor.Valid {
			n := int(r.MinimumOrderMinor.Int32)
			p.MinimumOrderMinor = &n
		}
		out[r.ID] = p
	}
	return out, err
}
