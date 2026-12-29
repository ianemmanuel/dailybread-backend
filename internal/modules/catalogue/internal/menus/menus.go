// Package menus is a merchant's menus (menu architecture §8): a named selection
// of its items, served at the outlets it is assigned to, on a schedule read on
// each outlet's own clock. How the items are arranged is the outlet's (package
// outletmenu). From the first menu an outlet publishes, its published menus say
// what it sells and when ("OutletCatalogue"); before it, everything it offers is
// on sale, always.
package menus

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/images"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/serving"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/storefront"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

// A schedule is package serving's.
type (
	Schedule = serving.Schedule
	Window   = serving.Window
	Date     = serving.Date
	Hours    = serving.Hours
	Serving  = serving.Serving
)

// Handlers serve the merchant's menu routes.
type Handlers struct{ *core.Env }

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	// ErrNotFound: no such menu of this merchant.
	ErrNotFound = refuse(http.StatusNotFound, "MENU_NOT_FOUND", "That menu doesn't exist")
	errName     = refuse(http.StatusConflict, "DUPLICATE_MENU_NAME", "You already have a menu with that name.")
	errClosed   = refuse(http.StatusConflict, "OUTLET_CLOSED", "That outlet is closed for good, so no menu can be added there.")
	errTwice    = refuse(http.StatusBadRequest, "INVALID_FIELD", "Each outlet can be named once.")
	errPicture  = refuse(http.StatusBadRequest, "INVALID_FIELD", "A menu's picture is the one it has or an upload.")
)

// ─── Reading ─────────────────────────────────────────────────────────────────

// Item is an item on a menu.
type Item struct {
	core.Ref
	Status  string `json:"status"`
	IsCombo bool   `json:"isCombo"`
}

// Outlet is an outlet that serves a menu.
type Outlet struct {
	core.Outlet
	// Schedule replaces the menu's here, dates and all; null: the menu's applies.
	Schedule *Schedule `json:"schedule"`
	// Serving is what the schedule says now; null while the outlet has no clock.
	Serving *Serving `json:"serving"`
}

// View is a menu.
type View struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Status      string  `json:"status"`
	core.ReviewView
	// Heading is what customers read over it: its name, or a neutral one while its
	// words are held.
	Heading  string       `json:"heading"`
	Image    *images.View `json:"image"`
	Schedule Schedule     `json:"schedule"`
	Items    []Item       `json:"items"`
	Outlets  []Outlet     `json:"outlets"`
	// PendingChange is a publication or a retirement waiting for its time.
	PendingChange *core.PendingView `json:"pendingChange"`
	CreatedAt     httpx.Time        `json:"createdAt"`
	UpdatedAt     httpx.Time        `json:"updatedAt"`
}

