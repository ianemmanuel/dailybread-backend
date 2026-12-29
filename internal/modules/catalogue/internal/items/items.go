// Package items is a merchant's menu items (menu architecture §5): their
// definition, photos and groups, their life from draft to archive, and the
// order they are shown in. Where an item is sold is package offerings.
package items

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/images"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/offerings"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/storefront"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/moderation"
)

// Handlers serve the merchant's item routes.
type Handlers struct{ *core.Env }

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	errBanned     = refuse(http.StatusForbidden, "MEAL_BANNED", "This item has been removed by DailyBread and can't be changed.")
	errName       = refuse(http.StatusConflict, "DUPLICATE_MEAL_NAME", "You already have an item with that name.")
	errType       = refuse(http.StatusBadRequest, "ITEM_TYPE_NOT_AVAILABLE", "That type of item can't be chosen any more. Pick another.")
	errDishType   = refuse(http.StatusBadRequest, "DISH_TYPE_NOT_AVAILABLE", "One of the dish types is no longer available. Reload and try again.")
	errTag        = refuse(http.StatusBadRequest, "TAG_NOT_AVAILABLE", "One of the cuisines or dietary tags is no longer available in your country. Reload and try again.")
	errImage      = refuse(http.StatusNotFound, "IMAGE_NOT_FOUND", "One of those photos is no longer on this item. Reload and try again.")
	errImageTwice = refuse(http.StatusBadRequest, "DUPLICATE_IMAGE", "The same photo was added twice.")
	errImages     = refuse(http.StatusBadRequest, "TOO_MANY_IMAGES", "You can add up to "+strconv.Itoa(rules.MaxImages)+" photos to an item.")
	errNoCurrency = refuse(http.StatusInternalServerError, "CURRENCY_NOT_CONFIGURED", "Your country's currency isn't set up yet. Contact support.")
)

// Context: GET /api/merchant/v1/catalogue/context. Everything the forms choose from.
func (h *Handlers) Context(w http.ResponseWriter, r *http.Request) error {
	ctx, m, q := r.Context(), h.Merchants.Member(r), h.Store.Q
	country, err := h.Merchants.Country(ctx, m.MerchantID)
	if err != nil {
		return err
	}
	at, err := h.Geography.Country(ctx, h.Store.DB(), country)
	if err != nil {
		return err
	}
	if at.Currency.Code == "" {
		return errNoCurrency
	}
	outlets, err := h.VisibleOutlets(ctx, m)
	if err != nil {
		return err
	}
	if outlets, err = h.Timed(ctx, m.MerchantID, outlets); err != nil {
		return err
	}
	sections, err := q.SectionsOf(ctx, m.MerchantID)
	if err != nil {
		return err
	}
	types, err := q.ItemTypes(ctx)
	if err != nil {
		return err
	}
	cuisines, err := q.CuisinesOffered(ctx, country)
	if err != nil {
		return err
	}
	tags, err := q.DietaryTagsOffered(ctx, country)
	if err != nil {
		return err
	}
	dishes, err := q.DishTypesOffered(ctx)
	if err != nil {
		return err
	}
	allergens, err := q.AllergensOffered(ctx, country)
	if err != nil {
		return err
	}
	type option struct {
		core.Ref
		Description *string `json:"description,omitempty"`
	}
	out := struct {
		Currency     core.Currency   `json:"currency"`
		Outlets      []core.Outlet   `json:"outlets"`
		Sections     []core.Ref      `json:"sections"`
		Types        []core.Ref      `json:"types"`
		Cuisines     []option        `json:"cuisines"`
		DietaryTags  []option        `json:"dietaryTags"`
		DishTypes    []option        `json:"dishTypes"`
		Allergens    []option        `json:"allergens"`
		Capabilities map[string]bool `json:"capabilities"`
		Limits       map[string]int  `json:"limits"`
	}{Currency: at.Currency, Outlets: outlets, Sections: []core.Ref{}, Types: []core.Ref{}, Cuisines: []option{}, DietaryTags: []option{}, DishTypes: []option{}, Allergens: []option{},
		Capabilities: map[string]bool{"author": m.Author, "soldOut": m.SoldOut, "soldOutEverywhere": m.Author},
		Limits: map[string]int{"images": rules.MaxImages, "cuisines": rules.MaxCuisines, "dietaryTags": rules.MaxDietaryTags, "dishTypes": rules.MaxDishTypes, "groupsPerItem": rules.MaxGroupsPerItem,
			"choicesPerGroup": rules.MaxChoicesPerGroup, "name": rules.MaxName, "description": rules.MaxDescription, "portionSize": rules.MaxPortion,
			"ingredients": rules.MaxIngredients, "prepTimeMinutes": rules.MaxPrepMinutes, "groupName": rules.MaxGroupName, "groupDescription": rules.MaxGroupDescription,
			"choiceName": rules.MaxChoiceName, "addOnName": rules.MaxAddOnName, "addOnDescription": rules.MaxAddOnDescription, "sectionName": rules.MaxSectionName,
			"priceMinor": rules.MaxPriceMinor, "slotsPerCombo": rules.MaxSlots, "itemsPerSlot": rules.MaxSlotItems, "slotName": rules.MaxSlotName,
			"menuName": rules.MaxMenuName, "menuDescription": rules.MaxMenuDescription, "menuItems": rules.MaxMenuItems, "menuWindows": rules.MaxMenuWindows, "menuDates": rules.MaxMenuDates}}
	for _, s := range sections {
		out.Sections = append(out.Sections, core.Ref{ID: s.ID, Name: s.Name})
	}
	for _, t := range types {
		if t.Status == "ACTIVE" {
			out.Types = append(out.Types, core.Ref{ID: t.ID, Name: t.Name})
		}
	}
	for _, c := range cuisines {
		out.Cuisines = append(out.Cuisines, option{core.Ref{ID: c.ID, Name: c.Name}, core.Str(c.Description)})
	}
	for _, t := range tags {
		out.DietaryTags = append(out.DietaryTags, option{core.Ref{ID: t.ID, Name: t.Name}, core.Str(t.Description)})
	}
	for _, t := range dishes {
		out.DishTypes = append(out.DishTypes, option{core.Ref{ID: t.ID, Name: t.Name}, core.Str(t.Description)})
	}
	for _, a := range allergens {
		out.Allergens = append(out.Allergens, option{core.Ref{ID: a.ID, Name: a.Name}, core.Str(a.Description)})
	}
	return httpx.OK(w, out)
}

