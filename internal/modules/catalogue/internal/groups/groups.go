// Package groups is a merchant's library of variant, modifier and add-on groups
// (menu architecture §6). A group is shared: a change reaches every item that
// uses it, so one that reaches more than one item is confirmed first.
package groups

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/moderation"
)

// Handlers serve the merchant's group routes.
type Handlers struct{ *core.Env }

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	errKind     = refuse(http.StatusBadRequest, "INVALID_FIELD", "A group of add-ons can't become another kind of group, or the reverse. Create a new group.")
	errMixed    = refuse(http.StatusBadRequest, "INVALID_FIELD", "The choices of an add-on group are add-ons. Other groups have choices of their own.")
	errTwice    = refuse(http.StatusBadRequest, "DUPLICATE_OPTION", "The same choice appears twice in this group.")
	errArchived = refuse(http.StatusConflict, "ADD_ON_ARCHIVED", "One of those add-ons is archived. Bring it back before you add it to a group.")
)

// Used is an item that uses a group.
type Used struct {
	core.Ref
	Status string `json:"status"`
}

// View is a group in the library, with the items that use it.
type View struct {
	core.GroupView
	UsedBy []Used `json:"usedBy"`
}

// Views renders live groups in the order of their names.
func Views(ctx context.Context, q *sqlc.Queries, ids []string) ([]View, error) {
	gs, err := core.LoadGroups(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	used, err := q.ItemsOfGroups(ctx, ids)
	if err != nil {
		return nil, err
	}
	by := map[string][]Used{}
	for _, u := range used {
		by[u.GroupId] = append(by[u.GroupId], Used{core.Ref{ID: u.ID, Name: u.Name}, u.Status})
	}
	out := make([]View, len(gs))
	for i, g := range gs {
		out[i] = View{g.View(), by[g.Row.ID]}
		if out[i].UsedBy == nil {
			out[i].UsedBy = []Used{}
		}
	}
	return out, nil
}

// List: GET /api/merchant/v1/catalogue/modifier-groups
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	ctx, kind := r.Context(), core.Query(r, "kind")
	if kind != "" && !slices.Contains([]string{rules.Variant, rules.Modifier, rules.AddOn}, kind) {
		return httpx.Validation(httpx.FieldError{Field: "kind", Message: "must be VARIANT, MODIFIER or ADD_ON"})
	}
	ids, err := h.Store.Q.GroupIDs(ctx, sqlc.GroupIDsParams{MerchantID: h.Merchants.Member(r).MerchantID, Kind: kind})
	if err != nil {
		return err
	}
	out, err := Views(ctx, h.Store.Q, ids)
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"groups": out})
}

// Get: GET /api/merchant/v1/catalogue/modifier-groups/{groupId}
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	return h.show(w, r, http.StatusOK, r.PathValue("groupId"))
}

func (h *Handlers) show(w http.ResponseWriter, r *http.Request, status int, id string) error {
	ctx := r.Context()
	own, err := h.Store.Q.OwnGroupIDs(ctx, sqlc.OwnGroupIDsParams{Ids: []string{id}, MerchantID: h.Merchants.Member(r).MerchantID})
	if err != nil {
		return err
	}
	out, err := Views(ctx, h.Store.Q, own)
	if err != nil {
		return err
	}
	if len(out) == 0 {
		return core.ErrGroupNotFound
	}
	return httpx.Success(w, status, "", out[0])
}

// ─── Saving ──────────────────────────────────────────────────────────────────

// choice is one submitted choice: the group's own (name and priceMinor), or an
// add-on (addOnId, and groupPriceMinor when this group asks another price).
type choice struct {
	ID              string  `json:"id"`
	Name            *string `json:"name"`
	PriceMinor      *int    `json:"priceMinor"`
	AddOnID         string  `json:"addOnId"`
	GroupPriceMinor *int    `json:"groupPriceMinor"`
}

type body struct {
	Name              string      `json:"name"`
	Description       *string     `json:"description"`
	Kind              string      `json:"kind"`
	MinSelect         int         `json:"minSelect"`
	MaxSelect         int         `json:"maxSelect"`
	Choices           []choice    `json:"choices"`
	ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt,omitempty"`
	ImpactKey         string      `json:"impactKey,omitempty"`
}

var fields = []string{"name", "description", "kind", "minSelect", "maxSelect", "choices"}