// Views renders menus in the order of ids, with those of their outlets that are
// in outlets.
func Views(ctx context.Context, e *core.Env, q *sqlc.Queries, ids []string, outlets []core.Outlet) ([]View, error) {
	rows, err := q.MenusByID(ctx, ids)
	if err != nil || len(rows) == 0 {
		return []View{}, err
	}
	items, err := q.ItemsOfMenus(ctx, ids)
	if err != nil {
		return nil, err
	}
	places, err := q.OutletsOfMenus(ctx, ids)
	if err != nil {
		return nil, err
	}
	of, err := serving.Schedules(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	pending, err := q.PendingOfMenus(ctx, ids)
	if err != nil {
		return nil, err
	}
	now, by := e.Now(), map[string]View{}
	for _, m := range rows {
		v := View{ID: m.ID, Name: m.Name, Description: core.Str(m.Description), Status: string(m.Status), ReviewView: core.ReviewOf(m.ReviewStatus, m.FlagReasons, m.RejectionReason),
			Heading: rules.MenuHeading(m.Name, string(m.ReviewStatus)), Image: e.Images.MenuView(m), Schedule: of(m.ID, "", m.AlwaysOn),
			Items: []Item{}, Outlets: []Outlet{}, CreatedAt: httpx.Time(m.CreatedAt.Time), UpdatedAt: httpx.Time(m.UpdatedAt.Time)}
		for _, i := range items {
			if i.MenuId == m.ID {
				v.Items = append(v.Items, Item{core.Ref{ID: i.ID, Name: i.Name}, i.Status, i.IsCombo})
			}
		}
		for _, o := range outlets { // in the merchant's order of them
			n := slices.IndexFunc(places, func(p sqlc.CatalogueMenuOutlet) bool { return p.MenuId == m.ID && p.OutletId == o.ID })
			if n < 0 {
				continue
			}
			x, applies := Outlet{Outlet: o}, v.Schedule
			if on := places[n].AlwaysOn; on.Valid {
				own := of(m.ID, o.ID, on.Bool)
				x.Schedule, applies = &own, own
			}
			if o.Timezone != nil {
				if loc, err := schedule.Location(*o.Timezone); err == nil {
					s := applies.At(now, loc)
					x.Serving = &s
				}
			}
			v.Outlets = append(v.Outlets, x)
		}
		for _, p := range pending {
			if p.MenuId.String == m.ID {
				w := core.PendingOf(p)
				v.PendingChange = &w
			}
		}
		by[m.ID] = v
	}
	out := []View{}
	for _, id := range ids {
		if v, ok := by[id]; ok {
			out = append(out, v)
		}
	}
	return out, nil
}

func (h *Handlers) outlets(ctx context.Context, m core.Member) ([]core.Outlet, error) {
	outlets, err := h.VisibleOutlets(ctx, m)
	if err != nil {
		return nil, err
	}
	return h.Timed(ctx, m.MerchantID, outlets)
}

// ids are the menus the member may see: someone who covers some outlets sees
// the menus those serve.
func (h *Handlers) ids(ctx context.Context, m core.Member, status string) ([]string, error) {
	p := sqlc.MenuIDsParams{MerchantID: m.MerchantID, Status: status}
	if !m.AllOutlets {
		p.Outlets = append([]string{}, m.Outlets...)
	}
	return h.Store.Q.MenuIDs(ctx, p)
}

// List: GET /api/merchant/v1/catalogue/menus
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	ctx, m, status := r.Context(), h.Merchants.Member(r), core.Query(r, "status")
	if status != "" && !slices.Contains([]string{rules.Draft, rules.Published, rules.Retired}, status) {
		return httpx.Validation(httpx.FieldError{Field: "status", Message: "must be DRAFT, PUBLISHED or RETIRED"})
	}
	ids, err := h.ids(ctx, m, status)
	if err != nil {
		return err
	}
	outlets, err := h.outlets(ctx, m)
	if err != nil {
		return err
	}
	out, err := Views(ctx, h.Env, h.Store.Q, ids, outlets)
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"menus": out})
}

// Get: GET /api/merchant/v1/catalogue/menus/{menuId}
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	return h.show(w, r, http.StatusOK, r.PathValue("menuId"))
}

func (h *Handlers) show(w http.ResponseWriter, r *http.Request, status int, id string) error {
	ctx, m := r.Context(), h.Merchants.Member(r)
	ids, err := h.ids(ctx, m, "")
	if err != nil {
		return err
	}
	if !slices.Contains(ids, id) {
		return ErrNotFound
	}
	outlets, err := h.outlets(ctx, m)
	if err != nil {
		return err
	}
	out, err := Views(ctx, h.Env, h.Store.Q, []string{id}, outlets)
	if err != nil {
		return err
	}
	if len(out) == 0 {
		return ErrNotFound
	}
	return httpx.Success(w, status, "", out[0])
}

// ─── Saving ──────────────────────────────────────────────────────────────────

// picture is the submitted picture: the one the menu has, or an upload.
type picture struct {
	Keep     bool   `json:"keep"`
	UploadID string `json:"uploadId"`
}

type body struct {
	Name        string   `json:"name"`
	Description *string  `json:"description"`
	Image       *picture `json:"image"` // null: none
	Schedule    Schedule `json:"schedule"`
	ItemIDs     []string `json:"itemIds"`
	Outlets     []struct {
		OutletID string    `json:"outletId"`
		Schedule *Schedule `json:"schedule"`
	} `json:"outlets"`
	ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
}

