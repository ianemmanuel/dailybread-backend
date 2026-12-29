package taxonomy

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/storefront"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// A dish type is the form food takes: a burger, a soup. It is not the item type
// (a meal, a drink), nor a cuisine. The list is one for every country, and what an
// item says of itself with it is optional (PLAN.md §21).

func ofDish(t sqlc.DishType) entry {
	return entry{ID: t.ID, Code: t.Code, Name: t.Name, Description: core.Str(t.Description), Position: int(t.Position), Status: string(t.Status), UpdatedAt: httpx.Time(t.UpdatedAt.Time)}
}

// DishTypes: GET /api/admin/v1/catalogue/dish-types
func (h *Handlers) DishTypes(w http.ResponseWriter, r *http.Request) error {
	rows, err := h.Store.Q.DishTypes(r.Context())
	if err != nil {
		return err
	}
	out := make([]entry, len(rows))
	for i, t := range rows {
		out[i] = ofDish(sqlc.DishType{ID: t.ID, Code: t.Code, Name: t.Name, Description: t.Description, Position: t.Position, Status: t.Status, UpdatedAt: t.UpdatedAt})
		out[i].UsedBy = int(t.Items)
	}
	return h.list(w, r, "dishTypes", out)
}

// named refuses a name another dish type has, whatever its status: two that read
// the same are one filter twice.
func named(ctx context.Context, tx *store.Tx, id, code, name string) error {
	if err := tx.Q.LockDishTypes(ctx); err != nil {
		return err
	}
	rows, err := tx.Q.DishTypes(ctx)
	if err != nil {
		return err
	}
	for _, t := range rows {
		if t.ID != id && (t.Code == code || strings.EqualFold(t.Name, name)) {
			return refuse(http.StatusConflict, "DUPLICATE_RECORD", "A dish type with this name or code already exists")
		}
	}
	return nil
}

// CreateDishType: POST /api/admin/v1/catalogue/dish-types
func (h *Handlers) CreateDishType(w http.ResponseWriter, r *http.Request) error {
	b, a, err := start(w, r, true)
	if err != nil {
		return err
	}
	ctx, now, out := r.Context(), h.Now(), entry{}
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		if err := named(ctx, tx, "", b.Code, *b.Name); err != nil {
			return err
		}
		t, err := tx.Q.InsertDishType(ctx, sqlc.InsertDishTypeParams{Code: b.Code, Name: *b.Name, Description: store.Text(text(b.Description)), Now: store.TS(now)})
		if err != nil {
			return err
		}
		out = ofDish(t)
		return tx.Audit(ctx, store.Admin(a.id), "dish_type.created", "DishType", t.ID, map[string]any{"after": facts(out)}, nil, now)
	})
	if err != nil {
		return err
	}
	return httpx.Created(w, out)
}

// UpdateDishType: PATCH /api/admin/v1/catalogue/dish-types/{typeId}. An item keeps
// a withdrawn one until it is edited; customers no longer see it.
func (h *Handlers) UpdateDishType(w http.ResponseWriter, r *http.Request) error {
	b, a, err := start(w, r, false)
	if err != nil {
		return err
	}
	ctx, now, out := r.Context(), h.Now(), entry{}
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		if b.Name != nil {
			if err := named(ctx, tx, r.PathValue("typeId"), "", *b.Name); err != nil {
				return err
			}
		}
		was, err := tx.Q.DishTypeForUpdate(ctx, r.PathValue("typeId"))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if err := core.Same(b.ExpectedUpdatedAt, was.UpdatedAt.Time); err != nil {
			return err
		}
		out = ofDish(was)
		p := sqlc.UpdateDishTypeParams{ID: was.ID, Name: was.Name, Description: was.Description, Position: was.Position, Status: was.Status, Now: store.TS(now)}
		apply(b, &p.Name, &p.Position, &p.Status)
		if b.Description != nil {
			p.Description = store.Text(*b.Description)
		}
		if err := h.changed(ctx, tx, a, "dish_type.updated", "DishType", &out, func() (entry, error) {
			t, err := tx.Q.UpdateDishType(ctx, p)
			return ofDish(t), err
		}, p.Name != was.Name || p.Description != was.Description || p.Position != was.Position || p.Status != was.Status); err != nil {
			return err
		}
		return storefront.PurgeTags(ctx, tx, was.ID)
	})
	if err := core.Done(err); err != nil {
		return err
	}
	return httpx.OK(w, out)
}

// OrderDishTypes: PUT /api/admin/v1/catalogue/dish-types/order: the whole list, as
// merchants are to read it.
func (h *Handlers) OrderDishTypes(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		IDs      []string `json:"ids"`
		Expected []string `json:"expectedIds"`
	}
	if err := core.Whole(w, r, &b, "ids", "expectedIds"); err != nil {
		return err
	}
	a, ctx, now := actorOf(r), r.Context(), h.Now()
	if !a.scope.IsGlobal() {
		return errGlobal
	}
	want := rules.Unique(b.IDs)
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		if err := tx.Q.LockDishTypes(ctx); err != nil {
			return err
		}
		rows, err := tx.Q.DishTypes(ctx)
		if err != nil {
			return err
		}
		has, names := make([]string, len(rows)), map[string]string{}
		for i, t := range rows {
			has[i], names[t.ID] = t.ID, t.Name
		}
		if !slices.Equal(has, b.Expected) || !sameSet(has, want) {
			return core.ErrChanged
		}
		if slices.Equal(has, want) {
			return core.ErrSame
		}
		if err := tx.Q.ReorderDishTypes(ctx, sqlc.ReorderDishTypesParams{Ids: want, Now: store.TS(now)}); err != nil {
			return err
		}
		in := func(ids []string) []string {
			out := make([]string, len(ids))
			for i, id := range ids {
				out[i] = names[id]
			}
			return out
		}
		return tx.Audit(ctx, store.Admin(a.id), "dish_type.reordered", "DishType", "order",
			map[string]any{"before": map[string]any{"order": in(has)}, "after": map[string]any{"order": in(want)}}, nil, now)
	})
	if err := core.Done(err); err != nil {
		return err
	}
	return h.DishTypes(w, r)
}