// clean checks what needs no database.
func (b *body) clean() (err error) {
	if b.Name, err = rules.Name(b.Name, "A group", rules.MaxGroupName); err != nil {
		return err
	}
	if b.Description, err = rules.Text(b.Description, "The description", rules.MaxGroupDescription); err != nil {
		return err
	}
	if len(b.Choices) > rules.MaxChoicesPerGroup {
		return refuse(http.StatusBadRequest, "TOO_MANY_OPTIONS", "A group can hold up to "+strconv.Itoa(rules.MaxChoicesPerGroup)+" choices.")
	}
	names, seen := []string{}, map[string]bool{}
	for i := range b.Choices {
		c := &b.Choices[i]
		if key := c.ID; key != "" {
			if seen[key] {
				return errTwice
			}
			seen[key] = true
		}
		if b.Kind == rules.AddOn {
			if c.AddOnID == "" || c.Name != nil || c.PriceMinor != nil {
				return errMixed
			}
			if seen["add-on "+c.AddOnID] {
				return errTwice
			}
			seen["add-on "+c.AddOnID] = true
			if c.GroupPriceMinor != nil {
				if _, err := rules.ExtraPrice(c.GroupPriceMinor); err != nil {
					return err
				}
			}
			continue
		}
		if c.AddOnID != "" || c.GroupPriceMinor != nil {
			return errMixed
		}
		name := ""
		if c.Name != nil {
			name = *c.Name
		}
		if name, err = rules.Name(name, "A choice", rules.MaxChoiceName); err != nil {
			return err
		}
		c.Name = &name
		if _, err = rules.Difference(c.PriceMinor); err != nil {
			return err
		}
		names = append(names, name)
	}
	return rules.ChoiceNames(names)
}

// names are the choices' own words: an add-on's are screened as the add-on's.
func (b *body) names() []string {
	out := []string{}
	for _, c := range b.Choices {
		if c.Name != nil {
			out = append(out, *c.Name)
		}
	}
	return out
}

// Create: POST /api/merchant/v1/catalogue/modifier-groups. No item uses it yet.
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if err := b.clean(); err != nil {
		return err
	}
	ctx, id := r.Context(), ""
	err := h.Author(ctx, h.Merchants.Member(r), func(c *core.Change) error {
		if err := rules.Selection(b.Kind, b.MinSelect, b.MaxSelect, len(b.Choices), len(b.Choices)); err != nil {
			return err
		}
		flags, err := screen(ctx, c, "", &b)
		if err != nil {
			return err
		}
		status, at := core.Held(flags, c.Now)
		if id, err = c.Q.InsertGroup(ctx, sqlc.InsertGroupParams{MerchantID: c.MerchantID, Name: b.Name, Description: store.TextPtr(b.Description),
			Kind: sqlc.ModifierGroupKind(b.Kind), MinSelect: int32(b.MinSelect), MaxSelect: int32(b.MaxSelect), ReviewStatus: status, FlagReasons: flags, //nolint:gosec // checked by Selection
			FlaggedAt: store.TSPtr(at), Now: store.TS(c.Now)}); err != nil {
			return err
		}
		if err := write(ctx, c, id, &b, nil); err != nil {
			return err
		}
		after, err := snapshot(ctx, c.Q, id)
		if err != nil {
			return err
		}
		return c.Log(ctx, "modifier_group.created", "ModifierGroup", id, map[string]any{"after": after}, nil)
	})
	if err != nil {
		return err
	}
	return h.show(w, r, http.StatusCreated, id)
}

// Update: PUT /api/merchant/v1/catalogue/modifier-groups/{groupId}
func (h *Handlers) Update(w http.ResponseWriter, r *http.Request) error {
	if _, err := h.save(w, r, false); err != nil {
		return err
	}
	return h.show(w, r, http.StatusOK, r.PathValue("groupId"))
}

// Impact: POST /api/merchant/v1/catalogue/modifier-groups/{groupId}/impact:
// what this save would do. It runs the save, and keeps nothing.
func (h *Handlers) Impact(w http.ResponseWriter, r *http.Request) error {
	out, err := h.save(w, r, true)
	if err != nil {
		return err
	}
	return httpx.OK(w, out)
}