func (b *body) clean() (err error) {
	if b.Name, err = rules.Name(b.Name, "A menu", rules.MaxMenuName); err != nil {
		return err
	}
	if b.Description, err = rules.Text(b.Description, "The description", rules.MaxMenuDescription); err != nil {
		return err
	}
	if b.Image != nil && b.Image.Keep == (b.Image.UploadID != "") {
		return errPicture
	}
	if b.Schedule, err = b.Schedule.Clean(); err != nil {
		return err
	}
	if b.ItemIDs = rules.Unique(b.ItemIDs); len(b.ItemIDs) > rules.MaxMenuItems {
		return refuse(http.StatusBadRequest, "TOO_MANY_ITEMS", "A menu can hold up to "+strconv.Itoa(rules.MaxMenuItems)+" items.")
	}
	seen := map[string]bool{}
	for i := range b.Outlets {
		o := &b.Outlets[i]
		if seen[o.OutletID] {
			return errTwice
		}
		seen[o.OutletID] = true
		if o.Schedule != nil {
			own, err := o.Schedule.Clean()
			if err != nil {
				return err
			}
			o.Schedule = &own
		}
	}
	return nil
}

// Create: POST /api/merchant/v1/catalogue/menus. A new menu is a draft.
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) error {
	return h.save(w, r, "", http.StatusCreated)
}

// Update: PUT /api/merchant/v1/catalogue/menus/{menuId}
func (h *Handlers) Update(w http.ResponseWriter, r *http.Request) error {
	return h.save(w, r, r.PathValue("menuId"), http.StatusOK)
}

// save writes the menu, new when id is "". As an item's, a new picture is
// published between a trial of the save and the save, with no transaction open.
func (h *Handlers) save(w http.ResponseWriter, r *http.Request, id string, status int) error {
	var b body
	keys := []string{"name", "description", "image", "schedule", "itemIds", "outlets"}
	if id != "" {
		keys = append(keys, "expectedUpdatedAt")
	}
	if err := core.Whole(w, r, &b, keys...); err != nil {
		return err
	}
	if err := b.clean(); err != nil {
		return err
	}
	ctx, m := r.Context(), h.Merchants.Member(r)
	var published []images.Published
	if b.Image != nil && b.Image.UploadID != "" {
		pending := images.Published{UploadID: b.Image.UploadID, OriginalKey: "pending/" + b.Image.UploadID, ImageKey: "pending/" + b.Image.UploadID}
		if _, _, err := h.write(ctx, m, id, &b, &pending, true); !errors.Is(err, core.ErrPreview) {
			return err
		}
		var err error
		if published, err = h.Images.Publish(ctx, m.MerchantID, []string{b.Image.UploadID}, images.MenuEdge); err != nil {
			return err
		}
	}
	var fresh *images.Published
	if len(published) > 0 {
		fresh = &published[0]
	}
	saved, dropped, err := h.write(ctx, m, id, &b, fresh, false)
	if errors.Is(err, core.ErrSame) {
		return h.show(w, r, status, id)
	}
	if err != nil {
		h.Images.Withdraw(ctx, published)
		return err
	}
	if fresh != nil {
		h.Images.Unstage(ctx, m.MerchantID, fresh.UploadID)
	}
	if dropped != nil {
		h.Images.Remove(ctx, dropped.OriginalKey, dropped.ImageKey)
	}
	return h.show(w, r, status, saved)
}

