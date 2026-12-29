package store

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
)

// Listable are the ids of the offerings a customer could be shown at each outlet
// (ListableOfferings, the one rule); an outlet with none is absent. Read on db.
func Listable(ctx context.Context, db DB, outletIDs []string) (map[string][]string, error) {
	rows, err := sqlc.New(db).ListableOfferings(ctx, outletIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(rows))
	for _, r := range rows {
		out[r.OutletId] = r.Offerings
	}
	return out, nil
}

// SellableListings counts, per outlet, the listings a customer could be shown;
// an outlet with none is absent. Read on db.
func SellableListings(ctx context.Context, db DB, outletIDs []string) (map[string]int, error) {
	all, err := Listable(ctx, db, outletIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(all))
	for id, listed := range all {
		out[id] = len(listed)
	}
	return out, nil
}

// OutletCuisines are the ids of the cuisines of what each outlet lists.
func OutletCuisines(ctx context.Context, db DB, outletIDs []string) (map[string][]string, error) {
	all, err := Listable(ctx, db, outletIDs)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, listed := range all {
		ids = append(ids, listed...)
	}
	rows, err := sqlc.New(db).CuisinesOfOfferings(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, r := range rows {
		out[r.OutletId] = append(out[r.OutletId], r.CuisineId)
	}
	return out, nil
}
