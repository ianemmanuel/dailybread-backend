// Package foodtags is the platform's cuisines and dietary tags: what a merchant
// describes itself and its food with. The list is one for every country; each
// country offers what it chooses of it. An entry is withdrawn by its status and
// never deleted: what chose it keeps it.
//
// A code and a slug are given once, when an entry is made. A rename changes what
// people read, never the entry's public address.
package foodtags

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/images"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/storefront"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Kind is one of the two lists.
type Kind string

const (
	Cuisine Kind = "CUISINE"
	Dietary Kind = "DIETARY_TAG"
)

// entity and link name what the audit trail says changed; verb begins its actions.
func (k Kind) entity() (entity, link, verb string) {
	if k == Cuisine {
		return "Cuisine", "CuisineCountry", "cuisine"
	}
	return "DietaryTag", "DietaryTagCountry", "dietary_tag"
}

// Handlers serve one of the lists to the ERP, and the cuisines to customers.
type Handlers struct {
	*core.Env
	Kind Kind
}

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	errGlobal   = refuse(http.StatusForbidden, "GLOBAL_SCOPE_REQUIRED", "This list is shared by every country: only a global admin can change it. You can choose what your own country offers of it.")
	errNotFound = refuse(http.StatusNotFound, "NOT_FOUND", "That entry doesn't exist")
	errTaken    = refuse(http.StatusConflict, "DUPLICATE_RECORD", "An entry with this name already exists")
	errCountry  = refuse(http.StatusNotFound, "COUNTRY_NOT_FOUND", "Country not found")
	errInactive = refuse(http.StatusBadRequest, "TAG_NOT_ACTIVE", "This is withdrawn everywhere, so a country cannot start offering it")
)

const (
	suspended = "SUSPENDED"
	withdrawn = "DEPRECATED"
)

type actor struct {
	id    string
	scope iam.Scope
	perms iam.PermissionSet
}

func actorOf(r *http.Request) actor {
	a, _ := iam.ActorFrom(r.Context())
	au, _ := iam.AdminAuthorityOf(a)
	return actor{a.ID, au.Scope, au.Permissions}
}

// own is the one country the admin works in, "" for a global admin.
func (a actor) own() string {
	if ids := a.scope.CountryIDs(); !a.scope.IsGlobal() && len(ids) == 1 {
		return ids[0]
	}
	return a.scope.MarketCountryID()
}

// reads: a market admin reads its country's choices, and does not make them.
func (a actor) reads(countryID string) bool {
	return a.scope.IsGlobal() || slices.Contains(a.scope.CountryIDs(), countryID) || countryID == a.scope.MarketCountryID()
}

// inView is the country asked for, or the admin's own; "" is none. One outside
// the scope does not exist.
func (h *Handlers) inView(r *http.Request, a actor) (core.Country, error) {
	id := core.Query(r, "countryId")
	if id == "" {
		id = a.own()
	}
	if id == "" {
		return core.Country{}, nil
	}
	return h.country(r.Context(), id, a.reads(id))
}

func (h *Handlers) country(ctx context.Context, id string, allowed bool) (core.Country, error) {
	if !allowed {
		return core.Country{}, errCountry
	}
	c, err := h.Geography.Country(ctx, h.Store.DB(), id)
	if errors.Is(err, core.ErrNoCountry) {
		return c, errCountry
	}
	return c, err
}