// write saves the menu; dropped is the picture whose files nothing names any more.
func (h *Handlers) write(ctx context.Context, m core.Member, id string, b *body, fresh *images.Published, preview bool) (saved string, dropped *images.Published, err error) {
	err = h.Author(ctx, m, func(c *core.Change) error {
		var menu sqlc.CatalogueMenu
		var before map[string]any
		if id != "" {
			if menu, err = Lock(ctx, c, id); err != nil {
				return err
			}
			if err := core.Same(b.ExpectedUpdatedAt, menu.UpdatedAt.Time); err != nil {
				return err
			}
			if before, err = h.snapshot(ctx, c, id); err != nil {
				return err
			}
		}
		// Menus converted from the old ones may share a name: only a new one is refused.
		if rules.Fold(b.Name) != rules.Fold(menu.Name) || id == "" {
			if err := free(ctx, c, b.Name, id); err != nil {
				return err
			}
		}
		if id == "" {
			if menu, err = c.Q.InsertMenu(ctx, sqlc.InsertMenuParams{MerchantID: c.MerchantID, Name: b.Name, Now: store.TS(c.Now)}); err != nil {
				return err
			}
		}
		saved = menu.ID
		p := sqlc.UpdateMenuParams{ID: menu.ID, Name: b.Name, Description: store.TextPtr(b.Description), AlwaysOn: b.Schedule.AlwaysOn, Now: store.TS(c.Now)}
		switch {
		case b.Image == nil:
		case fresh != nil:
			width, height := fresh.Width, fresh.Height
			p.ImageOriginalKey, p.ImageKey, p.ImageWidth, p.ImageHeight = store.Text(fresh.OriginalKey), store.Text(fresh.ImageKey), core.Int4(&width), core.Int4(&height)
			p.ImageBlurDataUrl = pgtype.Text{String: fresh.Blur, Valid: true}
		case !menu.ImageKey.Valid:
			return errPicture
		default:
			p.ImageOriginalKey, p.ImageKey, p.ImageWidth, p.ImageHeight, p.ImageBlurDataUrl = menu.ImageOriginalKey, menu.ImageKey, menu.ImageWidth, menu.ImageHeight, menu.ImageBlurDataUrl
		}
		if err := c.Q.UpdateMenu(ctx, p); err != nil {
			return err
		}
		// Its words are read again when they change: an admin's verdict was on them.
		if id == "" || menu.Name != b.Name || menu.Description != store.TextPtr(b.Description) {
			review, err := c.ScreenLabel(ctx, core.MenuLabel, menu.ID, b.Name, b.Description)
			if err != nil {
				return err
			}
			if err := c.Q.SetMenuReview(ctx, sqlc.SetMenuReviewParams{ID: menu.ID, ReviewStatus: review.Status, FlagReasons: review.Flags, FlaggedAt: review.FlaggedAt, Now: store.TS(c.Now)}); err != nil {
				return err
			}
		}
		if menu.ImageKey.Valid && menu.ImageKey != p.ImageKey {
			kept, err := c.Q.OldMenuHasImage(ctx, menu.ImageKey.String)
			if err != nil {
				return err
			}
			if !kept {
				dropped = &images.Published{OriginalKey: menu.ImageOriginalKey.String, ImageKey: menu.ImageKey.String}
			}
		}
		if err := contents(ctx, c, menu.ID, b.ItemIDs); err != nil {
			return err
		}
		if err := h.places(ctx, c, m, menu.ID, b); err != nil {
			return err
		}
		if menu.Status == rules.Published {
			if err := h.ready(ctx, c, menu.ID); err != nil {
				return err
			}
			if err := govern(ctx, c, menu.ID); err != nil {
				return err
			}
			if err := storefront.Purge(ctx, c.Tx, c.MerchantID); err != nil {
				return err
			}
		}
		after, err := h.snapshot(ctx, c, menu.ID)
		if err != nil {
			return err
		}
		if id == "" {
			err = c.Log(ctx, "catalogue_menu.created", "CatalogueMenu", menu.ID, map[string]any{"after": after}, nil)
		} else if changes := core.Diff(before, after); changes == nil {
			return core.ErrSame
		} else {
			err = c.Log(ctx, "catalogue_menu.updated", "CatalogueMenu", menu.ID, changes, nil)
		}
		if err == nil && preview {
			err = core.ErrPreview
		}
		return err
	})
	return saved, dropped, err
}

