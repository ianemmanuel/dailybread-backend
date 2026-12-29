package shelf

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
)

// PricedItem is an item of a merchant with its list prices.
type PricedItem struct {
	ID            string
	PriceMinor    int // its own
	TaxCategoryID string
	Offerings     []PricedOffering
}

// PricedOffering is an outlet's list price of it.
type PricedOffering struct {
	ID, OutletID string
	PriceMinor   int
}

// PricedItems reads the merchant's items.
func PricedItems(ctx context.Context, db store.DB, merchantID string, ids []string) ([]PricedItem, error) {
	items, err := core.Load(ctx, sqlc.New(db), ids)
	if err != nil {
		return nil, err
	}
	out := []PricedItem{}
	for _, id := range ids {
		for _, i := range items {
			if i.Row.ID != id || i.Row.MerchantId != merchantID {
				continue
			}
			x := PricedItem{ID: id, PriceMinor: int(i.Row.BasePriceMinor), TaxCategoryID: i.Row.TaxCategoryId.String, Offerings: []PricedOffering{}}
			for _, o := range i.Offerings {
				x.Offerings = append(x.Offerings, PricedOffering{o.ID, o.OutletId, core.RuleOf(o).List(x.PriceMinor)})
			}
			out = append(out, x)
		}
	}
	return out, nil
}

// OutletOf is the outlet an offering is at; "" when there is none.
func OutletOf(ctx context.Context, db store.DB, offeringID string) (string, error) {
	rows, err := sqlc.New(db).OfferingsByID(ctx, []string{offeringID})
	if err != nil || len(rows) == 0 {
		return "", err
	}
	return rows[0].OutletId, nil
}

// Cuisines names cuisines, by id.
func Cuisines(ctx context.Context, db store.DB, ids []string) (map[string]Tag, error) {
	rows, err := sqlc.New(db).CuisinesByID(ctx, ids)
	out := make(map[string]Tag, len(rows))
	for _, c := range rows {
		out[c.ID] = Tag{c.ID, c.Name, c.Slug}
	}
	return out, err
}

// DietaryTags names dietary tags, by id.
func DietaryTags(ctx context.Context, db store.DB, ids []string) (map[string]Tag, error) {
	rows, err := sqlc.New(db).DietaryTagsByID(ctx, ids)
	out := make(map[string]Tag, len(rows))
	for _, t := range rows {
		out[t.ID] = Tag{t.ID, t.Name, t.Slug}
	}
	return out, err
}