// List: GET /api/merchant/v1/catalogue/items
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	ctx, m := r.Context(), h.Merchants.Member(r)
	outlets, err := h.VisibleOutlets(ctx, m)
	if err != nil {
		return err
	}
	page, size, err := core.Paging(r, 20, 200)
	if err != nil {
		return err
	}
	p := sqlc.ItemPageParams{MerchantID: m.MerchantID, Search: core.Query(r, "search"), Status: core.Query(r, "status"), SectionID: core.Query(r, "sectionId"),
		OutletID: core.Query(r, "outletId"), PageSize: int32(size), PageOffset: int32((page - 1) * size)} //nolint:gosec // bounded by Paging
	if p.Status != "" && !slices.Contains([]string{rules.Draft, rules.Active, rules.Archived}, p.Status) {
		return httpx.Validation(httpx.FieldError{Field: "status", Message: "must be DRAFT, ACTIVE or ARCHIVED"})
	}
	if p.OutletID != "" && !slices.ContainsFunc(outlets, func(o core.Outlet) bool { return o.ID == p.OutletID }) {
		return core.ErrOutletNotFound
	}
	rows, err := h.Store.Q.ItemPage(ctx, p)
	if err != nil {
		return err
	}
	ids, total := make([]string, len(rows)), int64(0)
	for i, x := range rows {
		ids[i], total = x.ID, x.Total
	}
	views, err := h.Views(ctx, h.Store.Q, ids, outlets)
	if err != nil {
		return err
	}
	return httpx.OK(w, core.Paged("items", views, total, page, size))
}

// Get: GET /api/merchant/v1/catalogue/items/{itemId}
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	return h.show(w, r, http.StatusOK, r.PathValue("itemId"))
}

func (h *Handlers) show(w http.ResponseWriter, r *http.Request, status int, id string) error {
	ctx, m := r.Context(), h.Merchants.Member(r)
	outlets, err := h.VisibleOutlets(ctx, m)
	if err != nil {
		return err
	}
	if err := h.own(ctx, m, id); err != nil {
		return err
	}
	views, err := h.Views(ctx, h.Store.Q, []string{id}, outlets)
	if err != nil {
		return err
	}
	if len(views) == 0 {
		return core.ErrItemNotFound
	}
	return httpx.Success(w, status, "", views[0])
}

func (h *Handlers) own(ctx context.Context, m core.Member, id string) error {
	found, err := h.Store.Q.ItemsByID(ctx, []string{id})
	if err == nil && (len(found) == 0 || found[0].MenuItem.MerchantId != m.MerchantID) {
		return core.ErrItemNotFound
	}
	return err
}

// ─── Saving ──────────────────────────────────────────────────────────────────

// photo is one entry of the submitted gallery: one the item has, or an upload.
type photo struct {
	ID       string `json:"id"`
	UploadID string `json:"uploadId"`
}

// slot is one part of a combo as submitted; id is the one it has already.
type slot struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Required bool   `json:"required"`
	Items    []struct {
		ItemID        string `json:"itemId"`
		UpchargeMinor *int   `json:"upchargeMinor"`
	} `json:"items"`
}

