// Package addons is a merchant's reusable add-ons (menu architecture §6). An
// item offers one through an add-on group. It is never deleted, only archived.
package addons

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
	"github.com/ianemmanuel/dailybread-backend/internal/platform/moderation"
)

// Handlers serve the merchant's add-on routes.
type Handlers struct{ *core.Env }

var (
	errName     = httpx.NewError(http.StatusConflict, "DUPLICATE_ADD_ON_NAME", "You already have an add-on with that name.")
	errArchived = httpx.NewError(http.StatusConflict, "ADD_ON_ARCHIVED", "This add-on is archived. Bring it back before you change it.")
	errAlready  = httpx.NewError(http.StatusBadRequest, "ALREADY_IN_STATE", "That is already so.")
)

// View is an add-on with the groups that offer it.
type View struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	PriceMinor  int     `json:"priceMinor"`
	IsAvailable bool    `json:"isAvailable"`
	Archived    bool    `json:"archived"`
	core.ReviewView
	Allergens []core.DeclaredView `json:"allergens"` // null: not declared
	Groups    []core.Ref          `json:"groups"`
	CreatedAt httpx.Time          `json:"createdAt"`
	UpdatedAt httpx.Time          `json:"updatedAt"`
}

// Views renders add-ons in the order of their names.
func Views(ctx context.Context, q *sqlc.Queries, ids []string) ([]View, error) {
	rows, err := q.AddOnsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	allergens, err := q.AllergensOfAddOns(ctx, ids)
	if err != nil {
		return nil, err
	}
	groups, err := q.GroupsOfAddOns(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]View, len(rows))
	for i, a := range rows {
		v := View{ID: a.ID, Name: a.Name, Description: core.Str(a.Description), PriceMinor: int(a.PriceMinor), IsAvailable: a.IsAvailable, Archived: a.ArchivedAt.Valid,
			ReviewView: core.ReviewOf(a.ReviewStatus, a.FlagReasons, a.RejectionReason), Groups: []core.Ref{},
			CreatedAt: httpx.Time(a.CreatedAt.Time), UpdatedAt: httpx.Time(a.UpdatedAt.Time)}
		if a.AllergensDeclaredAt.Valid {
			v.Allergens = []core.DeclaredView{}
			for _, x := range allergens {
				if x.AddOnId == a.ID {
					v.Allergens = append(v.Allergens, core.DeclaredView{ID: x.ID, Name: x.Name, Presence: x.Presence})
				}
			}
		}
		for _, g := range groups {
			if g.AddOnId == a.ID {
				v.Groups = append(v.Groups, core.Ref{ID: g.ID, Name: g.Name})
			}
		}
		out[i] = v
	}
	return out, nil
}

// List: GET /api/merchant/v1/catalogue/add-ons; ?archived=true for the archived ones.
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	ids, err := h.Store.Q.AddOnIDs(ctx, sqlc.AddOnIDsParams{MerchantID: h.Merchants.Member(r).MerchantID, Search: core.Query(r, "search"), Archived: core.Query(r, "archived") == "true"})
	if err != nil {
		return err
	}
	out, err := Views(ctx, h.Store.Q, ids)
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"addOns": out})
}

// Get: GET /api/merchant/v1/catalogue/add-ons/{addOnId}
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	return h.show(w, r, http.StatusOK, r.PathValue("addOnId"))
}

func (h *Handlers) show(w http.ResponseWriter, r *http.Request, status int, id string) error {
	ctx := r.Context()
	own, err := h.Store.Q.OwnAddOns(ctx, sqlc.OwnAddOnsParams{Ids: []string{id}, MerchantID: h.Merchants.Member(r).MerchantID})
	if err != nil {
		return err
	}
	if len(own) == 0 {
		return core.ErrAddOnNotFound
	}
	out, err := Views(ctx, h.Store.Q, []string{id})
	if err != nil {
		return err
	}
	return httpx.Success(w, status, "", out[0])
}

// ─── Saving ──────────────────────────────────────────────────────────────────

type body struct {
	Name              string           `json:"name"`
	Description       *string          `json:"description"`
	PriceMinor        *int             `json:"priceMinor"`
	Allergens         core.Declaration `json:"allergens"`
	ExpectedUpdatedAt *httpx.Time      `json:"expectedUpdatedAt,omitempty"`
	ImpactKey         string           `json:"impactKey,omitempty"`
}