type row struct {
	ID          string  `json:"id"`
	Code        string  `json:"code"`
	Slug        string  `json:"slug"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Status      string  `json:"status"`
	// CountryCount is how many countries offer it, MerchantCount how many merchants
	// say it of themselves, among those the admin sees.
	CountryCount  int `json:"countryCount"`
	MerchantCount int `json:"merchantCount"`
	// EnabledInCountry: whether the country in view offers it; null without one.
	EnabledInCountry *bool           `json:"enabledInCountry"`
	Image            *images.Picture `json:"image"`
	// HasImage tells a cuisine without a picture from one that cannot be shown now.
	HasImage  bool       `json:"hasImage"`
	CreatedAt httpx.Time `json:"createdAt"`
	UpdatedAt httpx.Time `json:"updatedAt"`
}

func (h *Handlers) present(t sqlc.TagsRow, countryID string, chosen map[string]int) row {
	out := row{ID: t.ID, Code: t.Code, Slug: t.Slug, Name: t.Name, Description: core.Str(t.Description), Status: string(t.Status), CountryCount: int(t.Countries),
		MerchantCount: chosen[t.ID], Image: h.Images.CuisineView(t.ImageKey, t.ImageBlurDataUrl, t.ImageAlt, t.ImageWidth, t.ImageHeight), HasImage: t.ImageKey.Valid,
		CreatedAt: httpx.Time(t.CreatedAt.Time), UpdatedAt: httpx.Time(t.UpdatedAt.Time)}
	if countryID != "" {
		out.EnabledInCountry = &t.Enabled
	}
	return out
}

// among are the countries whose merchants the admin counts: nil is every one.
func (a actor) among(countryID string) []string {
	if countryID != "" {
		return []string{countryID}
	}
	if a.scope.IsGlobal() {
		return nil
	}
	return append([]string{}, a.scope.CountryIDs()...)
}

type rights struct {
	// CanManage the list itself; CanOffer: choose what the country in view offers.
	CanManage bool `json:"canManage"`
	CanOffer  bool `json:"canOffer"`
}

func (a actor) may(countryID string) rights {
	w := a.perms.Has(iam.PermSettingsFoodTagsWrite)
	return rights{w && a.scope.IsGlobal(), w && countryID != "" && a.scope.IsCountryWide() && a.scope.Covers(countryID, "")}
}

// List: GET /api/admin/v1/catalogue/{cuisines|dietary-tags}?countryId=&search=&status=&availability=
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	ctx, a := r.Context(), actorOf(r)
	c, err := h.inView(r, a)
	if err != nil {
		return err
	}
	page, size, err := core.Paging(r, 20, 100)
	if err != nil {
		return err
	}
	p := sqlc.TagsParams{Kind: string(h.Kind), CountryID: c.ID, Search: core.Query(r, "search"), Status: core.Query(r, "status"), Availability: core.Query(r, "availability"),
		PageSize: int32(size), PageOffset: int32((page - 1) * size)} //nolint:gosec // Paging bounds both
	if p.Status != "" && !slices.Contains([]string{rules.Active, suspended, withdrawn}, p.Status) {
		return httpx.Validation(httpx.FieldError{Field: "status", Message: "must be ACTIVE, SUSPENDED or DEPRECATED"})
	}
	if p.Availability != "" && (c.ID == "" || p.Availability != "ENABLED" && p.Availability != "DISABLED") {
		return httpx.Validation(httpx.FieldError{Field: "availability", Message: "must be ENABLED or DISABLED, with a country"})
	}
	rows, err := h.Store.Q.Tags(ctx, p)
	if err != nil {
		return err
	}
	totals, err := h.Store.Q.TagTotals(ctx, sqlc.TagTotalsParams{Kind: p.Kind, CountryID: c.ID})
	if err != nil {
		return err
	}
	_, chosen, err := h.Merchants.ProfileTags(ctx, h.Store.DB(), a.among(c.ID))
	if err != nil {
		return err
	}
	out, total := make([]row, len(rows)), int64(0)
	for i, t := range rows {
		out[i], total = h.present(t, c.ID, chosen), t.Total
	}
	view := core.Paged("tags", out, total, page, size)
	view["activeTotal"], view["country"], view["countryEnabledCount"] = totals.Active, nil, nil
	if c.ID != "" {
		view["country"], view["countryEnabledCount"] = core.Ref{ID: c.ID, Name: c.Name}, totals.Enabled
	}
	may := a.may(c.ID)
	view["canManage"], view["canOffer"] = may.CanManage, may.CanOffer
	return httpx.OK(w, view)
}

// Get: GET …/{tagId}: with the countries that offer it.
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	return h.show(w, r, http.StatusOK, r.PathValue("tagId"))
}

func (h *Handlers) show(w http.ResponseWriter, r *http.Request, status int, id string) error {
	ctx, a := r.Context(), actorOf(r)
	c, err := h.inView(r, a)
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.Tags(ctx, sqlc.TagsParams{Kind: string(h.Kind), CountryID: c.ID, ID: id, PageSize: 1})
	if err != nil {
		return err
	}
	if id == "" || len(rows) == 0 {
		return errNotFound
	}
	_, chosen, err := h.Merchants.ProfileTags(ctx, h.Store.DB(), a.among(c.ID))
	if err != nil {
		return err
	}
	ids, err := h.Store.Q.TagCountries(ctx, id)
	if err != nil {
		return err
	}
	names, err := h.Geography.CountryNames(ctx, h.Store.DB(), ids)
	if err != nil {
		return err
	}
	countries := []core.Ref{}
	for id, name := range names {
		countries = append(countries, core.Ref{ID: id, Name: name})
	}
	slices.SortFunc(countries, func(a, b core.Ref) int { return strings.Compare(a.Name+a.ID, b.Name+b.ID) })
	return httpx.Success(w, status, "", struct {
		row
		Countries []core.Ref `json:"countries"`
		rights
	}{h.present(rows[0], c.ID, chosen), countries, a.may(c.ID)})
}

// ─── The list ────────────────────────────────────────────────────────────────

type body struct {
	Name              *string     `json:"name"`
	Description       *string     `json:"description"`
	Status            *string     `json:"status"`
	ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
}

func (b *body) Validate() []httpx.FieldError {
	var errs []httpx.FieldError
	if b.Name != nil {
		if *b.Name = strings.TrimSpace(*b.Name); *b.Name == "" || len([]rune(*b.Name)) > 60 {
			errs = append(errs, httpx.FieldError{Field: "name", Message: "is required, at most 60 characters"})
		}
	}
	if b.Description != nil {
		if *b.Description = strings.TrimSpace(*b.Description); len([]rune(*b.Description)) > 300 {
			errs = append(errs, httpx.FieldError{Field: "description", Message: "must be at most 300 characters"})
		}
	}
	if b.Status != nil && !slices.Contains([]string{rules.Active, suspended, withdrawn}, *b.Status) {
		errs = append(errs, httpx.FieldError{Field: "status", Message: "must be ACTIVE, SUSPENDED or DEPRECATED"})
	}
	return errs
}

var between = regexp.MustCompile(`[^a-z0-9]+`)

// addresses are a new entry's code and slug. The code is the name's, and one that
// is taken is the same entry again; a slug that is taken gets a number.
func addresses(name string, taken []sqlc.TagCodesRow) (code, slug string, err error) {
	base := strings.Trim(between.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if base == "" {
		return "", "", httpx.Validation(httpx.FieldError{Field: "name", Message: "needs a letter from a to z, or a digit"})
	}
	code, slug = strings.ToUpper(strings.ReplaceAll(base, "-", "_")), base
	if slices.ContainsFunc(taken, func(t sqlc.TagCodesRow) bool { return t.Code == code }) {
		return "", "", errTaken
	}
	for n := 2; slices.ContainsFunc(taken, func(t sqlc.TagCodesRow) bool { return t.Slug == slug }); n++ {
		slug = base + "-" + strconv.Itoa(n)
	}
	return code, slug, nil
}

// Create: POST …
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	a := actorOf(r)
	if !a.scope.IsGlobal() {
		return errGlobal
	}
	if b.Name == nil {
		return httpx.Validation(httpx.FieldError{Field: "name", Message: "is required"})
	}
	ctx, now, id := r.Context(), h.Now(), ""
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		if err := tx.Q.LockTagCodes(ctx); err != nil {
			return err
		}
		taken, err := tx.Q.TagCodes(ctx, string(h.Kind))
		if err != nil {
			return err
		}
		code, slug, err := addresses(*b.Name, taken)
		if err != nil {
			return err
		}
		description := store.Text("")
		if b.Description != nil {
			description = store.Text(*b.Description)
		}
		if h.Kind == Cuisine {
			id, err = tx.Q.InsertCuisine(ctx, sqlc.InsertCuisineParams{Code: code, Slug: slug, Name: *b.Name, Description: description, AdminID: a.id, Now: store.TS(now)})
		} else {
			id, err = tx.Q.InsertDietaryTag(ctx, sqlc.InsertDietaryTagParams{Code: code, Slug: slug, Name: *b.Name, Description: description, AdminID: a.id, Now: store.TS(now)})
		}
		if err != nil {
			return err
		}
		entity, _, verb := h.Kind.entity()
		if err := tx.Audit(ctx, store.Admin(a.id), verb+".created", entity, id,
			map[string]any{"after": map[string]any{"code": code, "slug": slug, "name": *b.Name, "description": description.String, "status": rules.Active}}, nil, now); err != nil {
			return err
		}
		return storefront.PurgeTags(ctx, tx, id)
	})
	if err != nil {
		return err
	}
	return h.show(w, r, http.StatusCreated, id)
}

// lock holds an entry for a change to the version its editor saw.
func (h *Handlers) lock(ctx context.Context, tx *store.Tx, id string, seen *httpx.Time) (sqlc.Cuisine, error) {
	c, err := h.hold(ctx, tx, id)
	if err != nil {
		return c, err
	}
	return c, core.Same(seen, c.UpdatedAt.Time)
}

func (h *Handlers) hold(ctx context.Context, tx *store.Tx, id string) (c sqlc.Cuisine, err error) {
	if h.Kind == Cuisine {
		c, err = tx.Q.CuisineForUpdate(ctx, id)
	} else {
		var d sqlc.DietaryTag
		d, err = tx.Q.DietaryTagForUpdate(ctx, id)
		c = sqlc.Cuisine{ID: d.ID, Name: d.Name, Description: d.Description, Status: d.Status, UpdatedAt: d.UpdatedAt}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNotFound
	}
	return c, err
}

// Update: PATCH …/{tagId}. What chose a withdrawn entry keeps it.
func (h *Handlers) Update(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	a := actorOf(r)
	if !a.scope.IsGlobal() {
		return errGlobal
	}
	ctx, now, id := r.Context(), h.Now(), r.PathValue("tagId")
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		was, err := h.lock(ctx, tx, id, b.ExpectedUpdatedAt)
		if err != nil {
			return err
		}
		next := was
		if b.Name != nil {
			next.Name = *b.Name
		}
		if b.Description != nil {
			next.Description = store.Text(*b.Description)
		}
		if b.Status != nil {
			next.Status = sqlc.TaxonomyStatus(*b.Status)
		}
		changes := core.Diff(facts(was), facts(next))
		if changes == nil {
			return core.ErrSame
		}
		if h.Kind == Cuisine {
			err = tx.Q.UpdateCuisine(ctx, sqlc.UpdateCuisineParams{ID: id, Name: next.Name, Description: next.Description, Status: next.Status, Now: store.TS(now)})
		} else {
			err = tx.Q.UpdateDietaryTag(ctx, sqlc.UpdateDietaryTagParams{ID: id, Name: next.Name, Description: next.Description, Status: next.Status, Now: store.TS(now)})
		}
		if err != nil {
			return err
		}
		entity, _, verb := h.Kind.entity()
		if next.Status != was.Status {
			verb += ".status_changed"
		} else {
			verb += ".updated"
		}
		if err := tx.Audit(ctx, store.Admin(a.id), verb, entity, id, changes, nil, now); err != nil {
			return err
		}
		return storefront.PurgeTags(ctx, tx, id)
	})
	if err := core.Done(err); err != nil {
		return err
	}
	return h.show(w, r, http.StatusOK, id)
}

func facts(c sqlc.Cuisine) map[string]any {
	return map[string]any{"name": c.Name, "description": c.Description.String, "status": string(c.Status)}
}

// ─── What a country offers ───────────────────────────────────────────────────

type onOff struct {
	Enabled *bool `json:"enabled"`
}

func (b *onOff) Validate() []httpx.FieldError {
	if b.Enabled == nil {
		return []httpx.FieldError{{Field: "enabled", Message: "is required"}}
	}
	return nil
}

// Offer: PUT …/{tagId}/countries/{countryId} {enabled}. Whoever says it second
// changes nothing.
func (h *Handlers) Offer(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("tagId")
	if _, err := h.offer(w, r, id); err != nil {
		return err
	}
	return h.show(w, r, http.StatusOK, id)
}

// OfferAll: PUT /api/admin/v1/catalogue/countries/{countryId}/{cuisines|dietary-tags}
// {enabled}: every active entry, or none.
func (h *Handlers) OfferAll(w http.ResponseWriter, r *http.Request) error {
	n, err := h.offer(w, r, "")
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]int{"changed": n})
}

func (h *Handlers) offer(w http.ResponseWriter, r *http.Request, id string) (changed int, err error) {
	var b onOff
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return 0, err
	}
	ctx, a, now := r.Context(), actorOf(r), h.Now()
	c, err := h.country(ctx, r.PathValue("countryId"), a.scope.IsCountryWide() && a.scope.Covers(r.PathValue("countryId"), ""))
	if err != nil {
		return 0, err
	}
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		if id != "" {
			was, err := h.hold(ctx, tx, id) // so that it is not withdrawn meanwhile
			if err != nil {
				return err
			}
			if *b.Enabled && was.Status != rules.Active {
				return errInactive
			}
		}
		links, err := h.turn(ctx, tx, c.ID, id, a.id, *b.Enabled, now)
		if err != nil || len(links) == 0 {
			return err
		}
		changed = len(links)
		_, link, verb := h.Kind.entity()
		verb += "_country."
		done, status, at := map[bool]string{true: "enabled", false: "disabled"}[*b.Enabled], "INACTIVE", links[0]
		if *b.Enabled {
			status = rules.Active
		}
		after, metadata := map[string]any{"countryId": c.ID, "status": status}, map[string]any(nil)
		if id == "" { // one switch was pressed: one row, about the country
			done, at, metadata = "bulk_"+done, c.ID, map[string]any{"countryId": c.ID, "changed": changed}
		} else {
			after["tagId"] = id
		}
		var meta any
		if metadata != nil {
			meta = metadata
		}
		if err := tx.Audit(ctx, store.Admin(a.id), verb+done, link, at, map[string]any{"after": after}, meta, now); err != nil {
			return err
		}
		return storefront.PurgeTags(ctx, tx, c.ID)
	})
	return changed, err
}

func (h *Handlers) turn(ctx context.Context, tx *store.Tx, countryID, id, adminID string, on bool, now time.Time) ([]string, error) {
	at := store.TS(now)
	switch {
	case on && h.Kind == Cuisine:
		return tx.Q.OfferCuisines(ctx, sqlc.OfferCuisinesParams{CountryID: countryID, ID: id, AdminID: adminID, Now: at})
	case on:
		return tx.Q.OfferDietaryTags(ctx, sqlc.OfferDietaryTagsParams{CountryID: countryID, ID: id, AdminID: adminID, Now: at})
	case h.Kind == Cuisine:
		return tx.Q.WithdrawCuisines(ctx, sqlc.WithdrawCuisinesParams{CountryID: countryID, ID: id, Now: at})
	}
	return tx.Q.WithdrawDietaryTags(ctx, sqlc.WithdrawDietaryTagsParams{CountryID: countryID, ID: id, Now: at})
}

// ─── What merchants chose ────────────────────────────────────────────────────

type adopted struct {
	ID     string `json:"id"`
	Slug   string `json:"slug"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Count  int    `json:"count"`
	// Share of the merchants with a profile, in percent: one chooses several, so
	// these add up to more than a hundred.
	Share            float64 `json:"share"`
	OfferedInCountry *bool   `json:"offeredInCountry"`
}

