// Package taxonomy is the platform's lists a merchant chooses from: item types,
// dish types and allergens, and which allergens each country's law asks for, approved with
// the source relied on (menu architecture §5.2, §5.3). Entries are withdrawn by
// status and never deleted.
package taxonomy

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Handlers serve the ERP's item-type and allergen routes.
type Handlers struct{ *core.Env }

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	errGlobal   = refuse(http.StatusForbidden, "GLOBAL_SCOPE_REQUIRED", "This list is shared by every country: only a global admin can change it")
	errNotFound = refuse(http.StatusNotFound, "NOT_FOUND", "That entry doesn't exist")
	errTaken    = refuse(http.StatusConflict, "DUPLICATE_RECORD", "An entry with this code already exists")
	errCountry  = refuse(http.StatusNotFound, "COUNTRY_NOT_FOUND", "Country not found")
	errInUse    = refuse(http.StatusConflict, "ALLERGEN_IN_USE", "A country's list contains this allergen. Take it off every country's list first.")
	errEmpty    = refuse(http.StatusBadRequest, "EMPTY_ALLERGEN_LIST", "Choose the country's allergens before you approve its list")
	errSource   = refuse(http.StatusBadRequest, "SOURCE_REQUIRED", "Name the source you relied on, in at least 10 characters")
	errSeen     = refuse(http.StatusBadRequest, "MISSING_FIELDS", "Send the list you were looking at.")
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

// ─── The two platform lists ──────────────────────────────────────────────────

type entry struct {
	ID          string  `json:"id"`
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	Description *string `json:"description,omitempty"`
	Position    int     `json:"position"`
	Status      string  `json:"status"`
	// UsedBy: how many live items have the type or the dish type, or how many countries list the allergen.
	UsedBy    int        `json:"usedBy"`
	UpdatedAt httpx.Time `json:"updatedAt"`
}

func ofType(t sqlc.MenuItemType) entry {
	return entry{ID: t.ID, Code: t.Code, Name: t.Name, Position: int(t.Position), Status: string(t.Status), UpdatedAt: httpx.Time(t.UpdatedAt.Time)}
}

func ofAllergen(a sqlc.Allergen) entry {
	return entry{ID: a.ID, Code: a.Code, Name: a.Name, Description: core.Str(a.Description), Position: int(a.Position), Status: string(a.Status), UpdatedAt: httpx.Time(a.UpdatedAt.Time)}
}

func (h *Handlers) list(w http.ResponseWriter, r *http.Request, name string, out []entry) error {
	a := actorOf(r)
	return httpx.OK(w, map[string]any{name: out, "canManage": a.scope.IsGlobal() && a.perms.Has(iam.PermSettingsFoodTagsWrite)})
}

// ItemTypes: GET /api/admin/v1/catalogue/item-types
func (h *Handlers) ItemTypes(w http.ResponseWriter, r *http.Request) error {
	rows, err := h.Store.Q.ItemTypes(r.Context())
	if err != nil {
		return err
	}
	out := make([]entry, len(rows))
	for i, t := range rows {
		out[i] = ofType(sqlc.MenuItemType{ID: t.ID, Code: t.Code, Name: t.Name, Position: t.Position, Status: t.Status, UpdatedAt: t.UpdatedAt})
		out[i].UsedBy = int(t.Items)
	}
	return h.list(w, r, "itemTypes", out)
}

// Allergens: GET /api/admin/v1/catalogue/allergens
func (h *Handlers) Allergens(w http.ResponseWriter, r *http.Request) error {
	rows, err := h.Store.Q.Allergens(r.Context())
	if err != nil {
		return err
	}
	out := make([]entry, len(rows))
	for i, a := range rows {
		out[i] = ofAllergen(sqlc.Allergen{ID: a.ID, Code: a.Code, Name: a.Name, Description: a.Description, Position: a.Position, Status: a.Status, UpdatedAt: a.UpdatedAt})
		out[i].UsedBy = int(a.Countries)
	}
	return h.list(w, r, "allergens", out)
}

type body struct {
	Code              string      `json:"code"`
	Name              *string     `json:"name"`
	Description       *string     `json:"description"`
	Position          *int32      `json:"position"`
	Status            *string     `json:"status"`
	ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
}

const withdrawn = "DEPRECATED"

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
	if b.Position != nil && (*b.Position < 0 || *b.Position > 1000) {
		errs = append(errs, httpx.FieldError{Field: "position", Message: "must be from 0 to 1000"})
	}
	if b.Status != nil && *b.Status != rules.Active && *b.Status != withdrawn {
		errs = append(errs, httpx.FieldError{Field: "status", Message: "must be ACTIVE or DEPRECATED"})
	}
	return errs
}

var codeRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,49}$`)

// start reads a change to a platform list.
func start(w http.ResponseWriter, r *http.Request, creating bool) (b body, a actor, err error) {
	if err = httpx.DecodeValid(w, r, &b); err != nil {
		return b, a, err
	}
	if a = actorOf(r); !a.scope.IsGlobal() {
		return b, a, errGlobal
	}
	if !creating {
		return b, a, nil
	}
	if b.Code = strings.ToUpper(strings.TrimSpace(b.Code)); !codeRe.MatchString(b.Code) {
		err = httpx.Validation(httpx.FieldError{Field: "code", Message: "letters, digits and underscores, starting with a letter"})
	} else if b.Name == nil {
		err = httpx.Validation(httpx.FieldError{Field: "name", Message: "is required"})
	}
	return b, a, err
}

func text(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func facts(e entry) map[string]any {
	return map[string]any{"code": e.Code, "name": e.Name, "description": text(e.Description), "position": e.Position, "status": e.Status}
}

// CreateItemType: POST /api/admin/v1/catalogue/item-types
func (h *Handlers) CreateItemType(w http.ResponseWriter, r *http.Request) error {
	b, a, err := start(w, r, true)
	if err != nil {
		return err
	}
	ctx, now, out := r.Context(), h.Now(), entry{}
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		rows, err := tx.Q.ItemTypes(ctx)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(rows, func(t sqlc.ItemTypesRow) bool { return t.Code == b.Code }) {
			return errTaken
		}
		t, err := tx.Q.InsertItemType(ctx, sqlc.InsertItemTypeParams{Code: b.Code, Name: *b.Name, Now: store.TS(now)})
		if err != nil {
			return err
		}
		out = ofType(t)
		return tx.Audit(ctx, store.Admin(a.id), "menu_item_type.created", "MenuItemType", t.ID, map[string]any{"after": facts(out)}, nil, now)
	})
	if err != nil {
		return err
	}
	return httpx.Created(w, out)
}

// UpdateItemType: PATCH /api/admin/v1/catalogue/item-types/{typeId}. Items keep a
// withdrawn type until they are edited.
func (h *Handlers) UpdateItemType(w http.ResponseWriter, r *http.Request) error {
	b, a, err := start(w, r, false)
	if err != nil {
		return err
	}
	ctx, now, out := r.Context(), h.Now(), entry{}
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		was, err := tx.Q.ItemTypeForUpdate(ctx, r.PathValue("typeId"))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if err := core.Same(b.ExpectedUpdatedAt, was.UpdatedAt.Time); err != nil {
			return err
		}
		out = ofType(was)
		p := sqlc.UpdateItemTypeParams{ID: was.ID, Name: was.Name, Position: was.Position, Status: was.Status, Now: store.TS(now)}
		apply(b, &p.Name, &p.Position, &p.Status)
		return h.changed(ctx, tx, a, "menu_item_type.updated", "MenuItemType", &out, func() (entry, error) {
			t, err := tx.Q.UpdateItemType(ctx, p)
			return ofType(t), err
		}, p.Name != was.Name || p.Position != was.Position || p.Status != was.Status)
	})
	if err := core.Done(err); err != nil {
		return err
	}
	return httpx.OK(w, out)
}

func apply(b body, name *string, position *int32, status *sqlc.TaxonomyStatus) {
	if b.Name != nil {
		*name = *b.Name
	}
	if b.Position != nil {
		*position = *b.Position
	}
	if b.Status != nil {
		*status = sqlc.TaxonomyStatus(*b.Status)
	}
}

func (h *Handlers) changed(ctx context.Context, tx *store.Tx, a actor, action, entity string, out *entry, write func() (entry, error), differs bool) error {
	if !differs {
		return core.ErrSame
	}
	was := *out
	next, err := write()
	if err != nil {
		return err
	}
	*out = next
	return tx.Audit(ctx, store.Admin(a.id), action, entity, next.ID, core.Diff(facts(was), facts(next)), nil, h.Now())
}

// CreateAllergen: POST /api/admin/v1/catalogue/allergens
func (h *Handlers) CreateAllergen(w http.ResponseWriter, r *http.Request) error {
	b, a, err := start(w, r, true)
	if err != nil {
		return err
	}
	ctx, now, out := r.Context(), h.Now(), entry{}
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		rows, err := tx.Q.Allergens(ctx)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(rows, func(x sqlc.AllergensRow) bool { return x.Code == b.Code }) {
			return errTaken
		}
		x, err := tx.Q.InsertAllergen(ctx, sqlc.InsertAllergenParams{Code: b.Code, Name: *b.Name, Description: store.Text(text(b.Description)), Now: store.TS(now)})
		if err != nil {
			return err
		}
		out = ofAllergen(x)
		return tx.Audit(ctx, store.Admin(a.id), "allergen.created", "Allergen", x.ID, map[string]any{"after": facts(out)}, nil, now)
	})
	if err != nil {
		return err
	}
	return httpx.Created(w, out)
}

// UpdateAllergen: PATCH /api/admin/v1/catalogue/allergens/{allergenId}. One on a
// country's list is not withdrawn: the country decides first.
func (h *Handlers) UpdateAllergen(w http.ResponseWriter, r *http.Request) error {
	b, a, err := start(w, r, false)
	if err != nil {
		return err
	}
	ctx, now, out := r.Context(), h.Now(), entry{}
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		was, err := tx.Q.AllergenForUpdate(ctx, r.PathValue("allergenId"))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if err := core.Same(b.ExpectedUpdatedAt, was.UpdatedAt.Time); err != nil {
			return err
		}
		out = ofAllergen(was)
		p := sqlc.UpdateAllergenParams{ID: was.ID, Name: was.Name, Description: was.Description, Position: was.Position, Status: was.Status, Now: store.TS(now)}
		apply(b, &p.Name, &p.Position, &p.Status)
		if b.Description != nil {
			p.Description = store.Text(*b.Description)
		}
		if p.Status == withdrawn && was.Status != withdrawn {
			if n, err := tx.Q.AllergenOnCountryLists(ctx, was.ID); err != nil {
				return err
			} else if n > 0 {
				return errInUse
			}
		}
		return h.changed(ctx, tx, a, "allergen.updated", "Allergen", &out, func() (entry, error) {
			x, err := tx.Q.UpdateAllergen(ctx, p)
			return ofAllergen(x), err
		}, p.Name != was.Name || p.Description != was.Description || p.Position != was.Position || p.Status != was.Status)
	})
	if err := core.Done(err); err != nil {
		return err
	}
	return httpx.OK(w, out)
}

// ─── A country's allergens ───────────────────────────────────────────────────

type approval struct {
	Source     string        `json:"source"`
	ApprovedBy core.AdminRef `json:"approvedBy"`
	ApprovedAt httpx.Time    `json:"approvedAt"`
}

type listed struct {
	ID          string  `json:"id"`
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

// country finds the path's country inside the scope; a market has none.
func (h *Handlers) country(r *http.Request, a actor) (core.Country, error) {
	id := r.PathValue("countryId")
	if !a.scope.IsCountryWide() || !a.scope.Covers(id, "") {
		return core.Country{}, errCountry
	}
	c, err := h.Geography.Country(r.Context(), h.Store.DB(), id)
	if errors.Is(err, core.ErrNoCountry) {
		return c, errCountry
	}
	return c, err
}

// CountryAllergens: GET /api/admin/v1/catalogue/countries/{countryId}/allergens
func (h *Handlers) CountryAllergens(w http.ResponseWriter, r *http.Request) error {
	ctx, a := r.Context(), actorOf(r)
	c, err := h.country(r, a)
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.CountryAllergens(ctx, c.ID)
	if err != nil {
		return err
	}
	out := []listed{}
	for _, x := range rows {
		out = append(out, listed{x.ID, x.Code, x.Name, core.Str(x.Description)})
	}
	var by *approval
	v, err := h.Store.Q.OpenAllergenReview(ctx, c.ID)
	if err == nil {
		names, err := h.Admins.Names(ctx, []string{v.ApprovedByAdminId})
		if err != nil {
			return err
		}
		by = &approval{v.Source, core.AdminRef{ID: v.ApprovedByAdminId, Name: names[v.ApprovedByAdminId]}, httpx.Time(v.ApprovedAt.Time)}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	return httpx.OK(w, map[string]any{"country": core.Ref{ID: c.ID, Name: c.Name}, "allergens": out,
		// Merchants there declare from the whole platform list while there are none.
		"usesPlatformList": len(out) == 0, "approval": by,
		"canManage": a.perms.Has(iam.PermSettingsFoodTagsWrite), "canApprove": a.perms.Has(iam.PermSettingsAllergensApprove)})
}

func idsAndNames(rows []sqlc.CountryAllergensRow) (ids, names []string) {
	ids, names = []string{}, []string{}
	for _, x := range rows {
		ids, names = append(ids, x.ID), append(names, x.Name)
	}
	return ids, names
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(rules.Unique(a)), slices.Clone(rules.Unique(b))
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// SetCountryAllergens: PUT /api/admin/v1/catalogue/countries/{countryId}/allergens:
// the whole list. A change ends the approval of the old one.
func (h *Handlers) SetCountryAllergens(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		AllergenIDs         []string  `json:"allergenIds"`
		ExpectedAllergenIDs *[]string `json:"expectedAllergenIds"`
	}
	if err := core.Whole(w, r, &b, "allergenIds"); err != nil {
		return err
	}
	if b.ExpectedAllergenIDs == nil {
		return errSeen
	}
	ctx, a, now := r.Context(), actorOf(r), h.Now()
	c, err := h.country(r, a)
	if err != nil {
		return err
	}
	want := rules.Unique(b.AllergenIDs)
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		was, err := lockList(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		ids, names := idsAndNames(was)
		if !sameSet(ids, *b.ExpectedAllergenIDs) {
			return core.ErrChanged
		}
		if sameSet(ids, want) {
			return core.ErrSame
		}
		if ok, err := tx.Q.ActiveAllergensForShare(ctx, want); err != nil {
			return err
		} else if len(ok) != len(want) {
			return refuse(http.StatusBadRequest, "ALLERGEN_NOT_AVAILABLE", "One of those allergens is withdrawn or doesn't exist")
		}
		if err := tx.Q.RemoveCountryAllergens(ctx, sqlc.RemoveCountryAllergensParams{CountryID: c.ID, Keep: want}); err != nil {
			return err
		}
		if err := tx.Q.AddCountryAllergens(ctx, sqlc.AddCountryAllergensParams{CountryID: c.ID, AdminID: a.id, Ids: want, Now: store.TS(now)}); err != nil {
			return err
		}
		is, err := tx.Q.CountryAllergens(ctx, c.ID)
		if err != nil {
			return err
		}
		_, after := idsAndNames(is)
		if err := tx.Audit(ctx, store.Admin(a.id), "country_allergens.changed", "Country", c.ID,
			map[string]any{"before": map[string]any{"allergens": names}, "after": map[string]any{"allergens": after}}, nil, now); err != nil {
			return err
		}
		v, err := tx.Q.OpenAllergenReview(ctx, c.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := tx.Q.EndAllergenReview(ctx, sqlc.EndAllergenReviewParams{ID: v.ID, Now: store.TS(now)}); err != nil {
			return err
		}
		return tx.Audit(ctx, store.Admin(a.id), "country_allergens.approval_ended", "Country", c.ID, nil, map[string]any{"reviewId": v.ID, "source": v.Source}, now)
	})
	if err := core.Done(err); err != nil {
		return err
	}
	return h.CountryAllergens(w, r)
}

func lockList(ctx context.Context, tx *store.Tx, countryID string) ([]sqlc.CountryAllergensRow, error) {
	if err := tx.Q.LockCountryAllergens(ctx, countryID); err != nil {
		return nil, err
	}
	return tx.Q.CountryAllergens(ctx, countryID)
}

// ApproveCountryAllergens: POST /api/admin/v1/catalogue/countries/{countryId}/allergens/approve:
// a legal statement about exactly the list the admin read, with its source.
func (h *Handlers) ApproveCountryAllergens(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Source      string    `json:"source"`
		AllergenIDs *[]string `json:"allergenIds"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if b.AllergenIDs == nil {
		return errSeen
	}
	b.Source = strings.TrimSpace(b.Source)
	if n := len([]rune(b.Source)); n < 10 {
		return errSource
	} else if n > 1000 {
		return httpx.Validation(httpx.FieldError{Field: "source", Message: "must be at most 1000 characters"})
	}
	ctx, a, now := r.Context(), actorOf(r), h.Now()
	c, err := h.country(r, a)
	if err != nil {
		return err
	}
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		rows, err := lockList(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		ids, names := idsAndNames(rows)
		if !sameSet(ids, *b.AllergenIDs) {
			return core.ErrChanged
		}
		if len(ids) == 0 {
			return errEmpty
		}
		if _, err := tx.Q.OpenAllergenReview(ctx, c.ID); err == nil {
			return refuse(http.StatusBadRequest, "ALREADY_APPROVED", "This list is already approved")
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		id, err := tx.Q.InsertAllergenReview(ctx, sqlc.InsertAllergenReviewParams{CountryID: c.ID, Source: b.Source, AdminID: a.id, Now: store.TS(now)})
		if err != nil {
			return err
		}
		return tx.Audit(ctx, store.Admin(a.id), "country_allergens.approved", "Country", c.ID, map[string]any{"after": map[string]any{"allergens": names}},
			map[string]any{"reviewId": id, "source": b.Source}, now)
	})
	if err != nil {
		return err
	}
	return h.CountryAllergens(w, r)
}