func (h *Handlers) save(w http.ResponseWriter, r *http.Request, preview bool) (core.Impact, error) {
	var b body
	var out core.Impact
	if err := core.Whole(w, r, &b, append(fields, "expectedUpdatedAt")...); err != nil {
		return out, err
	}
	if err := b.clean(); err != nil {
		return out, err
	}
	ctx, id := r.Context(), r.PathValue("groupId")
	err := h.Author(ctx, h.Merchants.Member(r), func(c *core.Change) error {
		was, live, err := lock(ctx, c, id)
		if err != nil {
			return err
		}
		if err := core.Same(b.ExpectedUpdatedAt, was.UpdatedAt.Time); err != nil {
			return err
		}
		if (was.Kind == rules.AddOn) != (b.Kind == rules.AddOn) {
			return errKind
		}
		if err := match(&b, live); err != nil {
			return err
		}
		if err := rules.Selection(b.Kind, b.MinSelect, b.MaxSelect, len(b.Choices), available(&b, live)); err != nil {
			return err
		}
		items, err := itemsOf(ctx, c.Q, id)
		if err != nil {
			return err
		}
		before, err := snapshot(ctx, c.Q, id)
		if err != nil {
			return err
		}
		said := b
		said.ImpactKey, said.ExpectedUpdatedAt = "", nil
		out, err = c.Shared(ctx, core.Shared{What: "group " + id, Body: said, Key: b.ImpactKey, Preview: preview, ItemIDs: items, Apply: func() error {
			return apply(ctx, c, was, live, &b, items)
		}})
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
		return c.Log(ctx, "modifier_group.updated", "ModifierGroup", id, changes, map[string]any{"affectedItemIds": items})
	})
	return out, core.Done(err)
}