type body struct {
	// IsCombo makes a new item a combo; an item never becomes one, or stops being one.
	IsCombo         bool             `json:"isCombo"`
	Slots           []slot           `json:"slots"`
	Name            string           `json:"name"`
	Description     *string          `json:"description"`
	PortionSize     *string          `json:"portionSize"`
	Ingredients     *string          `json:"ingredients"`
	PrepTimeMinutes *int             `json:"prepTimeMinutes"`
	BasePriceMinor  *int             `json:"basePriceMinor"`
	TypeID          *string          `json:"typeId"`
	SectionID       *string          `json:"sectionId"`
	Allergens       core.Declaration `json:"allergens"`
	CuisineIDs      []string         `json:"cuisineIds"`
	DietaryTagIDs   []string         `json:"dietaryTagIds"`
	// DishTypeIDs, in the merchant's order. Absent, they stay: a client from before
	// there were any does not take them away.
	DishTypeIDs       *[]string          `json:"dishTypeIds"`
	GroupIDs          []string           `json:"groupIds"`
	Images            []photo            `json:"images"`
	ExpectedUpdatedAt *httpx.Time        `json:"expectedUpdatedAt"`
	Offerings         []offerings.Change `json:"offerings"` // on create only
	// AcknowledgedChanges are the scheduled changes the merchant was shown.
	AcknowledgedChanges []string `json:"acknowledgedChanges"`

	price int
}

var fields = []string{"name", "description", "portionSize", "ingredients", "prepTimeMinutes", "basePriceMinor", "typeId", "sectionId", "allergens",
	"cuisineIds", "dietaryTagIds", "groupIds", "slots", "images"}

// clean checks what needs no database.
func (b *body) clean() (err error) {
	if b.Name, err = rules.Name(b.Name, "An item", rules.MaxName); err != nil {
		return err
	}
	if b.Description, err = rules.Text(b.Description, "The description", rules.MaxDescription); err != nil {
		return err
	}
	if b.PortionSize, err = rules.Text(b.PortionSize, "The portion size", rules.MaxPortion); err != nil {
		return err
	}
	if b.Ingredients, err = rules.Text(b.Ingredients, "The ingredients", rules.MaxIngredients); err != nil {
		return err
	}
	if err = rules.PrepMinutes(b.PrepTimeMinutes); err != nil {
		return err
	}
	if b.price, err = rules.Price(b.BasePriceMinor); err != nil {
		return err
	}
	if b.CuisineIDs, err = rules.Tags(b.CuisineIDs, rules.MaxCuisines, "cuisines"); err != nil {
		return err
	}
	if b.DietaryTagIDs, err = rules.Tags(b.DietaryTagIDs, rules.MaxDietaryTags, "dietary tags"); err != nil {
		return err
	}
	if b.DishTypeIDs != nil {
		ids, err := rules.Tags(*b.DishTypeIDs, rules.MaxDishTypes, "dish types")
		if err != nil {
			return err
		}
		b.DishTypeIDs = &ids
	}
	if b.GroupIDs = rules.Unique(b.GroupIDs); len(b.GroupIDs) > rules.MaxGroupsPerItem {
		return refuse(http.StatusBadRequest, "TOO_MANY_GROUPS", "An item can use up to "+strconv.Itoa(rules.MaxGroupsPerItem)+" groups.")
	}
	if err = b.cleanSlots(); err != nil {
		return err
	}
	if len(b.Images) > rules.MaxImages {
		return errImages
	}
	seen := map[photo]bool{}
	for _, p := range b.Images {
		if (p.ID == "") == (p.UploadID == "") {
			return refuse(http.StatusBadRequest, "INVALID_FIELD", "Each photo is either one the item has or an upload.")
		}
		if seen[p] {
			return errImageTwice
		}
		seen[p] = true
	}
	return nil
}

func (b *body) uploads() []string {
	out := []string{}
	for _, p := range b.Images {
		if p.UploadID != "" {
			out = append(out, p.UploadID)
		}
	}
	return out
}

// Create: POST /api/merchant/v1/catalogue/items. The item is a draft, offered
// where the request says.
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	id, err := h.save(r.Context(), h.Merchants.Member(r), "", &b)
	if err != nil {
		return err
	}
	return h.show(w, r, http.StatusCreated, id)
}

// Update: PUT /api/merchant/v1/catalogue/items/{itemId}
func (h *Handlers) Update(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := core.Whole(w, r, &b, append(fields, "expectedUpdatedAt")...); err != nil {
		return err
	}
	if b.Offerings != nil {
		return refuse(http.StatusBadRequest, "UNSUPPORTED_FIELD", "Where an item is offered is saved by itself.")
	}
	id, err := h.save(r.Context(), h.Merchants.Member(r), r.PathValue("itemId"), &b)
	if err != nil {
		return err
	}
	return h.show(w, r, http.StatusOK, id)
}

