package profiles

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/access"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/screening"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

var (
	errNotFound   = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Outlet not found")
	errDecomm     = httpx.NewError(http.StatusForbidden, "OUTLET_DECOMMISSIONED", "This outlet has been decommissioned and cannot be edited")
	errStale      = httpx.NewError(http.StatusConflict, "VERSION_CONFLICT", "This profile changed since you loaded it. Reload and apply your change again.")
	errForeignKey = httpx.NewError(http.StatusForbidden, "FORBIDDEN", "That file does not belong to your profile")
	phoneRE       = regexp.MustCompile(`^[+0-9 ()-]{5,30}$`)
)

// Handlers serves the outlet profile routes.
type Handlers struct {
	Store   *store.Store
	Objects ObjectStore
	Tags    ports.FoodTags
	Now     func() time.Time
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

// response is the wire shape: the overrides as written, what the outlet
// presents, and where each field comes from.
type response struct {
	OutletID  string `json:"outletId"`
	Overrides struct {
		Fields
		BusinessCategories []Choice `json:"businessCategories"`
		Cuisines           []Choice `json:"cuisines"`
	} `json:"overrides"`
	Effective struct {
		Fields
		BusinessCategoryIDs []string `json:"businessCategoryIds"`
		CuisineIDs          []string `json:"cuisineIds"`
	} `json:"effective"`
	Source map[string]string `json:"source"`
	// Inherited is what the merchant's profile says, so what the outlet shows
	// where it says nothing.
	Inherited struct {
		Fields
		BusinessCategoryIDs []string `json:"businessCategoryIds"`
		CuisineIDs          []string `json:"cuisineIds"`
	} `json:"inherited"`
	// Names are the categories' and cuisines' by id, Images the signed URLs by
	// storage key, for everything above (an image that cannot be signed is absent).
	Names  map[string]string `json:"names"`
	Images map[string]string `json:"images"`
	// UpdatedAt is the version to send back with a change; null before the
	// outlet has any overrides.
	UpdatedAt *httpx.Time `json:"updatedAt"`
}

func text(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	s := t.String
	return &s
}

// load reads what one outlet inherits and what it overrides.
func load(ctx context.Context, q *sqlc.Queries, outletID, merchantID string) (Merchant, Override, *time.Time, error) {
	all, err := loadAll(ctx, q, map[string]string{outletID: merchantID})
	p := all[outletID]
	return p.merchant, p.override, p.version, err
}

func (h *Handlers) render(ctx context.Context, db store.DB, outletID string, m Merchant, o Override, version *time.Time) (response, error) {
	e := Resolve(m, o)
	var r response
	r.OutletID = outletID
	r.Overrides.Fields = o.Fields
	r.Overrides.BusinessCategories = append([]Choice{}, o.Categories...)
	r.Overrides.Cuisines = append([]Choice{}, o.Cuisines...)
	r.Effective.Fields = e.Fields
	r.Effective.BusinessCategoryIDs, r.Effective.CuisineIDs = e.CategoryIDs, e.CuisineIDs
	r.Source = Source(m, o)
	r.Inherited.Fields, r.Inherited.BusinessCategoryIDs, r.Inherited.CuisineIDs = m.Fields, nz(m.CategoryIDs), nz(m.CuisineIDs)
	if version != nil {
		t := httpx.Time(*version)
		r.UpdatedAt = &t
	}
	r.Names, r.Images = map[string]string{}, map[string]string{}
	categories, err := sqlc.New(db).BusinessCategoryNames(ctx, slices.Concat(m.CategoryIDs, allIDs(o.Categories)))
	if err != nil {
		return r, err
	}
	for _, n := range categories {
		r.Names[n.ID] = n.Name
	}
	cuisines, err := h.Tags.TagsByID(ctx, db, slices.Concat(m.CuisineIDs, allIDs(o.Cuisines)))
	if err != nil {
		return r, err
	}
	for _, n := range cuisines {
		r.Names[n.ID] = n.Name
	}
	for _, key := range []*string{m.LogoKey, m.CoverKey, o.LogoKey, o.CoverKey} {
		if u := sign(ctx, h.Objects, key); u != nil {
			r.Images[*key] = *u
		}
	}
	return r, nil
}

// Get serves GET /api/merchant/v1/outlets/{outletId}/profile.
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	ctx, c := r.Context(), access.From(r)
	id := r.PathValue("outletId")
	o, err := h.Store.Q.OutletForProfile(ctx, sqlc.OutletForProfileParams{OutletID: id, MerchantID: c.MerchantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	m, ov, version, err := load(ctx, h.Store.Q, id, o.MerchantId)
	if err != nil {
		return err
	}
	out, err := h.render(ctx, h.Store.DB(), id, m, ov, version)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Outlet profile fetched", out)
}

// AdminGet serves GET /api/admin/v1/merchants/outlets/{outletId}/profile.
// Country-wide scope only: a MARKET admin has no outlet profile reads here.
func (h *Handlers) AdminGet(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, _ := iam.ActorFrom(ctx)
	au, _ := iam.AdminAuthorityOf(a)
	id := r.PathValue("outletId")
	o, err := h.Store.Q.OutletForAdminProfile(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !au.Scope.Covers(o.CountryId, "")) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	m, ov, version, err := load(ctx, h.Store.Q, id, o.MerchantId)
	if err != nil {
		return err
	}
	out, err := h.render(ctx, h.Store.DB(), id, m, ov, version)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Outlet profile fetched", out)
}

// putRequest replaces the outlet's overrides: a field left out or null
// inherits. UpdatedAt is the version read; it is required once the outlet has
// overrides, so a change made elsewhere is never overwritten silently.
type putRequest struct {
	Fields
	BusinessCategories []Choice    `json:"businessCategories"`
	Cuisines           []Choice    `json:"cuisines"`
	UpdatedAt          *httpx.Time `json:"updatedAt"`
}

func clean(s **string, max int, field string, errs *[]httpx.FieldError, check func(string) string) {
	if *s == nil {
		return
	}
	v := strings.TrimSpace(**s)
	if v == "" {
		*s = nil // blank inherits
		return
	}
	if utf8.RuneCountInString(v) > max {
		*errs = append(*errs, httpx.FieldError{Field: field, Message: "must be at most " + itoa(max) + " characters"})
	} else if check != nil {
		if msg := check(v); msg != "" {
			*errs = append(*errs, httpx.FieldError{Field: field, Message: msg})
		}
	}
	*s = &v
}

func itoa(n int) string {
	const digits = "0123456789"
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{digits[n%10]}, b...)
	}
	return string(b)
}