func lock(ctx context.Context, c *core.Change, id string) (sqlc.ModifierGroup, []sqlc.ChoicesOfGroupsRow, error) {
	g, err := c.Q.GroupForUpdate(ctx, sqlc.GroupForUpdateParams{ID: id, MerchantID: c.MerchantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return g, nil, core.ErrGroupNotFound
	}
	if err != nil {
		return g, nil, err
	}
	live, err := c.Q.ChoicesOfGroups(ctx, []string{id})
	return g, live, err
}

// match finds the live choice each submitted one is. An add-on is known by
// itself, so its choice keeps its id even when the client did not send it.
func match(b *body, live []sqlc.ChoicesOfGroupsRow) error {
	for i := range b.Choices {
		x := &b.Choices[i]
		n := slices.IndexFunc(live, func(l sqlc.ChoicesOfGroupsRow) bool {
			if x.AddOnID != "" {
				return l.AddOnId == x.AddOnID
			}
			return x.ID != "" && l.ID == x.ID
		})
		switch {
		case n >= 0 && x.ID != "" && live[n].ID != x.ID, n < 0 && x.ID != "":
			return core.ErrChoiceNotFound
		case n >= 0:
			x.ID = live[n].ID
		}
	}
	return nil
}

// available counts the choices that can be had: a new one can. Sold out is not
// part of a save.
func available(b *body, live []sqlc.ChoicesOfGroupsRow) int {
	n := len(b.Choices)
	for _, x := range b.Choices {
		if slices.ContainsFunc(live, func(l sqlc.ChoicesOfGroupsRow) bool { return l.ID == x.ID && (!l.IsAvailable || !l.AddOnAvailable) }) {
			n--
		}
	}
	return n
}

func apply(ctx context.Context, c *core.Change, was sqlc.ModifierGroup, live []sqlc.ChoicesOfGroupsRow, b *body, items []string) error {
	old := []string{}
	for _, l := range live {
		if l.AddOnId == "" {
			old = append(old, l.Name)
		}
	}
	reworded := rules.ContentKey(was.Name, core.Str(was.Description), old) != rules.ContentKey(b.Name, b.Description, b.names())
	if err := c.Q.UpdateGroup(ctx, sqlc.UpdateGroupParams{ID: was.ID, Name: b.Name, Description: store.TextPtr(b.Description), Kind: sqlc.ModifierGroupKind(b.Kind),
		MinSelect: int32(b.MinSelect), MaxSelect: int32(b.MaxSelect), Now: store.TS(c.Now)}); err != nil { //nolint:gosec // checked by Selection
		return err
	}
	if err := write(ctx, c, was.ID, b, live); err != nil {
		return err
	}
	if !reworded {
		return nil
	}
	flags, err := screen(ctx, c, was.ID, b)
	if err != nil {
		return err
	}
	status, at := core.Held(flags, c.Now)
	if err := c.Q.SetGroupReview(ctx, sqlc.SetGroupReviewParams{ID: was.ID, ReviewStatus: status, FlagReasons: flags, FlaggedAt: store.TSPtr(at), Now: store.TS(c.Now)}); err != nil {
		return err
	}
	return c.Recheck(ctx, items, true)
}

// screen is why the group's words are held: their own, or those of another group
// an admin has not cleared, so that copying a send-back does not undo it.
func screen(ctx context.Context, c *core.Change, id string, b *body) ([]string, error) {
	fs := []moderation.Field{{Name: rules.FlagName, Value: b.Name}}
	if b.Description != nil {
		fs = append(fs, moderation.Field{Name: rules.FlagDescription, Value: *b.Description})
	}
	for _, n := range b.names() {
		fs = append(fs, moderation.Field{Name: rules.FlagOption, Value: n})
	}
	flags := core.Screen(fs...)
	held, err := c.Q.UnresolvedGroups(ctx, c.MerchantID)
	if err != nil {
		return nil, err
	}
	key := rules.ContentKey(b.Name, b.Description, b.names())
	for _, g := range held {
		if g.ID != id && rules.ContentKey(g.Name, core.Str(g.Description), g.Choices) == key {
			flags = rules.Unique(append(append(flags, g.FlagReasons...), rules.FlagCopy))
		}
	}
	return flags, nil
}

// write puts the choices in the submitted order. One that stays keeps its id,
// and its sold-out state.
func write(ctx context.Context, c *core.Change, id string, b *body, live []sqlc.ChoicesOfGroupsRow) error {
	if b.Kind == rules.AddOn {
		if err := addOns(ctx, c, b, live); err != nil {
			return err
		}
	}
	if err := c.Q.ParkChoices(ctx, sqlc.ParkChoicesParams{GroupID: id, Now: store.TS(c.Now)}); err != nil {
		return err
	}
	for i, x := range b.Choices {
		price, at := core.Int4(x.PriceMinor), int32(i) //nolint:gosec // at most MaxChoicesPerGroup
		if x.AddOnID != "" {
			price = core.Int4(x.GroupPriceMinor)
		}
		if x.ID == "" {
			if err := c.Q.InsertChoice(ctx, sqlc.InsertChoiceParams{MerchantID: c.MerchantID, GroupID: id, AddOnID: store.Text(x.AddOnID),
				Name: store.TextPtr(x.Name), PriceDeltaMinor: price, Position: at, Now: store.TS(c.Now)}); err != nil {
				return err
			}
			continue
		}
		if n, err := c.Q.PlaceChoice(ctx, sqlc.PlaceChoiceParams{ID: x.ID, GroupID: id, Name: store.TextPtr(x.Name), PriceDeltaMinor: price, Position: at, Now: store.TS(c.Now)}); err != nil {
			return err
		} else if n == 0 {
			return core.ErrChoiceNotFound
		}
	}
	return nil
}

// addOns checks the add-ons of a group: the merchant's own, and not archived,
// except one the group had already.
func addOns(ctx context.Context, c *core.Change, b *body, live []sqlc.ChoicesOfGroupsRow) error {
	ids := make([]string, len(b.Choices))
	for i, x := range b.Choices {
		ids[i] = x.AddOnID
	}
	own, err := c.Q.OwnAddOns(ctx, sqlc.OwnAddOnsParams{Ids: ids, MerchantID: c.MerchantID})
	if err != nil {
		return err
	}
	if len(own) != len(ids) {
		return core.ErrAddOnNotFound
	}
	for _, a := range own {
		if a.Archived && !slices.ContainsFunc(live, func(l sqlc.ChoicesOfGroupsRow) bool { return l.AddOnId == a.ID }) {
			return errArchived
		}
	}
	return nil
}

func itemsOf(ctx context.Context, q *sqlc.Queries, id string) ([]string, error) {
	rows, err := q.ItemsOfGroups(ctx, []string{id})
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.ID
	}
	slices.Sort(out)
	return out, err
}