// save writes the item, new when id is "". With new photos the write is tried
// first without them and given up: a save that would be refused never
// processes one, and no transaction is open while they are.
func (h *Handlers) save(ctx context.Context, m core.Member, id string, b *body) (string, error) {
	if err := b.clean(); err != nil {
		return "", err
	}
	country, err := h.Merchants.Country(ctx, m.MerchantID)
	if err != nil {
		return "", err
	}
	uploads := b.uploads()
	var published []images.Published
	if len(uploads) > 0 {
		pending := make([]images.Published, len(uploads))
		for i, u := range uploads {
			pending[i] = images.Published{UploadID: u, OriginalKey: "pending/" + u, ImageKey: "pending/" + u}
		}
		if _, _, err := h.write(ctx, m, country, id, b, pending, true); !errors.Is(err, core.ErrPreview) && !errors.Is(err, core.ErrSame) {
			return "", err
		}
		if published, err = h.Images.Publish(ctx, m.MerchantID, uploads, images.Item); err != nil {
			return "", err
		}
	}
	saved, dropped, err := h.write(ctx, m, country, id, b, published, false)
	if errors.Is(err, core.ErrSame) {
		return id, nil
	}
	if err != nil {
		h.Images.Withdraw(ctx, published)
		return "", err
	}
	h.Images.Unstage(ctx, m.MerchantID, uploads...)
	for _, d := range dropped {
		h.Images.Remove(ctx, d.OriginalKey, d.ImageKey)
	}
	return saved, nil
}

func (h *Handlers) write(ctx context.Context, m core.Member, country, id string, b *body, photos []images.Published, preview bool) (string, []sqlc.DropParkedImagesRow, error) {
	var dropped []sqlc.DropParkedImagesRow
	err := h.Author(ctx, m, func(c *core.Change) error {
		creating := id == ""
		var item sqlc.MenuItem
		var before map[string]any
		var err error
		if creating {
			if item, err = c.Q.InsertItem(ctx, sqlc.InsertItemParams{MerchantID: m.MerchantID, Name: b.Name, BasePriceMinor: int32(b.price), IsCombo: b.IsCombo, Now: store.TS(c.Now)}); err != nil { //nolint:gosec // bounded
				return err
			}
			id = item.ID
			defer func() {
				if preview {
					id = "" // it was never kept
				}
			}()
		} else {
			if item, err = Lock(ctx, c, id); err != nil {
				return err
			}
			if err = core.Same(b.ExpectedUpdatedAt, item.UpdatedAt.Time); err != nil {
				return err
			}
			if before, err = h.snapshot(ctx, c.Q, id); err != nil {
				return err
			}
			if err = unscheduled(ctx, c, item, b.price, b.AcknowledgedChanges); err != nil {
				return err
			}
		}
		if err = h.references(ctx, c, country, &item, b); err != nil {
			return err
		}
		if err = h.fields(ctx, c, &item, b, creating); err != nil {
			return err
		}
		if dropped, err = gallery(ctx, c, id, b.Images, photos); err != nil {
			return err
		}
		if err = c.Q.ClearItemGroups(ctx, id); err != nil {
			return err
		}
		if err = c.Q.AddItemGroups(ctx, sqlc.AddItemGroupsParams{ItemID: id, MerchantID: m.MerchantID, GroupIds: b.GroupIDs}); err != nil {
			return err
		}
		if err = c.Recheck(ctx, []string{id}, false); err != nil {
			return err
		}
		if err = holds(ctx, c, item); err != nil {
			return err
		}
		after, err := h.snapshot(ctx, c.Q, id)
		if err != nil {
			return err
		}
		if creating {
			err = c.Log(ctx, "menu_item.created", "MenuItem", id, map[string]any{"after": after}, nil)
		} else if changes := core.Diff(before, after); changes == nil {
			return core.ErrSame
		} else {
			err = c.Log(ctx, "menu_item.updated", "MenuItem", id, changes, nil)
		}
		if err != nil {
			return err
		}
		if creating && len(b.Offerings) > 0 {
			if err := (&offerings.Handlers{Env: h.Env}).Apply(ctx, c, m, item, b.Offerings, nil); err != nil {
				return err
			}
		}
		if preview {
			return core.ErrPreview
		}
		return nil
	})
	return id, dropped, err
}