// Validate is httpx.Valid: field problems, before any database read.
func (q *putRequest) Validate() []httpx.FieldError {
	var errs []httpx.FieldError
	clean(&q.DisplayName, 120, "displayName", &errs, nil)
	clean(&q.Tagline, 160, "tagline", &errs, nil)
	clean(&q.Description, 2000, "description", &errs, nil)
	clean(&q.PublicEmail, 254, "publicEmail", &errs, func(v string) string {
		if a, err := mail.ParseAddress(v); err != nil || a.Address != v {
			return "must be an email address"
		}
		return ""
	})
	clean(&q.PublicPhone, 30, "publicPhone", &errs, func(v string) string {
		if !phoneRE.MatchString(v) {
			return "must be a phone number"
		}
		return ""
	})
	clean(&q.LogoKey, 300, "logoStorageKey", &errs, nil)
	clean(&q.CoverKey, 300, "coverStorageKey", &errs, nil)
	for _, list := range []struct {
		name  string
		items []Choice
	}{{"businessCategories", q.BusinessCategories}, {"cuisines", q.Cuisines}} {
		seen := map[string]bool{}
		for _, c := range list.items {
			if c.ID == "" || (c.Mode != ModeAdd && c.Mode != ModeExclude) {
				errs = append(errs, httpx.FieldError{Field: list.name, Message: "each entry needs an id and a mode of ADD or EXCLUDE"})
				break
			}
			if seen[c.ID] {
				errs = append(errs, httpx.FieldError{Field: list.name, Message: "an item can be listed once"})
				break
			}
			seen[c.ID] = true
		}
	}
	return errs
}