// Adoption: GET …/adoption?countryId=: those nobody chose are in it, being what
// one looks for.
func (h *Handlers) Adoption(w http.ResponseWriter, r *http.Request) error {
	ctx, a := r.Context(), actorOf(r)
	c, err := h.inView(r, a)
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.Tags(ctx, sqlc.TagsParams{Kind: string(h.Kind), CountryID: c.ID, PageSize: 10_000})
	if err != nil {
		return err
	}
	profiles, chosen, err := h.Merchants.ProfileTags(ctx, h.Store.DB(), a.among(c.ID))
	if err != nil {
		return err
	}
	items, selections, unadopted, offered := make([]adopted, len(rows)), 0, 0, 0
	for i, t := range rows {
		x := adopted{ID: t.ID, Slug: t.Slug, Name: t.Name, Status: string(t.Status), Count: chosen[t.ID]}
		if profiles > 0 {
			x.Share = float64((x.Count*1000+profiles/2)/profiles) / 10
		}
		if c.ID != "" {
			x.OfferedInCountry = &t.Enabled
		}
		selections += x.Count
		if x.Status == rules.Active && x.Count == 0 {
			unadopted++
		}
		if x.Status == rules.Active && t.Enabled {
			offered++
		}
		items[i] = x
	}
	slices.SortStableFunc(items, func(a, b adopted) int { return b.Count - a.Count })
	view := map[string]any{"profileTotal": profiles, "selectionTotal": selections, "unadoptedCount": unadopted, "offeredCount": nil, "items": items}
	if c.ID != "" {
		view["offeredCount"] = offered
	}
	return httpx.OK(w, view)
}