// Lock reads the merchant's item for a change; a banned one takes none.
func Lock(ctx context.Context, c *core.Change, id string) (sqlc.MenuItem, error) {
	item, err := c.Q.ItemForUpdate(ctx, sqlc.ItemForUpdateParams{ID: id, MerchantID: c.MerchantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return item, core.ErrItemNotFound
	}
	if err == nil && item.AdminStatus == rules.Banned {
		return item, errBanned
	}
	return item, err
}

// unscheduled refuses another price while one the merchant was not shown is
// scheduled.
func unscheduled(ctx context.Context, c *core.Change, item sqlc.MenuItem, price int, acknowledged []string) error {
	if price == int(item.BasePriceMinor) {
		return nil
	}
	waiting, err := c.Q.PendingOfItems(ctx, []string{item.ID})
	if err != nil {
		return err
	}
	return c.Seen(slices.DeleteFunc(waiting, func(x sqlc.CatalogueScheduledChange) bool { return x.OutletId.Valid }), acknowledged)
}

// holds checks an item as it now is: a price at every outlet; and on the menu
// all it needs there, as do the combos it is a part of.
func holds(ctx context.Context, c *core.Change, item sqlc.MenuItem) error {
	now, err := core.Load(ctx, c.Q, []string{item.ID})
	if err != nil {
		return err
	}
	if len(now) == 0 {
		return core.ErrItemNotFound
	}
	if item.Status != rules.Active {
		err = now[0].Prices()
	} else {
		err = now[0].Ready()
	}
	if err != nil || item.IsCombo {
		return err
	}
	return c.CombosHold(ctx, item.ID)
}

// Price gives an item its caller holds another price: a scheduled change.
// core.ErrSame when it has that price already.
func Price(ctx context.Context, c *core.Change, item sqlc.MenuItem, price int) error {
	if price == int(item.BasePriceMinor) {
		return core.ErrSame
	}
	if err := c.Q.SetItemPrice(ctx, sqlc.SetItemPriceParams{ID: item.ID, BasePriceMinor: int32(price), Now: store.TS(c.Now)}); err != nil { //nolint:gosec // bounded by the rules
		return err
	}
	if err := holds(ctx, c, item); err != nil {
		return err
	}
	return c.Log(ctx, "menu_item.updated", "MenuItem", item.ID,
		map[string]any{"before": map[string]any{"basePriceMinor": item.BasePriceMinor}, "after": map[string]any{"basePriceMinor": price}}, nil)
}

// references checks everything the item points at.
func (h *Handlers) references(ctx context.Context, c *core.Change, country string, item *sqlc.MenuItem, b *body) error {
	if taken, err := c.Q.ItemNameTaken(ctx, sqlc.ItemNameTakenParams{MerchantID: c.MerchantID, Name: b.Name, ExceptID: item.ID}); err != nil || taken {
		return errors.Join(err, when(taken, errName))
	}
	if b.TypeID != nil {
		if ok, err := c.Q.ItemTypeActive(ctx, *b.TypeID); err != nil || !ok {
			return errors.Join(err, when(!ok, errType))
		}
	}
	if b.SectionID != nil {
		if _, err := c.Q.SectionForUpdate(ctx, sqlc.SectionForUpdateParams{ID: *b.SectionID, MerchantID: c.MerchantID}); errors.Is(err, pgx.ErrNoRows) {
			return core.ErrSectionNotFound
		} else if err != nil {
			return err
		}
	}
	// A tag withdrawn since the item got it may stay: only choosing it is refused.
	if len(b.CuisineIDs) > 0 {
		offered, err := c.Q.CuisinesOffered(ctx, country)
		if err != nil {
			return err
		}
		has, err := c.Q.CuisinesOfItems(ctx, []string{item.ID})
		if err != nil {
			return err
		}
		for _, id := range b.CuisineIDs {
			if !slices.ContainsFunc(offered, func(x sqlc.CuisinesOfferedRow) bool { return x.ID == id }) &&
				!slices.ContainsFunc(has, func(x sqlc.CuisinesOfItemsRow) bool { return x.ID == id }) {
				return errTag
			}
		}
	}
	if len(b.DietaryTagIDs) > 0 {
		offered, err := c.Q.DietaryTagsOffered(ctx, country)
		if err != nil {
			return err
		}
		has, err := c.Q.DietaryTagsOfItems(ctx, []string{item.ID})
		if err != nil {
			return err
		}
		for _, id := range b.DietaryTagIDs {
			if !slices.ContainsFunc(offered, func(x sqlc.DietaryTagsOfferedRow) bool { return x.ID == id }) &&
				!slices.ContainsFunc(has, func(x sqlc.DietaryTagsOfItemsRow) bool { return x.ID == id }) {
				return errTag
			}
		}
	}
	if b.DishTypeIDs != nil && len(*b.DishTypeIDs) > 0 {
		ok, err := c.Q.DishTypesChoosable(ctx, sqlc.DishTypesChoosableParams{Ids: *b.DishTypeIDs, ItemID: item.ID})
		if err != nil {
			return err
		}
		if len(ok) != len(*b.DishTypeIDs) {
			return errDishType
		}
	}
	declared, err := c.Q.AllergensOfItems(ctx, []string{item.ID})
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
	own, err := c.Q.OwnGroupIDs(ctx, sqlc.OwnGroupIDsParams{Ids: b.GroupIDs, MerchantID: c.MerchantID})
	if err != nil {
		return err
	}
	if len(own) != len(b.GroupIDs) {
		return core.ErrGroupNotFound
	}
	return parts(ctx, c, *item, b)
}

func when(is bool, err error) error {
	if is {
		return err
	}
	return nil
}

// fields writes the item's own row, its tags and its declaration, and screens
// its words when they are not the ones that were screened.
func (h *Handlers) fields(ctx context.Context, c *core.Change, item *sqlc.MenuItem, b *body, creating bool) error {
	p := sqlc.UpdateItemParams{ID: item.ID, SectionID: store.TextPtr(b.SectionID), TypeID: store.TextPtr(b.TypeID), Name: b.Name, Description: store.TextPtr(b.Description),
		PortionSize: store.TextPtr(b.PortionSize), PrepTimeMinutes: core.Int4(b.PrepTimeMinutes), Ingredients: store.TextPtr(b.Ingredients),
		BasePriceMinor: int32(b.price), Position: item.Position, Now: store.TS(c.Now)} //nolint:gosec // bounded by the rules
	if creating || p.SectionID != item.SectionId { // last in the section it goes to
		var err error
		if p.Position, err = c.Q.NextItemPosition(ctx, sqlc.NextItemPositionParams{MerchantID: c.MerchantID, SectionID: p.SectionID}); err != nil {
			return err
		}
	}
	if creating && !p.SectionID.Valid && p.Position > 0 {
		p.Position-- // the draft itself is already counted among those without a section
	}
	if b.Allergens.Declared {
		if p.AllergensDeclaredAt = item.AllergensDeclaredAt; !p.AllergensDeclaredAt.Valid {
			p.AllergensDeclaredAt = store.TS(c.Now)
		}
	}
	if err := c.Q.UpdateItem(ctx, p); err != nil {
		return err
	}
	renamed, err := saveSlots(ctx, c, *item, b)
	if err != nil {
		return err
	}
	if creating || renamed || p.Name != item.Name || p.Description != item.Description || p.PortionSize != item.PortionSize || p.Ingredients != item.Ingredients {
		words := []moderation.Field{{Name: rules.FlagName, Value: b.Name}, field(rules.FlagDescription, b.Description),
			field(rules.FlagPortion, b.PortionSize), field(rules.FlagIngredients, b.Ingredients)}
		for _, s := range b.Slots {
			words = append(words, moderation.Field{Name: rules.FlagOption, Value: s.Name})
		}
		flags := core.Screen(words...)
		status, at := core.Held(flags, c.Now)
		if item.Status == rules.Draft {
			at = nil // it enters the queue when it is put on the menu
		}
		// Its groups' flag, if any, is put back by Recheck.
		if err := c.Q.SetItemReview(ctx, sqlc.SetItemReviewParams{ID: item.ID, ReviewStatus: status, FlagReasons: flags, FlaggedAt: store.TSPtr(at), Now: store.TS(c.Now)}); err != nil {
			return err
		}
	}
	if err := c.Q.ClearItemCuisines(ctx, sqlc.ClearItemCuisinesParams{ID: item.ID, Keep: b.CuisineIDs}); err != nil {
		return err
	}
	if err := c.Q.AddItemCuisines(ctx, sqlc.AddItemCuisinesParams{ID: item.ID, CuisineIds: b.CuisineIDs}); err != nil {
		return err
	}
	if err := c.Q.ClearItemDietaryTags(ctx, sqlc.ClearItemDietaryTagsParams{ID: item.ID, Keep: b.DietaryTagIDs}); err != nil {
		return err
	}
	if err := c.Q.AddItemDietaryTags(ctx, sqlc.AddItemDietaryTagsParams{ID: item.ID, TagIds: b.DietaryTagIDs}); err != nil {
		return err
	}
	if b.DishTypeIDs != nil {
		if err := c.Q.ClearItemDishTypes(ctx, item.ID); err != nil {
			return err
		}
		if err := c.Q.AddItemDishTypes(ctx, sqlc.AddItemDishTypesParams{ID: item.ID, TypeIds: *b.DishTypeIDs}); err != nil {
			return err
		}
	}
	if err := c.Q.ClearItemAllergens(ctx, item.ID); err != nil {
		return err
	}
	for _, a := range b.Allergens.Entries {
		if err := c.Q.AddItemAllergen(ctx, sqlc.AddItemAllergenParams{ID: item.ID, AllergenID: a.AllergenID, Presence: sqlc.AllergenPresence(a.Presence)}); err != nil {
			return err
		}
	}
	return nil
}

func field(flag string, v *string) moderation.Field {
	if v == nil {
		return moderation.Field{Name: flag}
	}
	return moderation.Field{Name: flag, Value: *v}
}

// gallery puts the photos in the submitted order. One that stays is only moved;
// it returns the ones that went.
func gallery(ctx context.Context, c *core.Change, id string, want []photo, uploaded []images.Published) ([]sqlc.DropParkedImagesRow, error) {
	has, err := c.Q.ImagesOfItems(ctx, []string{id})
	if err != nil {
		return nil, err
	}
	if err := c.Q.ParkImages(ctx, id); err != nil {
		return nil, err
	}
	for i, p := range want {
		at := int32(i) //nolint:gosec // at most MaxImages
		if p.UploadID == "" {
			if !slices.ContainsFunc(has, func(x sqlc.MenuItemImage) bool { return x.ID == p.ID }) {
				return nil, errImage
			}
			if err := c.Q.PlaceImage(ctx, sqlc.PlaceImageParams{ID: p.ID, MenuItemID: id, Position: at}); err != nil {
				return nil, err
			}
			continue
		}
		n := slices.IndexFunc(uploaded, func(x images.Published) bool { return x.UploadID == p.UploadID })
		if n < 0 {
			return nil, errImage
		}
		u := uploaded[n]
		if err := c.Q.InsertImage(ctx, sqlc.InsertImageParams{MenuItemID: id, Position: at, OriginalKey: u.OriginalKey, ImageKey: u.ImageKey,
			Width: int32(u.Width), Height: int32(u.Height), BlurDataUrl: u.Blur, Now: store.TS(c.Now)}); err != nil { //nolint:gosec // at most 1600
			return nil, err
		}
	}
	return c.Q.DropParkedImages(ctx, id)
}

// snapshot is what the audit compares: the item as the merchant defines it.
func (h *Handlers) snapshot(ctx context.Context, q *sqlc.Queries, id string) (map[string]any, error) {
	vs, err := h.Views(ctx, q, []string{id}, nil)
	if err != nil {
		return nil, err
	}
	if len(vs) == 0 {
		return nil, core.ErrItemNotFound
	}
	v := vs[0]
	groups, dishes, photos := []core.Ref{}, []core.Ref{}, []string{}
	for _, t := range v.DishTypes {
		dishes = append(dishes, core.Ref{ID: t.ID, Name: t.Name})
	}
	for _, g := range v.Groups {
		groups = append(groups, core.Ref{ID: g.ID, Name: g.Name})
	}
	for _, p := range v.Images {
		photos = append(photos, p.ID)
	}
	out := map[string]any{"name": v.Name, "description": text(v.Description), "portionSize": text(v.PortionSize), "ingredients": text(v.Ingredients),
		"prepTimeMinutes": number(v.PrepTimeMinutes), "basePriceMinor": v.BasePriceMinor, "type": nil, "section": nil,
		"allergens": nil, "cuisines": v.Cuisines, "dietaryTags": v.DietaryTags, "dishTypes": dishes, "groups": groups, "images": photos}
	if v.IsCombo {
		out["slots"] = v.Slots
	}
	if v.Type != nil {
		out["type"] = v.Type.Name
	}
	if v.Section != nil {
		out["section"] = *v.Section
	}
	if v.Allergens != nil {
		out["allergens"] = v.Allergens
	}
	return out, nil
}

func text(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}

func number(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

// ─── Status, deletion, order ─────────────────────────────────────────────────

// SetStatus: POST /api/merchant/v1/catalogue/items/{itemId}/status: put it on
// the menu, archive it, or bring it back.
func (h *Handlers) SetStatus(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Status            string      `json:"status"`
		ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	ctx, id := r.Context(), r.PathValue("itemId")
	err := h.Author(ctx, h.Merchants.Member(r), func(c *core.Change) error {
		item, err := Lock(ctx, c, id)
		if err != nil {
			return err
		}
		if err := core.Same(b.ExpectedUpdatedAt, item.UpdatedAt.Time); err != nil {
			return err
		}
		if err := rules.MerchantTransition(string(item.Status), b.Status); err != nil {
			return err
		}
		if b.Status == rules.Active {
			now, err := core.Load(ctx, c.Q, []string{id})
			if err != nil {
				return err
			}
			if err := now[0].Ready(); err != nil {
				return err
			}
		}
		p := sqlc.SetItemStatusParams{ID: id, Status: sqlc.MenuItemStatus(b.Status), FlaggedAt: item.FlaggedAt, Now: store.TS(c.Now)}
		if item.Status == rules.Draft && item.ReviewStatus == rules.Flagged {
			p.FlaggedAt = store.TS(c.Now) // now an admin is asked
		}
		if err := c.Q.SetItemStatus(ctx, p); err != nil {
			return err
		}
		if b.Status == rules.Archived {
			if err := storefront.Purge(ctx, c.Tx, c.MerchantID); err != nil {
				return err
			}
		}
		return c.Log(ctx, "menu_item.status_changed", "MenuItem", id,
			map[string]any{"before": map[string]any{"status": item.Status}, "after": map[string]any{"status": b.Status}}, nil)
	})
	if err != nil {
		return err
	}
	return h.show(w, r, http.StatusOK, id)
}

// Delete: DELETE /api/merchant/v1/catalogue/items/{itemId}. The row stays.
func (h *Handlers) Delete(w http.ResponseWriter, r *http.Request) error {
	ctx, id := r.Context(), r.PathValue("itemId")
	err := h.Author(ctx, h.Merchants.Member(r), func(c *core.Change) error {
		item, err := Lock(ctx, c, id)
		if err != nil {
			return err
		}
		combos, err := c.Q.CombosWith(ctx, []string{id})
		if err != nil {
			return err
		}
		if len(combos) > 0 {
			return refuse(http.StatusConflict, "ITEM_IN_COMBO", "This is part of \""+combos[0].Name+"\". Take it out of that combo first, or archive it instead.")
		}
		if err := c.Q.DeleteItem(ctx, sqlc.DeleteItemParams{ID: id, Now: store.TS(c.Now)}); err != nil {
			return err
		}
		if err := storefront.Purge(ctx, c.Tx, c.MerchantID); err != nil {
			return err
		}
		return c.Log(ctx, "menu_item.deleted", "MenuItem", id, map[string]any{"before": map[string]any{"name": item.Name, "status": item.Status}}, nil)
	})
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"id": id, "deleted": true})
}