// ownKey: a media key is the merchant's own when it is exactly
// profile-media/<kind>/<merchantId>/<file> (the Express profile's rule).
func ownKey(key *string, kind, merchantID string) bool {
	if key == nil {
		return true
	}
	if strings.Contains(*key, "..") || strings.Contains(*key, "//") {
		return false
	}
	parts := strings.Split(*key, "/")
	return len(parts) == 4 && parts[0] == "profile-media" && parts[1] == kind && parts[2] == merchantID && parts[3] != ""
}

func ids(items []Choice, mode string) []string {
	out := []string{}
	for _, c := range items {
		if c.Mode == mode {
			out = append(out, c.ID)
		}
	}
	return out
}

func allIDs(items []Choice) []string {
	out := make([]string, 0, len(items))
	for _, c := range items {
		out = append(out, c.ID)
	}
	return out
}

func asSet(s []string) map[string]bool {
	m := make(map[string]bool, len(s))
	for _, v := range s {
		m[v] = true
	}
	return m
}

// Put serves PUT /api/merchant/v1/outlets/{outletId}/profile.
func (h *Handlers) Put(w http.ResponseWriter, r *http.Request) error {
	var in putRequest
	if err := httpx.DecodeValid(w, r, &in); err != nil {
		return err
	}
	ctx, c := r.Context(), access.From(r)
	id, now := r.PathValue("outletId"), h.now()
	var out response
	var dropped []string
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		o, err := tx.Q.OutletForProfile(ctx, sqlc.OutletForProfileParams{OutletID: id, MerchantID: c.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if o.Status == "DECOMMISSIONED" {
			return errDecomm
		}
		if !ownKey(in.LogoKey, "logo", c.MerchantID) || !ownKey(in.CoverKey, "cover", c.MerchantID) {
			return errForeignKey
		}
		m, before, version, err := load(ctx, tx.Q, id, c.MerchantID)
		if err != nil {
			return err
		}

		// The lists must name real, usable things; an addition must be new to
		// the merchant and an exclusion must be something it has.
		var fields []httpx.FieldError
		cats, err := tx.Q.UsableBusinessCategories(ctx, sqlc.UsableBusinessCategoriesParams{Ids: allIDs(in.BusinessCategories), CountryID: o.CountryId})
		if err != nil {
			return err
		}
		cuis, _, err := h.Tags.TagsOffered(ctx, tx.Tx, o.CountryId)
		if err != nil {
			return err
		}
		fields = append(fields, check("businessCategories", in.BusinessCategories, asSet(cats), asSet(m.CategoryIDs))...)
		fields = append(fields, check("cuisines", in.Cuisines, asSet(tagIDs(cuis)), asSet(m.CuisineIDs))...)
		if len(fields) > 0 {
			return httpx.Validation(fields...)
		}

		args := sqlc.InsertOutletProfileParams{OutletID: id, MerchantID: c.MerchantID, DisplayName: store.TextPtr(in.DisplayName),
			Tagline: store.TextPtr(in.Tagline), Description: store.TextPtr(in.Description), PublicEmail: store.TextPtr(in.PublicEmail),
			PublicPhone: store.TextPtr(in.PublicPhone), LogoStorageKey: store.TextPtr(in.LogoKey), CoverStorageKey: store.TextPtr(in.CoverKey), Now: store.TS(now)}
		if version == nil {
			if in.UpdatedAt != nil {
				return errStale
			}
			err = tx.Q.InsertOutletProfile(ctx, args)
		} else {
			// The version read must be the version now.
			if in.UpdatedAt == nil || !time.Time(*in.UpdatedAt).Equal(*version) {
				return errStale
			}
			err = store.Stale(tx.Q.UpdateOutletProfile(ctx, sqlc.UpdateOutletProfileParams{OutletID: id, DisplayName: args.DisplayName,
				Tagline: args.Tagline, Description: args.Description, PublicEmail: args.PublicEmail, PublicPhone: args.PublicPhone,
				LogoStorageKey: args.LogoStorageKey, CoverStorageKey: args.CoverStorageKey, Now: args.Now, Expected: store.TS(*version)}))
			if errors.Is(err, store.ErrStale) {
				return errStale
			}
		}
		if err != nil {
			return err
		}
		if err := tx.Q.ClearOutletCategoryOverrides(ctx, id); err != nil {
			return err
		}
		if err := tx.Q.ClearOutletCuisineOverrides(ctx, id); err != nil {
			return err
		}
		for _, mode := range []string{ModeAdd, ModeExclude} {
			if v := ids(in.BusinessCategories, mode); len(v) > 0 {
				if err := tx.Q.InsertOutletCategoryOverrides(ctx, sqlc.InsertOutletCategoryOverridesParams{OutletID: id, Mode: sqlc.ProfileOverrideMode(mode), CategoryIds: v}); err != nil {
					return err
				}
			}
			if v := ids(in.Cuisines, mode); len(v) > 0 {
				if err := tx.Q.InsertOutletCuisineOverrides(ctx, sqlc.InsertOutletCuisineOverridesParams{OutletID: id, Mode: sqlc.ProfileOverrideMode(mode), CuisineIds: v}); err != nil {
					return err
				}
			}
		}
		after := Override{Fields: in.Fields, Categories: in.BusinessCategories, Cuisines: in.Cuisines}
		if err := tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "outlet.profile_changed", "Outlet", id,
			map[string]any{"before": before, "after": after}, map[string]any{"merchantId": c.MerchantID}, now); err != nil {
			return err
		}
		// Its words are screened with the outlet's own: a flag stops it from
		// being shown until an admin has looked.
		if !same(before.DisplayName, in.DisplayName) || !same(before.Tagline, in.Tagline) || !same(before.Description, in.Description) {
			if err := screening.Again(ctx, tx, id, c.MerchantID, now); err != nil {
				return err
			}
		}
		if dropped, err = unshown(ctx, tx.Q, c.MerchantID, orphans(before.LogoKey, before.CoverKey, in.LogoKey, in.CoverKey)); err != nil {
			return err
		}
		if err := tx.Enqueue(ctx, events.TopicOutletChanged, id,
			events.OutletChanged{OutletID: id, MerchantID: c.MerchantID, Action: "profile_changed"}); err != nil {
			return err
		}
		_, _, v2, err := load(ctx, tx.Q, id, c.MerchantID)
		if err != nil {
			return err
		}
		out, err = h.render(ctx, tx.Tx, id, m, after, v2)
		return err
	})
	if err != nil {
		return err
	}
	discard(ctx, h.Objects, dropped)
	return httpx.Success(w, http.StatusOK, "Outlet profile saved", out)
}

func same(a, b *string) bool { return deref(a) == deref(b) }

// check validates one list: every id is usable; an addition is something the
// merchant lacks; an exclusion is something it has.
func check(field string, items []Choice, usable, merchant map[string]bool) []httpx.FieldError {
	var errs []httpx.FieldError
	for _, c := range items {
		switch {
		case c.Mode == ModeAdd && !usable[c.ID]:
			errs = append(errs, httpx.FieldError{Field: field, Message: c.ID + " is not available to add"})
		case c.Mode == ModeAdd && merchant[c.ID]:
			errs = append(errs, httpx.FieldError{Field: field, Message: c.ID + " is already on the merchant profile; nothing to add"})
		case c.Mode == ModeExclude && !merchant[c.ID]:
			errs = append(errs, httpx.FieldError{Field: field, Message: c.ID + " is not on the merchant profile; nothing to exclude"})
		}
	}
	return errs
}