// Lock reads the merchant's menu for a change.
func Lock(ctx context.Context, c *core.Change, id string) (sqlc.CatalogueMenu, error) {
	m, err := c.Q.MenuForUpdate(ctx, sqlc.MenuForUpdateParams{ID: id, MerchantID: c.MerchantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

func free(ctx context.Context, c *core.Change, name, except string) error {
	taken, err := c.Q.MenuNameTaken(ctx, sqlc.MenuNameTakenParams{MerchantID: c.MerchantID, Name: name, ExceptID: except})
	if err == nil && taken {
		err = errName
	}
	return err
}

// contents puts the merchant's own items on the menu.
func contents(ctx context.Context, c *core.Change, id string, items []string) error {
	own, err := c.Q.OwnItems(ctx, sqlc.OwnItemsParams{Ids: items, MerchantID: c.MerchantID})
	if err != nil {
		return err
	}
	if len(own) != len(items) {
		return core.ErrItemNotFound
	}
	if err := c.Q.ClearMenuItems(ctx, sqlc.ClearMenuItemsParams{MenuID: id, Keep: items}); err != nil {
		return err
	}
	return c.Q.AddMenuItems(ctx, sqlc.AddMenuItemsParams{MenuID: id, ItemIds: items, MerchantID: c.MerchantID, Now: store.TS(c.Now)})
}

// places assigns the menu to outlets, each with its own schedule or the menu's.
func (h *Handlers) places(ctx context.Context, c *core.Change, m core.Member, id string, b *body) error {
	own, err := h.Merchants.Outlets(ctx, c.Tx.Tx, m.MerchantID)
	if err != nil {
		return err
	}
	has, err := c.Q.OutletsOfMenus(ctx, []string{id})
	if err != nil {
		return err
	}
	keep := []string{}
	for _, o := range b.Outlets {
		n := slices.IndexFunc(own, func(x core.Outlet) bool { return x.ID == o.OutletID && m.Covers(x.ID) })
		if n < 0 {
			return core.ErrOutletNotFound
		}
		if own[n].Status == core.Decommissioned && !slices.ContainsFunc(has, func(x sqlc.CatalogueMenuOutlet) bool { return x.OutletId == o.OutletID }) {
			return errClosed
		}
		keep = append(keep, o.OutletID)
	}
	if err := c.Q.ClearMenuWindows(ctx, id); err != nil {
		return err
	}
	if err := c.Q.ClearMenuDates(ctx, id); err != nil {
		return err
	}
	if err := c.Q.ClearMenuOutlets(ctx, sqlc.ClearMenuOutletsParams{MenuID: id, Keep: keep}); err != nil {
		return err
	}
	if err := times(ctx, c, id, "", b.Schedule); err != nil {
		return err
	}
	for _, o := range b.Outlets {
		p := sqlc.SetMenuOutletParams{MenuID: id, OutletID: o.OutletID, MerchantID: c.MerchantID, Now: store.TS(c.Now)}
		if o.Schedule != nil {
			p.AlwaysOn = pgtype.Bool{Bool: o.Schedule.AlwaysOn, Valid: true}
		}
		if err := c.Q.SetMenuOutlet(ctx, p); err != nil {
			return err
		}
		if o.Schedule != nil {
			if err := times(ctx, c, id, o.OutletID, *o.Schedule); err != nil {
				return err
			}
		}
	}
	return nil
}

func times(ctx context.Context, c *core.Change, menu, outlet string, s Schedule) error {
	for _, w := range s.Windows {
		if err := c.Q.AddMenuWindow(ctx, sqlc.AddMenuWindowParams{MenuID: menu, OutletID: store.Text(outlet), DayOfWeek: sqlc.DayOfWeek(w.Day), OpenTime: w.Open, CloseTime: w.Close}); err != nil {
			return err
		}
	}
	for _, d := range s.Dates {
		day, err := time.Parse(time.DateOnly, d.Date)
		if err != nil {
			return err
		}
		p := sqlc.AddMenuDateParams{MenuID: menu, OutletID: store.Text(outlet), Day: pgtype.Date{Time: day, Valid: true}}
		if len(d.Hours) == 0 {
			if err := c.Q.AddMenuDate(ctx, p); err != nil {
				return err
			}
		}
		for _, x := range d.Hours {
			p.OpenTime, p.CloseTime = store.Text(x.Open), store.Text(x.Close)
			if err := c.Q.AddMenuDate(ctx, p); err != nil {
				return err
			}
		}
	}
	return nil
}

// now is the menu as this change has it, at every outlet of the merchant.
func (h *Handlers) now(ctx context.Context, c *core.Change, id string) (View, error) {
	outlets, err := h.Merchants.Outlets(ctx, c.Tx.Tx, c.MerchantID)
	if err != nil {
		return View{}, err
	}
	vs, err := Views(ctx, h.Env, c.Q, []string{id}, outlets)
	if err != nil {
		return View{}, err
	}
	if len(vs) == 0 {
		return View{}, ErrNotFound
	}
	return vs[0], nil
}

// ready is whether the menu may be published as it is.
func (h *Handlers) ready(ctx context.Context, c *core.Change, id string) error {
	v, err := h.now(ctx, c, id)
	if err != nil {
		return err
	}
	live, places, idle := 0, 0, []string{}
	for _, i := range v.Items {
		if i.Status == rules.Active {
			live++
		}
	}
	// A date is over once it is over everywhere: a day's grace covers every clock.
	from := c.Now.AddDate(0, 0, -1).Format(time.DateOnly)
	for _, o := range v.Outlets {
		if o.Status == core.Decommissioned {
			continue
		}
		places++
		applies := v.Schedule
		if o.Schedule != nil {
			applies = *o.Schedule
		}
		if !applies.Served(from) {
			idle = append(idle, o.Name)
		}
	}
	return rules.MenuReady(live, places, idle)
}

// snapshot is what the audit compares.
func (h *Handlers) snapshot(ctx context.Context, c *core.Change, id string) (map[string]any, error) {
	v, err := h.now(ctx, c, id)
	if err != nil {
		return nil, err
	}
	rows, err := c.Q.MenusByID(ctx, []string{id})
	if err != nil {
		return nil, err
	}
	type place struct {
		core.Ref
		Schedule *Schedule `json:"schedule"`
	}
	items, places := []core.Ref{}, []place{}
	for _, i := range v.Items {
		items = append(items, i.Ref)
	}
	for _, o := range v.Outlets {
		places = append(places, place{core.Ref{ID: o.ID, Name: o.Name}, o.Schedule})
	}
	out := map[string]any{"name": v.Name, "description": nil, "schedule": v.Schedule, "items": items, "outlets": places, "image": rows[0].ImageKey.String}
	if v.Description != nil {
		out["description"] = *v.Description
	}
	return out, nil
}

// ─── Status ──────────────────────────────────────────────────────────────────

// SetStatus: POST /api/merchant/v1/catalogue/menus/{menuId}/status: publish it,
// or retire it.
func (h *Handlers) SetStatus(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Status              string      `json:"status"`
		ExpectedUpdatedAt   *httpx.Time `json:"expectedUpdatedAt"`
		AcknowledgedChanges []string    `json:"acknowledgedChanges"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	ctx, id := r.Context(), r.PathValue("menuId")
	err := h.Author(ctx, h.Merchants.Member(r), func(c *core.Change) error {
		menu, err := Lock(ctx, c, id)
		if err != nil {
			return err
		}
		if err := core.Same(b.ExpectedUpdatedAt, menu.UpdatedAt.Time); err != nil {
			return err
		}
		waiting, err := c.Q.PendingOfMenus(ctx, []string{id})
		if err != nil {
			return err
		}
		if err := c.Seen(waiting, b.AcknowledgedChanges); err != nil {
			return err
		}
		return h.Move(ctx, c, menu, b.Status)
	})
	if err != nil {
		return err
	}
	return h.show(w, r, http.StatusOK, id)
}

// govern records the outlets a published menu is the first of: from here on their
// published menus say what they sell. It is never undone, so that retiring the
// last menu does not put everything back on sale.
func govern(ctx context.Context, c *core.Change, id string) error {
	fresh, err := c.Q.GovernOutlets(ctx, sqlc.GovernOutletsParams{MenuID: id, Now: store.TS(c.Now)})
	if err != nil {
		return err
	}
	for _, outlet := range fresh {
		if err := c.Log(ctx, "outlet_catalogue.menus_adopted", "Outlet", outlet, nil, map[string]any{"menuId": id}); err != nil {
			return err
		}
	}
	return nil
}

// Move publishes or retires a menu its caller holds.
func (h *Handlers) Move(ctx context.Context, c *core.Change, menu sqlc.CatalogueMenu, to string) error {
	if err := rules.MenuTransition(string(menu.Status), to); err != nil {
		return err
	}
	action := "catalogue_menu.retired"
	if to == rules.Published {
		action = "catalogue_menu.published"
		// Its name may have been taken while it was retired.
		if menu.Status == rules.Retired {
			if err := free(ctx, c, menu.Name, menu.ID); err != nil {
				return err
			}
		}
		if err := h.ready(ctx, c, menu.ID); err != nil {
			return err
		}
	}
	if err := c.Q.SetMenuStatus(ctx, sqlc.SetMenuStatusParams{ID: menu.ID, Status: sqlc.CatalogueMenuStatus(to), Now: store.TS(c.Now)}); err != nil {
		return err
	}
	if to == rules.Published {
		if err := govern(ctx, c, menu.ID); err != nil {
			return err
		}
	}
	if err := storefront.Purge(ctx, c.Tx, c.MerchantID); err != nil {
		return err
	}
	return c.Log(ctx, action, "CatalogueMenu", menu.ID, map[string]any{"before": map[string]any{"status": menu.Status}, "after": map[string]any{"status": to}}, nil)
}
