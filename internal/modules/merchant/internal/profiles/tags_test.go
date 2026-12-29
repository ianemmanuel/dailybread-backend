package profiles

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
)

// realTags is Catalogue's real answer, as internal/app wires it.
type realTags struct{ c catalogue.Module }

func foodTags(in []catalogue.DescribedTag) []ports.FoodTag {
	out := make([]ports.FoodTag, len(in))
	for i, t := range in {
		out[i] = ports.FoodTag(t)
	}
	return out
}

// TagsOffered implements ports.FoodTags.
func (f realTags) TagsOffered(ctx context.Context, db store.DB, countryID string) (cuisines, dietary []ports.FoodTag, err error) {
	cs, ds, err := f.c.TagsOffered(ctx, db, countryID)
	return foodTags(cs), foodTags(ds), err
}

// TagsByID implements ports.FoodTags.
func (f realTags) TagsByID(ctx context.Context, db store.DB, ids []string) ([]ports.FoodTag, error) {
	ts, err := f.c.TagsByID(ctx, db, ids)
	return foodTags(ts), err
}