func (b *body) clean() (err error) {
	if b.Name, err = rules.Name(b.Name, "An add-on", rules.MaxAddOnName); err != nil {
		return err
	}
	if b.Description, err = rules.Text(b.Description, "The description", rules.MaxAddOnDescription); err != nil {
		return err
	}
	_, err = rules.ExtraPrice(b.PriceMinor)
	return err
}

func free(ctx context.Context, c *core.Change, name, except string) error {
	taken, err := c.Q.AddOnNameTaken(ctx, sqlc.AddOnNameTakenParams{MerchantID: c.MerchantID, Name: name, ExceptID: except})
	if err == nil && taken {
		return errName
	}
	return err
}

// screen is why an add-on's words are held; see groups.screen.
func screen(ctx context.Context, c *core.Change, id, name string, description *string) ([]string, error) {
	fs := []moderation.Field{{Name: rules.FlagName, Value: name}}
	if description != nil {
		fs = append(fs, moderation.Field{Name: rules.FlagDescription, Value: *description})
	}
	flags := core.Screen(fs...)
	held, err := c.Q.UnresolvedAddOns(ctx, c.MerchantID)
	if err != nil {
		return nil, err
	}
	key := rules.ContentKey(name, description, nil)
	for _, a := range held {
		if a.ID != id && rules.ContentKey(a.Name, core.Str(a.Description), nil) == key {
			flags = rules.Unique(append(append(flags, a.FlagReasons...), rules.FlagCopy))
		}
	}
	return flags, nil
}

func declare(ctx context.Context, c *core.Change, id string, d core.Declaration) error {
	if err := c.Q.ClearAddOnAllergens(ctx, id); err != nil {
		return err
	}
	for _, a := range d.Entries {
		if err := c.Q.AddAddOnAllergen(ctx, sqlc.AddAddOnAllergenParams{ID: id, AllergenID: a.AllergenID, Presence: sqlc.AllergenPresence(a.Presence)}); err != nil {
			return err
		}
	}
	return nil
}

// Create: POST /api/merchant/v1/catalogue/add-ons
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if err := b.clean(); err != nil {
		return err
	}
	ctx, m, id := r.Context(), h.Merchants.Member(r), ""
	country, err := h.Merchants.Country(ctx, m.MerchantID)
	if err != nil {
		return err
	}
	err = h.Author(ctx, m, func(c *core.Change) error {
		if err := free(ctx, c, b.Name, ""); err != nil {
			return err
		}
		if err := b.Allergens.Check(ctx, c.Q, country, nil); err != nil {
			return err
		}
		flags, err := screen(ctx, c, "", b.Name, b.Description)
		if err != nil {
			return err
		}
		status, at := core.Held(flags, c.Now)
		p := sqlc.InsertAddOnParams{MerchantID: c.MerchantID, Name: b.Name, Description: store.TextPtr(b.Description), PriceMinor: int32(*b.PriceMinor), //nolint:gosec // bounded
			ReviewStatus: status, FlagReasons: flags, FlaggedAt: store.TSPtr(at), Now: store.TS(c.Now)}
		if b.Allergens.Declared {
			p.AllergensDeclaredAt = store.TS(c.Now)
		}
		if id, err = c.Q.InsertAddOn(ctx, p); err != nil {
			return err
		}
		if err := declare(ctx, c, id, b.Allergens); err != nil {
			return err
		}
		after, err := snapshot(ctx, c.Q, id)
		if err != nil {
			return err
		}
		return c.Log(ctx, "add_on.created", "AddOn", id, map[string]any{"after": after}, nil)
	})
	if err != nil {
		return err
	}
	return h.show(w, r, http.StatusCreated, id)
}

