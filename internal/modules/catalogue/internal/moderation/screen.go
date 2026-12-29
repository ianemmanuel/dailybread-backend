package moderation

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
)

// ScreenLabels screens the menus and sections written before labels were
// screened: once, before customers are shown menus. One already screened is left,
// so running it again changes nothing.
func (h *Handlers) ScreenLabels(ctx context.Context) (screened, held int, err error) {
	rows, err := h.Store.Q.UnscreenedLabels(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, x := range rows {
		found := false
		err := h.Change(ctx, x.MerchantId, store.System, func(c *core.Change) error {
			review, err := c.ScreenLabel(ctx, x.Kind, x.ID, x.Name, core.Str(x.Description))
			if err != nil {
				return err
			}
			entity := "MenuSection"
			if x.Kind == core.MenuLabel {
				entity = "CatalogueMenu"
				err = c.Q.SetMenuReview(ctx, sqlc.SetMenuReviewParams{ID: x.ID, ReviewStatus: review.Status, FlagReasons: review.Flags, FlaggedAt: review.FlaggedAt, Now: store.TS(c.Now)})
			} else {
				err = c.Q.SetSectionReview(ctx, sqlc.SetSectionReviewParams{ID: x.ID, ReviewStatus: review.Status, FlagReasons: review.Flags, FlaggedAt: review.FlaggedAt, Now: store.TS(c.Now)})
			}
			if found = len(review.Flags) > 0; err != nil || !found {
				return err
			}
			return c.Log(ctx, "catalogue_label.held", entity, x.ID, nil, map[string]any{"flagReasons": review.Flags})
		})
		if err != nil {
			return screened, held, err
		}
		if screened++; found {
			held++
		}
	}
	return screened, held, nil
}