// snapshot is what the audit compares. Sold out is not in it.
func snapshot(ctx context.Context, q *sqlc.Queries, id string) (map[string]any, error) {
	gs, err := core.LoadGroups(ctx, q, []string{id})
	if err != nil {
		return nil, err
	}
	if len(gs) == 0 {
		return nil, core.ErrGroupNotFound
	}
	v := gs[0].View()
	type entry struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		PriceMinor int    `json:"priceMinor"`
		AddOnID    string `json:"addOnId,omitempty"`
		OwnPrice   bool   `json:"groupPrice,omitempty"`
	}
	choices := []entry{}
	for _, c := range v.Choices {
		e := entry{ID: c.ID, Name: c.Name, PriceMinor: c.PriceMinor, OwnPrice: c.GroupPriceMinor != nil}
		if c.AddOn != nil {
			e.AddOnID = c.AddOn.ID
		}
		choices = append(choices, e)
	}
	out := map[string]any{"name": v.Name, "description": nil, "kind": v.Kind, "minSelect": v.MinSelect, "maxSelect": v.MaxSelect, "choices": choices}
	if v.Description != nil {
		out["description"] = *v.Description
	}
	return out, nil
}

// Delete: DELETE /api/merchant/v1/catalogue/modifier-groups/{groupId}. One that
// an item uses is first removed from the item.
func (h *Handlers) Delete(w http.ResponseWriter, r *http.Request) error {
	ctx, id := r.Context(), r.PathValue("groupId")
	err := h.Author(ctx, h.Merchants.Member(r), func(c *core.Change) error {
		g, _, err := lock(ctx, c, id)
		if err != nil {
			return err
		}
		used, err := itemsOf(ctx, c.Q, id)
		if err != nil {
			return err
		}
		if len(used) > 0 {
			return refuse(http.StatusConflict, "GROUP_IN_USE", "This group is used by "+strconv.Itoa(len(used))+" of your items. Remove it from them first.")
		}
		if err := c.Q.DeleteGroup(ctx, sqlc.DeleteGroupParams{ID: id, Now: store.TS(c.Now)}); err != nil {
			return err
		}
		return c.Log(ctx, "modifier_group.deleted", "ModifierGroup", id, map[string]any{"before": map[string]any{"name": g.Name}}, nil)
	})
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"id": id, "deleted": true})
}

// SetChoiceAvailability: PATCH /api/merchant/v1/catalogue/modifier-options/{optionId}/availability:
// one of a group's own choices is sold out everywhere, or back. At one outlet: package outletmenu.
func (h *Handlers) SetChoiceAvailability(w http.ResponseWriter, r *http.Request) error {
	var b core.OnOff
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	if err := b.Everywhere(); err != nil {
		return err
	}
	ctx, id := r.Context(), r.PathValue("optionId")
	// Under the merchant's lock: selling out a compulsory group's last choice would
	// leave items on the menu that nobody can order.
	err := h.Author(ctx, h.Merchants.Member(r), func(c *core.Change) error {
		o, err := c.Q.ChoiceForUpdate(ctx, sqlc.ChoiceForUpdateParams{ID: id, MerchantID: c.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return core.ErrChoiceNotFound
		}
		if err != nil {
			return err
		}
		if o.IsAvailable == *b.IsAvailable {
			return core.ErrSame
		}
		if err := c.Q.SetChoiceAvailability(ctx, sqlc.SetChoiceAvailabilityParams{ID: id, IsAvailable: *b.IsAvailable, Now: store.TS(c.Now)}); err != nil {
			return err
		}
		if !*b.IsAvailable {
			gs, err := core.LoadGroups(ctx, c.Q, []string{o.GroupId})
			if err != nil {
				return err
			}
			for _, g := range gs {
				left := 0
				for _, x := range g.Choices {
					if x.IsAvailable {
						left++
					}
				}
				if left < int(g.Row.MinSelect) {
					return refuse(http.StatusBadRequest, "REQUIRED_GROUP_UNSATISFIABLE", "Customers must choose from \""+g.Row.Name+"\", so this can't be sold out too. Mark the items sold out instead.")
				}
			}
		}
		items, err := c.Q.ItemsOfGroup(ctx, o.GroupId)
		if err != nil {
			return err
		}
		return c.Log(ctx, "modifier_option.availability_changed", "ModifierOption", id, core.Switched(*b.IsAvailable), map[string]any{"groupId": o.GroupId, "affectedItemIds": items})
	})
	if err := core.Done(err); err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"id": id, "isAvailable": *b.IsAvailable})
}