// Order: PUT /api/merchant/v1/catalogue/items/order: the whole of one section,
// or of the items without one.
func (h *Handlers) Order(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		SectionID *string  `json:"sectionId"`
		ItemIDs   []string `json:"itemIds"`
	}
	if err := core.Whole(w, r, &b, "sectionId", "itemIds"); err != nil {
		return err
	}
	ctx := r.Context()
	err := h.Author(ctx, h.Merchants.Member(r), func(c *core.Change) error {
		section := store.TextPtr(b.SectionID)
		if section.Valid {
			if _, err := c.Q.SectionForUpdate(ctx, sqlc.SectionForUpdateParams{ID: section.String, MerchantID: c.MerchantID}); errors.Is(err, pgx.ErrNoRows) {
				return core.ErrSectionNotFound
			} else if err != nil {
				return err
			}
		}
		has, err := c.Q.ItemIDsInSection(ctx, sqlc.ItemIDsInSectionParams{MerchantID: c.MerchantID, SectionID: section})
		if err != nil {
			return err
		}
		if err := rules.Ordering(b.ItemIDs, has); err != nil {
			return err
		}
		if slices.Equal(b.ItemIDs, has) {
			return core.ErrSame
		}
		if err := c.Q.ReorderItems(ctx, sqlc.ReorderItemsParams{Ids: b.ItemIDs, MerchantID: c.MerchantID, Now: store.TS(c.Now)}); err != nil {
			return err
		}
		entity, id := "MenuSection", section.String
		if !section.Valid { // the items without a section are the merchant's own list
			entity, id = "MerchantAccount", c.MerchantID
		}
		return c.Log(ctx, "menu_section.reordered", entity, id, map[string]any{"before": map[string]any{"itemIds": has}, "after": map[string]any{"itemIds": b.ItemIDs}}, nil)
	})
	if err := core.Done(err); err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"sectionId": b.SectionID, "itemIds": b.ItemIDs})
}

// ─── Photos ──────────────────────────────────────────────────────────────────

// Upload: POST /api/merchant/v1/catalogue/images/uploads: where to put one photo.
func (h *Handlers) Upload(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		ContentType string `json:"contentType"`
		FileSize    int64  `json:"fileSize"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	id, url, err := h.Images.Stage(r.Context(), h.Merchants.Member(r).MerchantID, b.ContentType, b.FileSize)
	if err != nil {
		return err
	}
	return httpx.Created(w, map[string]string{"uploadId": id, "uploadUrl": url})
}

// Discard: DELETE /api/merchant/v1/catalogue/images/uploads/{uploadId}
func (h *Handlers) Discard(w http.ResponseWriter, r *http.Request) error {
	h.Images.Unstage(r.Context(), h.Merchants.Member(r).MerchantID, r.PathValue("uploadId"))
	return httpx.OK(w, map[string]bool{"discarded": true})
}
