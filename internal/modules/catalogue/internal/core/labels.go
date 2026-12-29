package core

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/moderation"
)

// A label is the words over what customers are shown: a menu's name and
// description, or a section's name. It is held by itself: what is under it stays
// on sale, under a neutral heading (rules.Heading).
const (
	MenuLabel    = "MENU"
	SectionLabel = "SECTION"
)

// LabelReview is what screening made of a label.
type LabelReview struct {
	Status    sqlc.ProfileReviewStatus
	Flags     []string
	FlaggedAt pgtype.Timestamp
}

// ScreenLabel screens a label of the merchant's, id "" for a new one. The words
// of another that an admin has not cleared inherit its hold.
func (c *Change) ScreenLabel(ctx context.Context, kind, id, name string, description *string) (LabelReview, error) {
	fields := []moderation.Field{{Name: rules.FlagName, Value: name}}
	if description != nil {
		fields = append(fields, moderation.Field{Name: rules.FlagDescription, Value: *description})
	}
	flags := Screen(fields...)
	held, err := c.Q.UnresolvedLabels(ctx, c.MerchantID)
	if err != nil {
		return LabelReview{}, err
	}
	for _, x := range held {
		if (x.Kind != kind || x.ID != id) && rules.Fold(x.Name) == rules.Fold(name) {
			flags = rules.Unique(append(append(flags, x.FlagReasons...), rules.FlagCopy))
		}
	}
	status, at := Held(flags, c.Now)
	return LabelReview{status, flags, store.TSPtr(at)}, nil
}
