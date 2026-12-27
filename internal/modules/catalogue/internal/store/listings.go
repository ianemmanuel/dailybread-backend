package store

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
)

// SellableListings counts, per outlet, the listings a customer could be shown;
// an outlet with none is absent. Read on db.
func SellableListings(ctx context.Context, db DB, outletIDs []string) (map[string]int, error) {
	rows, err := sqlc.New(db).SellableListings(ctx, outletIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.OutletId] = int(r.Listings)
	}
	return out, nil
}

// OutletCuisines are the ids of the cuisines of what each outlet lists.
func OutletCuisines(ctx context.Context, db DB, outletIDs []string) (map[string][]string, error) {
	rows, err := sqlc.New(db).OutletCuisines(ctx, outletIDs)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, r := range rows {
		out[r.OutletId] = append(out[r.OutletId], r.CuisineId)
	}
	return out, nil
}
