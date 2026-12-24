package profiles

import (
	"context"
	"slices"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
)

type loaded struct {
	merchant Merchant
	override Override
	version  *time.Time // of the override; nil without one
}

// loadAll reads what outlets inherit and what they override. of is outlet id to
// merchant id; every outlet asked about is present.
func loadAll(ctx context.Context, q *sqlc.Queries, of map[string]string) (map[string]loaded, error) {
	outlets, merchants := make([]string, 0, len(of)), []string{}
	for id, m := range of {
		outlets = append(outlets, id)
		if !slices.Contains(merchants, m) {
			merchants = append(merchants, m)
		}
	}
	facts, err := q.MerchantProfileFacts(ctx, merchants)
	if err != nil {
		return nil, err
	}
	brand := make(map[string]Merchant, len(facts))
	for _, p := range facts {
		name := p.DisplayName
		brand[p.MerchantId] = Merchant{CategoryIDs: p.CategoryIds, CuisineIDs: p.CuisineIds,
			Fields: Fields{DisplayName: &name, Tagline: text(p.Tagline), Description: text(p.Description),
				PublicEmail: text(p.PublicEmail), PublicPhone: text(p.PublicPhone), LogoKey: text(p.LogoStorageKey), CoverKey: text(p.CoverStorageKey)}}
	}
	out := make(map[string]loaded, len(of))
	for id, m := range of {
		out[id] = loaded{merchant: brand[m]}
	}
	own, err := q.OutletProfilesOf(ctx, outlets)
	if err != nil {
		return nil, err
	}
	for _, p := range own {
		l, t := out[p.OutletId], p.UpdatedAt.Time
		l.version = &t
		l.override.Fields = Fields{DisplayName: text(p.DisplayName), Tagline: text(p.Tagline), Description: text(p.Description),
			PublicEmail: text(p.PublicEmail), PublicPhone: text(p.PublicPhone), LogoKey: text(p.LogoStorageKey), CoverKey: text(p.CoverStorageKey)}
		out[p.OutletId] = l
	}
	cats, err := q.OutletCategoryOverrides(ctx, outlets)
	if err != nil {
		return nil, err
	}
	for _, c := range cats {
		l := out[c.OutletId]
		l.override.Categories = append(l.override.Categories, Choice{ID: c.BusinessCategoryId, Mode: c.Mode})
		out[c.OutletId] = l
	}
	cuisines, err := q.OutletCuisineOverrides(ctx, outlets)
	if err != nil {
		return nil, err
	}
	for _, c := range cuisines {
		l := out[c.OutletId]
		l.override.Cuisines = append(l.override.Cuisines, Choice{ID: c.CuisineId, Mode: c.Mode})
		out[c.OutletId] = l
	}
	return out, nil
}

// EffectiveOf is what outlets present: their merchant's profile with their own
// overrides applied. of is outlet id to merchant id. Read on db.
func EffectiveOf(ctx context.Context, db store.DB, of map[string]string) (map[string]Effective, error) {
	all, err := loadAll(ctx, sqlc.New(db), of)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Effective, len(all))
	for id, l := range all {
		out[id] = Resolve(l.merchant, l.override)
	}
	return out, nil
}