func lock(ctx context.Context, c *core.Change, id string, expected *httpx.Time) (sqlc.AddOn, error) {
	a, err := c.Q.AddOnForUpdate(ctx, sqlc.AddOnForUpdateParams{ID: id, MerchantID: c.MerchantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return a, core.ErrAddOnNotFound
	}
	if err != nil {
		return a, err
	}
	return a, core.Same(expected, a.UpdatedAt.Time)
}

// ask is what the three changes to a shared add-on have in common: the save
// itself, or only its impact.
type ask struct {
	verb, action string
	body         any
	expected     *httpx.Time
	key          string
	preview      bool
	apply        func(c *core.Change, was sqlc.AddOn) error
}

func (h *Handlers) change(r *http.Request, a ask) (core.Impact, error) {
	ctx, id := r.Context(), r.PathValue("addOnId")
	var out core.Impact
	err := h.Author(ctx, h.Merchants.Member(r), func(c *core.Change) error {
		was, err := lock(ctx, c, id, a.expected)
		if err != nil {
			return err
		}
		items, err := c.Q.ItemsOfAddOn(ctx, id)
		if err != nil {
			return err
		}
		before, err := snapshot(ctx, c.Q, id)
		if err != nil {
			return err
		}
		out, err = c.Shared(ctx, core.Shared{What: a.verb + " add-on " + id, Body: a.body, Key: a.key, Preview: a.preview, ItemIDs: items,
			Apply: func() error { return a.apply(c, was) }})
		if err != nil {
			return err
		}
		after, err := snapshot(ctx, c.Q, id)
		if err != nil {
			return err
		}
		changes := core.Diff(before, after)
		if changes == nil {
			return core.ErrSame
		}
		return c.Log(ctx, a.action, "AddOn", id, changes, map[string]any{"affectedItemIds": items})
	})
	return out, core.Done(err)
}

func (h *Handlers) save(r *http.Request, b *body, preview bool) (core.Impact, error) {
	if err := b.clean(); err != nil {
		return core.Impact{}, err
	}
	ctx := r.Context()
	country, err := h.Merchants.Country(ctx, h.Merchants.Member(r).MerchantID)
	if err != nil {
		return core.Impact{}, err
	}
	said := *b
	said.ImpactKey, said.ExpectedUpdatedAt = "", nil
	return h.change(r, ask{verb: "save", action: "add_on.updated", body: said, expected: b.ExpectedUpdatedAt, key: b.ImpactKey, preview: preview,
		apply: func(c *core.Change, was sqlc.AddOn) error {
			if was.ArchivedAt.Valid {
				return errArchived
			}
			if err := free(ctx, c, b.Name, was.ID); err != nil {
				return err
			}
			declared, err := c.Q.AllergensOfAddOns(ctx, []string{was.ID})
			if err != nil {
				return err
			}
			already := make([]string, len(declared))
			for i, d := range declared {
				already[i] = d.ID
			}
			if err := b.Allergens.Check(ctx, c.Q, country, already); err != nil {
				return err
			}
			p := sqlc.UpdateAddOnParams{ID: was.ID, Name: b.Name, Description: store.TextPtr(b.Description), PriceMinor: int32(*b.PriceMinor), Now: store.TS(c.Now)} //nolint:gosec // bounded
			if b.Allergens.Declared {
				if p.AllergensDeclaredAt = was.AllergensDeclaredAt; !p.AllergensDeclaredAt.Valid {
					p.AllergensDeclaredAt = store.TS(c.Now)
				}
			}
			if err := c.Q.UpdateAddOn(ctx, p); err != nil {
				return err
			}
			if err := declare(ctx, c, was.ID, b.Allergens); err != nil {
				return err
			}
			if rules.ContentKey(was.Name, core.Str(was.Description), nil) == rules.ContentKey(b.Name, b.Description, nil) {
				return nil
			}
			flags, err := screen(ctx, c, was.ID, b.Name, b.Description)
			if err != nil {
				return err
			}
			// Only this choice is withheld while it is held: its items stay on sale.
			status, at := core.Held(flags, c.Now)
			return c.Q.SetAddOnReview(ctx, sqlc.SetAddOnReviewParams{ID: was.ID, ReviewStatus: status, FlagReasons: flags, FlaggedAt: store.TSPtr(at), Now: store.TS(c.Now)})
		}})
}

// Update: PUT /api/merchant/v1/catalogue/add-ons/{addOnId}
func (h *Handlers) Update(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := core.Whole(w, r, &b, "name", "description", "priceMinor", "allergens", "expectedUpdatedAt"); err != nil {
		return err
	}
	if _, err := h.save(r, &b, false); err != nil {
		return err
	}
	return h.show(w, r, http.StatusOK, r.PathValue("addOnId"))
}

// move is an archive or a restore.
type move struct {
	ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
	ImpactKey         string      `json:"impactKey"`
}

func (h *Handlers) archive(r *http.Request, b move, archived, preview bool) (core.Impact, error) {
	ctx := r.Context()
	a := ask{verb: "restore", action: "add_on.restored", expected: b.ExpectedUpdatedAt, key: b.ImpactKey, preview: preview}
	if archived {
		a.verb, a.action = "archive", "add_on.archived"
	}
	a.apply = func(c *core.Change, was sqlc.AddOn) error {
		if was.ArchivedAt.Valid == archived {
			return errAlready
		}
		p := sqlc.SetAddOnArchivedParams{ID: was.ID, Now: store.TS(c.Now)}
		if archived {
			p.ArchivedAt = store.TS(c.Now)
		} else if err := free(ctx, c, was.Name, was.ID); err != nil {
			return err
		}
		return c.Q.SetAddOnArchived(ctx, p)
	}
	return h.change(r, a)
}

func (h *Handlers) moved(w http.ResponseWriter, r *http.Request, archived bool) error {
	var b move
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if _, err := h.archive(r, b, archived, false); err != nil {
		return err
	}
	return h.show(w, r, http.StatusOK, r.PathValue("addOnId"))
}

// Archive: POST /api/merchant/v1/catalogue/add-ons/{addOnId}/archive. Its groups
// keep it, and customers are no longer shown it.
func (h *Handlers) Archive(w http.ResponseWriter, r *http.Request) error { return h.moved(w, r, true) }

// Restore: POST /api/merchant/v1/catalogue/add-ons/{addOnId}/restore
func (h *Handlers) Restore(w http.ResponseWriter, r *http.Request) error {
	return h.moved(w, r, false)
}

// Impact: POST /api/merchant/v1/catalogue/add-ons/{addOnId}/impact: what a
// change would do. change is SAVE (with the fields of a save), ARCHIVE or RESTORE.
func (h *Handlers) Impact(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Change string `json:"change"`
		body
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if !slices.Contains([]string{"SAVE", "ARCHIVE", "RESTORE"}, b.Change) {
		return httpx.Validation(httpx.FieldError{Field: "change", Message: "must be SAVE, ARCHIVE or RESTORE"})
	}
	var out core.Impact
	var err error
	if b.Change == "SAVE" {
		out, err = h.save(r, &b.body, true)
	} else {
		out, err = h.archive(r, move{ExpectedUpdatedAt: b.ExpectedUpdatedAt}, b.Change == "ARCHIVE", true)
	}
	if err != nil {
		return err
	}
	return httpx.OK(w, out)
}

// SetAvailability: PATCH /api/merchant/v1/catalogue/add-ons/{addOnId}/availability:
// sold out everywhere, or back. It is always optional, so no item is affected.
func (h *Handlers) SetAvailability(w http.ResponseWriter, r *http.Request) error {
	var b core.OnOff
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	if err := b.Everywhere(); err != nil {
		return err
	}
	ctx, m, id, now := r.Context(), h.Merchants.Member(r), r.PathValue("addOnId"), h.Now()
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		a, err := tx.Q.AddOnForUpdate(ctx, sqlc.AddOnForUpdateParams{ID: id, MerchantID: m.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return core.ErrAddOnNotFound
		}
		if err != nil {
			return err
		}
		if a.IsAvailable == *b.IsAvailable {
			return core.ErrSame
		}
		if err := tx.Q.SetAddOnAvailability(ctx, sqlc.SetAddOnAvailabilityParams{ID: id, IsAvailable: *b.IsAvailable, Now: store.TS(now)}); err != nil {
			return err
		}
		items, err := tx.Q.ItemsOfAddOn(ctx, id)
		if err != nil {
			return err
		}
		return tx.Audit(ctx, store.MerchantUser(m.UserID), "add_on.availability_changed", "AddOn", id, core.Switched(*b.IsAvailable), map[string]any{"affectedItemIds": items}, now)
	})
	if err := core.Done(err); err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"id": id, "isAvailable": *b.IsAvailable})
}

// snapshot is what the audit compares.
func snapshot(ctx context.Context, q *sqlc.Queries, id string) (map[string]any, error) {
	vs, err := Views(ctx, q, []string{id})
	if err != nil {
		return nil, err
	}
	if len(vs) == 0 {
		return nil, core.ErrAddOnNotFound
	}
	v := vs[0]
	out := map[string]any{"name": v.Name, "description": nil, "priceMinor": v.PriceMinor, "allergens": nil, "archived": v.Archived}
	if v.Description != nil {
		out["description"] = *v.Description
	}
	if v.Allergens != nil {
		out["allergens"] = v.Allergens
	}
	return out, nil
}
