// Package sections is the headings a merchant arranges their menu under.
package sections

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Handlers serve the merchant's section routes.
type Handlers struct{ *core.Env }

var errTaken = httpx.NewError(http.StatusConflict, "DUPLICATE_SECTION", "You already have a section with that name.")

type section struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Position  int    `json:"position"`
	ItemCount int    `json:"itemCount"`
	core.ReviewView
	// Heading is what customers read over it: its name, or a neutral one while it is held.
	Heading   string     `json:"heading"`
	UpdatedAt httpx.Time `json:"updatedAt"`
}

func (h *Handlers) all(ctx context.Context, merchantID string) ([]section, error) {
	rows, err := h.Store.Q.SectionsOf(ctx, merchantID)
	out := make([]section, len(rows))
	for i, s := range rows {
		out[i] = section{s.ID, s.Name, int(s.Position), int(s.Items), core.ReviewOf(s.ReviewStatus, s.FlagReasons, s.RejectionReason), rules.SectionHeading(s.Name, string(s.ReviewStatus)), httpx.Time(s.UpdatedAt.Time)}
	}
	return out, err
}

// List: GET /api/merchant/v1/catalogue/sections
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	out, err := h.all(r.Context(), h.Merchants.Member(r).MerchantID)
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"sections": out})
}

type body struct {
	Name              string      `json:"name"`
	ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
}

// named checks a section's name against the merchant's others.
func named(ctx context.Context, c *core.Change, name, except string) (string, error) {
	name, err := rules.Name(name, "A section", rules.MaxSectionName)
	if err != nil {
		return "", err
	}
	taken, err := c.Q.SectionNameTaken(ctx, sqlc.SectionNameTakenParams{MerchantID: c.MerchantID, Name: name, ExceptID: except})
	if err == nil && taken {
		err = errTaken
	}
	return name, err
}

// Create: POST /api/merchant/v1/catalogue/sections. A new one is last.
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	ctx, out := r.Context(), core.Ref{}
	err := h.Author(ctx, h.Merchants.Member(r), func(c *core.Change) (err error) {
		if out.Name, err = named(ctx, c, b.Name, ""); err != nil {
			return err
		}
		review, err := c.ScreenLabel(ctx, core.SectionLabel, "", out.Name, nil)
		if err != nil {
			return err
		}
		if out.ID, err = c.Q.InsertSection(ctx, sqlc.InsertSectionParams{MerchantID: c.MerchantID, Name: out.Name, ReviewStatus: review.Status, FlagReasons: review.Flags,
			FlaggedAt: review.FlaggedAt, Now: store.TS(c.Now)}); err != nil {
			return err
		}
		return c.Log(ctx, "menu_section.created", "MenuSection", out.ID, map[string]any{"after": map[string]any{"name": out.Name}}, nil)
	})
	if err != nil {
		return err
	}
	return httpx.Created(w, out)
}

func lock(ctx context.Context, c *core.Change, id string) (sqlc.MenuSection, error) {
	s, err := c.Q.SectionForUpdate(ctx, sqlc.SectionForUpdateParams{ID: id, MerchantID: c.MerchantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return s, core.ErrSectionNotFound
	}
	return s, err
}

// Rename: PATCH /api/merchant/v1/catalogue/sections/{sectionId}
func (h *Handlers) Rename(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	ctx, out := r.Context(), core.Ref{ID: r.PathValue("sectionId")}
	err := h.Author(ctx, h.Merchants.Member(r), func(c *core.Change) error {
		s, err := lock(ctx, c, out.ID)
		if err != nil {
			return err
		}
		if err := core.Same(b.ExpectedUpdatedAt, s.UpdatedAt.Time); err != nil {
			return err
		}
		if out.Name, err = named(ctx, c, b.Name, s.ID); err != nil {
			return err
		}
		if out.Name == s.Name {
			return core.ErrSame
		}
		review, err := c.ScreenLabel(ctx, core.SectionLabel, s.ID, out.Name, nil)
		if err != nil {
			return err
		}
		if err := c.Q.RenameSection(ctx, sqlc.RenameSectionParams{ID: s.ID, Name: out.Name, ReviewStatus: review.Status, FlagReasons: review.Flags,
			FlaggedAt: review.FlaggedAt, Now: store.TS(c.Now)}); err != nil {
			return err
		}
		return c.Log(ctx, "menu_section.renamed", "MenuSection", s.ID, map[string]any{"before": map[string]any{"name": s.Name, "reviewStatus": s.ReviewStatus},
			"after": map[string]any{"name": out.Name, "reviewStatus": review.Status}}, nil)
	})
	if err := core.Done(err); err != nil {
		return err
	}
	return httpx.OK(w, out)
}

// Delete: DELETE /api/merchant/v1/catalogue/sections/{sectionId}. Its items
// stay on the menu, without a section, and an outlet that had moved one into it,
// or placed it, no longer does.
func (h *Handlers) Delete(w http.ResponseWriter, r *http.Request) error {
	ctx, id, freed := r.Context(), r.PathValue("sectionId"), int64(0)
	err := h.Author(ctx, h.Merchants.Member(r), func(c *core.Change) error {
		s, err := lock(ctx, c, id)
		if err != nil {
			return err
		}
		if freed, err = c.Q.EmptySection(ctx, sqlc.EmptySectionParams{ID: id, Now: store.TS(c.Now)}); err != nil {
			return err
		}
		if err := c.Q.ClearSectionAtOutlets(ctx, sqlc.ClearSectionAtOutletsParams{ID: id, Now: store.TS(c.Now)}); err != nil {
			return err
		}
		if err := c.Q.DropOutletSections(ctx, id); err != nil {
			return err
		}
		if err := c.Q.DeleteSection(ctx, sqlc.DeleteSectionParams{ID: id, Now: store.TS(c.Now)}); err != nil {
			return err
		}
		return c.Log(ctx, "menu_section.deleted", "MenuSection", id, map[string]any{"before": map[string]any{"name": s.Name}}, map[string]any{"freedItems": freed})
	})
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"id": id, "deleted": true, "freedItems": freed})
}

// Order: PUT /api/merchant/v1/catalogue/sections/order: all of them, in order.
func (h *Handlers) Order(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		SectionIDs []string `json:"sectionIds"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	ctx, m := r.Context(), h.Merchants.Member(r)
	err := h.Author(ctx, m, func(c *core.Change) error {
		rows, err := c.Q.SectionsOf(ctx, c.MerchantID)
		if err != nil {
			return err
		}
		has := make([]string, len(rows))
		for i, s := range rows {
			has[i] = s.ID
		}
		if err := rules.Ordering(b.SectionIDs, has); err != nil {
			return err
		}
		if slices.Equal(b.SectionIDs, has) {
			return core.ErrSame
		}
		if err := c.Q.ReorderSections(ctx, sqlc.ReorderSectionsParams{Ids: b.SectionIDs, MerchantID: c.MerchantID, Now: store.TS(c.Now)}); err != nil {
			return err
		}
		return c.Log(ctx, "menu_section.reordered", "MerchantAccount", c.MerchantID,
			map[string]any{"before": map[string]any{"sectionIds": has}, "after": map[string]any{"sectionIds": b.SectionIDs}}, nil)
	})
	if err := core.Done(err); err != nil {
		return err
	}
	out, err := h.all(ctx, m.MerchantID)
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"sections": out})
}
