package profiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/access"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/moderation"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/objectstore"
)

// The merchant profile (merchant PLAN 1.7): the public brand customers see.
// Merchant owns the row, its tag selections and its review status; moderation
// is the platform's (internal/platform/moderation); images are the platform's
// object storage. Wire shapes and error codes are the Express backend's.

// The caps a whole business may claim (a profile that claims twelve cuisines
// tells a customer nothing).
const (
	MaxCuisines           = 5
	MaxDietaryTags        = 8
	MaxBusinessCategories = 5
	maxImageBytes         = 5 * 1024 * 1024
)

var imageExt = map[string]string{"image/jpeg": "jpg", "image/png": "png", "image/webp": "webp"}

func apiErr(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	errMerchantMissing = apiErr(http.StatusNotFound, "NOT_FOUND", "Merchant account not found")
	errNoStorage       = apiErr(http.StatusServiceUnavailable, "STORAGE_NOT_CONFIGURED", "Image storage is not available right now")
	errStaleProfile    = apiErr(http.StatusConflict, "VERSION_CONFLICT", "Your profile changed since you loaded it. Reload and apply your change again.")
)

// ObjectStore is the platform capability the profile uses for its images.
type ObjectStore interface {
	Enabled() bool
	PresignPut(ctx context.Context, key, contentType string) (string, error)
	PresignGet(ctx context.Context, key string) (string, error)
	Delete(ctx context.Context, key string) error
}

// GoLive answers the merchant's go-live status (the session's own read).
type GoLive interface {
	GoLive(ctx context.Context, merchantID string) (session.GoLiveStatus, error)
}

// MerchantHandlers serves the merchant profile routes.
type MerchantHandlers struct {
	Store   *store.Store
	Live    GoLive
	Objects ObjectStore
	Now     func() time.Time
}

func (h *MerchantHandlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

// row is MerchantProfile as Express serialises it (Prisma field order).
type row struct {
	ID                  string      `json:"id"`
	MerchantAccountID   string      `json:"merchantAccountId"`
	DisplayName         string      `json:"displayName"`
	Tagline             *string     `json:"tagline"`
	Description         *string     `json:"description"`
	Story               *string     `json:"story"`
	LogoStorageKey      *string     `json:"logoStorageKey"`
	CoverStorageKey     *string     `json:"coverStorageKey"`
	PublicEmail         *string     `json:"publicEmail"`
	PublicPhone         *string     `json:"publicPhone"`
	Website             *string     `json:"website"`
	SocialLinks         rawJSON     `json:"socialLinks"`
	PrimaryCuisineID    *string     `json:"primaryCuisineId"`
	FoundedYear         *int32      `json:"foundedYear"`
	TotalReviews        int32       `json:"totalReviews"`
	AverageRating       float64     `json:"averageRating"`
	IsVerifiedBadge     bool        `json:"isVerifiedBadge"`
	IsTopRated          bool        `json:"isTopRated"`
	IsCommunityFavorite bool        `json:"isCommunityFavorite"`
	IsPublished         bool        `json:"isPublished"`
	IsFeatured          bool        `json:"isFeatured"`
	VideoURLs           []string    `json:"videoUrls"`
	PublishedAt         *httpx.Time `json:"publishedAt"`
	ReviewStatus        string      `json:"reviewStatus"`
	FlagReasons         []string    `json:"flagReasons"`
	FlagDetails         rawJSON     `json:"flagDetails"`
	FlaggedAt           *httpx.Time `json:"flaggedAt"`
	ReviewedAt          *httpx.Time `json:"reviewedAt"`
	ReviewedByAdminID   *string     `json:"reviewedByAdminId"`
	RejectionReason     *string     `json:"rejectionReason"`
	StaleNotifiedAt     *httpx.Time `json:"staleNotifiedAt"`
	CreatedAt           *httpx.Time `json:"createdAt"`
	UpdatedAt           *httpx.Time `json:"updatedAt"`
}

// rawJSON is a nullable JSON column: absent is null.
type rawJSON []byte

func (r rawJSON) MarshalJSON() ([]byte, error) {
	if len(r) == 0 {
		return []byte("null"), nil
	}
	return r, nil
}

func str(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	s := t.String
	return &s
}

func tm(t pgtype.Timestamp) *httpx.Time {
	if !t.Valid {
		return nil
	}
	v := httpx.Time(t.Time)
	return &v
}

func nz(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func toRow(p sqlc.MerchantProfile) row {
	r := row{ID: p.ID, MerchantAccountID: p.MerchantAccountId, DisplayName: p.DisplayName, Tagline: str(p.Tagline),
		Description: str(p.Description), Story: str(p.Story), LogoStorageKey: str(p.LogoStorageKey),
		CoverStorageKey: str(p.CoverStorageKey), PublicEmail: str(p.PublicEmail), PublicPhone: str(p.PublicPhone),
		Website: str(p.Website), SocialLinks: p.SocialLinks, PrimaryCuisineID: str(p.PrimaryCuisineId),
		TotalReviews: p.TotalReviews, AverageRating: p.AverageRating, IsVerifiedBadge: p.IsVerifiedBadge,
		IsTopRated: p.IsTopRated, IsCommunityFavorite: p.IsCommunityFavorite, IsPublished: p.IsPublished,
		IsFeatured: p.IsFeatured, VideoURLs: nz(p.VideoUrls), PublishedAt: tm(p.PublishedAt),
		ReviewStatus: string(p.ReviewStatus), FlagReasons: nz(p.FlagReasons), FlagDetails: p.FlagDetails,
		FlaggedAt: tm(p.FlaggedAt), ReviewedAt: tm(p.ReviewedAt), ReviewedByAdminID: str(p.ReviewedByAdminId),
		RejectionReason: str(p.RejectionReason), StaleNotifiedAt: tm(p.StaleNotifiedAt),
		CreatedAt: tm(p.CreatedAt), UpdatedAt: tm(p.UpdatedAt)}
	if p.FoundedYear.Valid {
		y := p.FoundedYear.Int32
		r.FoundedYear = &y
	}
	return r
}

// Tag is a cuisine, dietary tag or business category as the form lists it.
type Tag struct {
	ID          string  `json:"id"`
	Slug        string  `json:"slug"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

// presented is the profile as any client reads it: the row, signed media URLs
// (the bucket is private; a stored key is useless to a browser) and the tags.
type presented struct {
	row
	LogoURL             *string  `json:"logoUrl"`
	CoverImageURL       *string  `json:"coverImageUrl"`
	Cuisines            []Tag    `json:"cuisines"`
	DietaryTags         []Tag    `json:"dietaryTags"`
	BusinessCategoryIDs []string `json:"businessCategoryIds"`
}

func (h *MerchantHandlers) sign(ctx context.Context, key *string) *string {
	if key == nil || h.Objects == nil || !h.Objects.Enabled() {
		return nil
	}
	u, err := h.Objects.PresignGet(ctx, *key)
	if err != nil {
		logger.FromContext(ctx).Warn("failed to sign profile media URL", "err", err.Error())
		return nil
	}
	return &u
}

func (h *MerchantHandlers) present(ctx context.Context, q *sqlc.Queries, p sqlc.MerchantProfile) (presented, error) {
	cs, err := q.ProfileCuisines(ctx, p.ID)
	if err != nil {
		return presented{}, err
	}
	ds, err := q.ProfileDietaryTags(ctx, p.ID)
	if err != nil {
		return presented{}, err
	}
	bc, err := q.ProfileBusinessCategoryIDs(ctx, p.ID)
	if err != nil {
		return presented{}, err
	}
	out := presented{row: toRow(p), Cuisines: []Tag{}, DietaryTags: []Tag{}, BusinessCategoryIDs: nz(bc)}
	for _, c := range cs {
		out.Cuisines = append(out.Cuisines, Tag{c.ID, c.Slug, c.Name, str(c.Description)})
	}
	for _, d := range ds {
		out.DietaryTags = append(out.DietaryTags, Tag{d.ID, d.Slug, d.Name, str(d.Description)})
	}
	out.LogoURL, out.CoverImageURL = h.sign(ctx, out.LogoStorageKey), h.sign(ctx, out.CoverStorageKey)
	return out, nil
}

func merchantOf(ctx context.Context, q *sqlc.Queries, id string) (sqlc.MerchantForProfileRow, error) {
	m, err := q.MerchantForProfile(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, errMerchantMissing
	}
	return m, err
}

// Get serves GET /api/merchant/v1/profile (null before the first save).
func (h *MerchantHandlers) Get(w http.ResponseWriter, r *http.Request) error {
	ctx, c := r.Context(), access.From(r)
	q := h.Store.Q
	if _, err := merchantOf(ctx, q, c.MerchantID); err != nil {
		return err
	}
	p, err := q.MerchantProfileByMerchant(ctx, c.MerchantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.Success(w, http.StatusOK, "Profile fetched", nil)
	}
	if err != nil {
		return err
	}
	v, err := h.present(ctx, q, p)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Profile fetched", v)
}

// FoodTags serves GET /profile/food-tags: what the merchant's country has
// switched on, and the selection caps.
func (h *MerchantHandlers) FoodTags(w http.ResponseWriter, r *http.Request) error {
	ctx, c := r.Context(), access.From(r)
	m, err := merchantOf(ctx, h.Store.Q, c.MerchantID)
	if err != nil {
		return err
	}
	cs, err := h.Store.Q.AvailableCuisines(ctx, m.CountryId)
	if err != nil {
		return err
	}
	ds, err := h.Store.Q.AvailableDietaryTags(ctx, m.CountryId)
	if err != nil {
		return err
	}
	out := struct {
		Cuisines       []Tag `json:"cuisines"`
		DietaryTags    []Tag `json:"dietaryTags"`
		MaxCuisines    int   `json:"maxCuisines"`
		MaxDietaryTags int   `json:"maxDietaryTags"`
	}{[]Tag{}, []Tag{}, MaxCuisines, MaxDietaryTags}
	for _, x := range cs {
		out.Cuisines = append(out.Cuisines, Tag{x.ID, x.Slug, x.Name, str(x.Description)})
	}
	for _, x := range ds {
		out.DietaryTags = append(out.DietaryTags, Tag{x.ID, x.Slug, x.Name, str(x.Description)})
	}
	return httpx.Success(w, http.StatusOK, "Food tags fetched", out)
}

// BusinessCategories serves GET /profile/business-categories (new): the
// categories enabled for the merchant's country.
func (h *MerchantHandlers) BusinessCategories(w http.ResponseWriter, r *http.Request) error {
	ctx, c := r.Context(), access.From(r)
	m, err := merchantOf(ctx, h.Store.Q, c.MerchantID)
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.AvailableBusinessCategories(ctx, m.CountryId)
	if err != nil {
		return err
	}
	out := struct {
		BusinessCategories []Tag `json:"businessCategories"`
		Max                int   `json:"max"`
	}{[]Tag{}, MaxBusinessCategories}
	for _, x := range rows {
		out.BusinessCategories = append(out.BusinessCategories, Tag{x.ID, x.Slug, x.Name, str(x.Description)})
	}
	return httpx.Success(w, http.StatusOK, "Business categories fetched", out)
}

// GoLiveStatus serves GET /profile/go-live-status.
func (h *MerchantHandlers) GoLiveStatus(w http.ResponseWriter, r *http.Request) error {
	st, err := h.Live.GoLive(r.Context(), access.From(r).MerchantID)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Go-live status fetched", st)
}

// profilePutRequest is the full-form save. Fields are named one by one on purpose: a
// client can never set isPublished or a moderation column.
type profilePutRequest struct {
	DisplayName         *string         `json:"displayName"`
	Tagline             *string         `json:"tagline"`
	Description         *string         `json:"description"`
	Story               *string         `json:"story"`
	LogoStorageKey      *string         `json:"logoStorageKey"`
	CoverStorageKey     *string         `json:"coverStorageKey"`
	PublicEmail         *string         `json:"publicEmail"`
	PublicPhone         *string         `json:"publicPhone"`
	Website             *string         `json:"website"`
	SocialLinks         json.RawMessage `json:"socialLinks"`
	PrimaryCuisineID    *string         `json:"primaryCuisineId"`
	CuisineIDs          json.RawMessage `json:"cuisineIds"`
	DietaryTagIDs       json.RawMessage `json:"dietaryTagIds"`
	BusinessCategoryIDs json.RawMessage `json:"businessCategoryIds"` // absent: unchanged
	FoundedYear         *int32          `json:"foundedYear"`
	// UpdatedAt is the version the form loaded; when sent, a profile that
	// changed since is a 409 rather than silently overwritten.
	UpdatedAt *httpx.Time `json:"updatedAt"`
}

func trimmed(s *string) *string {
	if s == nil {
		return nil
	}
	v := strings.TrimSpace(*s)
	if v == "" {
		return nil
	}
	return &v
}

// Validate bounds what the form can send (Express relied on column types).
func (q *profilePutRequest) Validate() []httpx.FieldError {
	var errs []httpx.FieldError
	for _, f := range []struct {
		name string
		v    *string
		max  int
	}{{"displayName", q.DisplayName, 150}, {"tagline", q.Tagline, 200}, {"description", q.Description, 3000},
		{"story", q.Story, 8000}, {"publicEmail", q.PublicEmail, 254}, {"publicPhone", q.PublicPhone, 40},
		{"website", q.Website, 300}, {"logoStorageKey", q.LogoStorageKey, 300}, {"coverStorageKey", q.CoverStorageKey, 300}} {
		if f.v != nil && utf8.RuneCountInString(*f.v) > f.max {
			errs = append(errs, httpx.FieldError{Field: f.name, Message: "must be at most " + strconv.Itoa(f.max) + " characters"})
		}
	}
	if q.FoundedYear != nil && (*q.FoundedYear < 1000 || *q.FoundedYear > 3000) {
		errs = append(errs, httpx.FieldError{Field: "foundedYear", Message: "is not a year"})
	}
	return errs
}

// ids is normalizeIds: null or absent is none; anything but a list is 400;
// strings only, de-duplicated; over max is 400 TOO_MANY_SELECTED.
func pickIDs(raw json.RawMessage, max int, label string) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var list []any
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, apiErr(400, "INVALID_SELECTION", "Selected "+label+"s must be a list")
	}
	var out []string
	for _, v := range list {
		if s, ok := v.(string); ok && s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) > max {
		return nil, apiErr(400, "TOO_MANY_SELECTED", fmt.Sprintf("You can select up to %d %ss.", max, label))
	}
	return out, nil
}

func allIn(want []string, have []string) bool {
	for _, w := range want {
		if !slices.Contains(have, w) {
			return false
		}
	}
	return true
}

func flagKey(fs []moderation.Flag) string {
	k := make([]string, len(fs))
	for i, f := range fs {
		k[i] = f.Field + ":" + f.Reason + ":" + f.Match
	}
	slices.Sort(k)
	return strings.Join(k, "|")
}

func orphans(beforeLogo, beforeCover *string, afterLogo, afterCover *string) []string {
	kept := map[string]bool{}
	for _, k := range []*string{afterLogo, afterCover} {
		if k != nil {
			kept[*k] = true
		}
	}
	var out []string
	for _, k := range []*string{beforeLogo, beforeCover} {
		if k != nil && !kept[*k] && !slices.Contains(out, *k) {
			out = append(out, *k)
		}
	}
	return out
}

func samePtr(a pgtype.Text, b *string) bool {
	if !a.Valid || b == nil {
		return !a.Valid && b == nil
	}
	return a.String == *b
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func tagIDs(rows []Tag) []string {
	o := make([]string, len(rows))
	for i, t := range rows {
		o[i] = t.ID
	}
	return o
}

// Put serves PUT /api/merchant/v1/profile: create or update, a full-form save.
func (h *MerchantHandlers) Put(w http.ResponseWriter, r *http.Request) error {
	var in profilePutRequest
	if err := httpx.DecodeValid(w, r, &in); err != nil {
		return err
	}
	displayName := trimmed(in.DisplayName)
	if displayName == nil {
		return apiErr(400, "MISSING_FIELDS", "displayName is required")
	}
	ctx, c := r.Context(), access.From(r)
	now := h.now()
	cuisineIDs, err := pickIDs(in.CuisineIDs, MaxCuisines, "cuisine")
	if err != nil {
		return err
	}
	dietaryIDs, err := pickIDs(in.DietaryTagIDs, MaxDietaryTags, "dietary tag")
	if err != nil {
		return err
	}
	var categoryIDs []string
	setCategories := len(in.BusinessCategoryIDs) > 0 && string(in.BusinessCategoryIDs) != "null"
	if setCategories {
		if categoryIDs, err = pickIDs(in.BusinessCategoryIDs, MaxBusinessCategories, "business category"); err != nil {
			return err
		}
	}
	for _, k := range []*string{in.LogoStorageKey, in.CoverStorageKey} {
		if k != nil && *k != "" {
			if err := mapKeyErr(objectstore.OwnedProfileMediaKey(*k, c.MerchantID)); err != nil {
				return err
			}
		}
	}
	logo, cover := trimmed(in.LogoStorageKey), trimmed(in.CoverStorageKey)

	var out presented
	var dropped []string
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		q := tx.Q
		m, err := merchantOf(ctx, q, c.MerchantID)
		if err != nil {
			return err
		}
		existing, err := q.MerchantProfileLocked(ctx, c.MerchantID)
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if exists && in.UpdatedAt != nil && !time.Time(*in.UpdatedAt).Equal(existing.UpdatedAt.Time) {
			return errStaleProfile
		}

		// Food tags must be enabled in the merchant's own country: a stale
		// page or a hand-made request gets one specific error, never a silent drop.
		if len(cuisineIDs)+len(dietaryIDs) > 0 {
			cs, err := q.AvailableCuisines(ctx, m.CountryId)
			if err != nil {
				return err
			}
			ds, err := q.AvailableDietaryTags(ctx, m.CountryId)
			if err != nil {
				return err
			}
			var cT, dT []Tag
			for _, x := range cs {
				cT = append(cT, Tag{ID: x.ID})
			}
			for _, x := range ds {
				dT = append(dT, Tag{ID: x.ID})
			}
			if !allIn(cuisineIDs, tagIDs(cT)) {
				return apiErr(400, "TAG_NOT_AVAILABLE", "One of the cuisines you selected is no longer available in your country. Reload the page and try again.")
			}
			if !allIn(dietaryIDs, tagIDs(dT)) {
				return apiErr(400, "TAG_NOT_AVAILABLE", "One of the dietary tags you selected is no longer available in your country. Reload the page and try again.")
			}
		}
		if len(categoryIDs) > 0 {
			ok, err := q.UsableBusinessCategories(ctx, sqlc.UsableBusinessCategoriesParams{Ids: categoryIDs, CountryID: m.CountryId})
			if err != nil {
				return err
			}
			if !allIn(categoryIDs, ok) {
				return apiErr(400, "TAG_NOT_AVAILABLE", "One of the business categories you selected is no longer available in your country. Reload the page and try again.")
			}
		}

		tagline, description, story := trimmed(in.Tagline), trimmed(in.Description), trimmed(in.Story)
		contentChanged := !exists || existing.DisplayName != *displayName || !samePtr(existing.Tagline, tagline) ||
			!samePtr(existing.Description, description) || !samePtr(existing.Story, story)

		reviewStatus, flagReasons := sqlc.ProfileReviewStatusAUTOAPPROVED, []string{}
		var flagDetails []byte
		var flaggedAt, stale pgtype.Timestamp
		var rejection pgtype.Text
		var flags []moderation.Flag
		if exists {
			reviewStatus, flagReasons, flagDetails = existing.ReviewStatus, nz(existing.FlagReasons), existing.FlagDetails
			flaggedAt, rejection, stale = existing.FlaggedAt, existing.RejectionReason, existing.StaleNotifiedAt
		}
		notify := false
		if contentChanged {
			flags = moderation.ScreenText(
				moderation.Field{Name: "displayName", Value: *displayName}, moderation.Field{Name: "tagline", Value: deref(tagline)},
				moderation.Field{Name: "description", Value: deref(description)}, moderation.Field{Name: "story", Value: deref(story)})
			if f := moderation.CheckImpersonation(*displayName); f != nil {
				flags = append(flags, *f)
			}
			dup, err := q.DuplicateDisplayName(ctx, sqlc.DuplicateDisplayNameParams{DisplayName: *displayName, MerchantID: c.MerchantID, CountryID: m.CountryId})
			if err != nil {
				return err
			}
			if dup {
				flags = append(flags, moderation.Flag{Field: "displayName", Reason: moderation.ReasonDuplicateName})
			}
			var prev []moderation.Flag
			if exists && len(existing.FlagDetails) > 0 {
				_ = json.Unmarshal(existing.FlagDetails, &prev)
			}
			notify = len(flags) > 0 && flagKey(flags) != flagKey(prev)
			flagReasons = []string{}
			for _, f := range flags {
				if !slices.Contains(flagReasons, f.Reason) {
					flagReasons = append(flagReasons, f.Reason)
				}
			}
			flagDetails = nil
			if len(flags) > 0 {
				if flagDetails, err = json.Marshal(flags); err != nil {
					return err
				}
				reviewStatus, flaggedAt = sqlc.ProfileReviewStatusFLAGGED, store.TS(now)
			} else {
				reviewStatus, flaggedAt = sqlc.ProfileReviewStatusAUTOAPPROVED, pgtype.Timestamp{}
			}
			// A fresh edit supersedes a prior rejection and starts a fresh stale clock.
			rejection, stale = pgtype.Text{}, pgtype.Timestamp{}
		}

		var social []byte
		if s := strings.TrimSpace(string(in.SocialLinks)); s != "" && s != "null" {
			var obj map[string]any
			if json.Unmarshal(in.SocialLinks, &obj) != nil {
				return httpx.Validation(httpx.FieldError{Field: "socialLinks", Message: "must be an object"})
			}
			social = in.SocialLinks
		}
		year := pgtype.Int4{}
		if in.FoundedYear != nil {
			year = pgtype.Int4{Int32: *in.FoundedYear, Valid: true}
		}
		var id string
		if exists {
			id = existing.ID
			err = q.UpdateMerchantProfile(ctx, sqlc.UpdateMerchantProfileParams{ID: id, DisplayName: *displayName,
				Tagline: store.TextPtr(tagline), Description: store.TextPtr(description), Story: store.TextPtr(story),
				LogoStorageKey: store.TextPtr(logo), CoverStorageKey: store.TextPtr(cover),
				PublicEmail: store.TextPtr(trimmed(in.PublicEmail)), PublicPhone: store.TextPtr(trimmed(in.PublicPhone)),
				Website: store.TextPtr(trimmed(in.Website)), SocialLinks: social,
				PrimaryCuisineID: store.TextPtr(trimmed(in.PrimaryCuisineID)), FoundedYear: year,
				ReviewStatus: reviewStatus, FlagReasons: flagReasons, FlagDetails: flagDetails, FlaggedAt: flaggedAt,
				RejectionReason: rejection, StaleNotifiedAt: stale, Now: store.TS(now)})
			if err != nil {
				return err
			}
			if err := q.ClearProfileCuisines(ctx, id); err != nil {
				return err
			}
			if err := q.ClearProfileDietaryTags(ctx, id); err != nil {
				return err
			}
		} else {
			id, err = q.InsertMerchantProfile(ctx, sqlc.InsertMerchantProfileParams{MerchantID: c.MerchantID, DisplayName: *displayName,
				Tagline: store.TextPtr(tagline), Description: store.TextPtr(description), Story: store.TextPtr(story),
				LogoStorageKey: store.TextPtr(logo), CoverStorageKey: store.TextPtr(cover),
				PublicEmail: store.TextPtr(trimmed(in.PublicEmail)), PublicPhone: store.TextPtr(trimmed(in.PublicPhone)),
				Website: store.TextPtr(trimmed(in.Website)), SocialLinks: social,
				PrimaryCuisineID: store.TextPtr(trimmed(in.PrimaryCuisineID)), FoundedYear: year,
				ReviewStatus: reviewStatus, FlagReasons: flagReasons, FlagDetails: flagDetails, FlaggedAt: flaggedAt, Now: store.TS(now)})
			if err != nil {
				return err
			}
		}
		if len(cuisineIDs) > 0 {
			if err := q.InsertProfileCuisines(ctx, sqlc.InsertProfileCuisinesParams{ProfileID: id, Ids: cuisineIDs}); err != nil {
				return err
			}
		}
		if len(dietaryIDs) > 0 {
			if err := q.InsertProfileDietaryTags(ctx, sqlc.InsertProfileDietaryTagsParams{ProfileID: id, Ids: dietaryIDs}); err != nil {
				return err
			}
		}
		if setCategories {
			if err := q.ClearProfileBusinessCategories(ctx, id); err != nil {
				return err
			}
			if len(categoryIDs) > 0 {
				if err := q.InsertProfileBusinessCategories(ctx, sqlc.InsertProfileBusinessCategoriesParams{ProfileID: id, Ids: categoryIDs}); err != nil {
					return err
				}
			}
		}

		action, ctxName := "merchant_profile.updated", "updated"
		if !exists {
			action, ctxName = "merchant_profile.created", "created"
		}
		if err := tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), action, "MerchantProfile", id,
			map[string]any{"after": map[string]any{"reviewStatus": string(reviewStatus), "contentChanged": contentChanged}},
			map[string]any{"merchantId": c.MerchantID}, now); err != nil {
			return err
		}
		if contentChanged && len(flags) > 0 {
			if err := tx.Audit(ctx, store.System, "merchant_profile.flagged", "MerchantProfile", id,
				map[string]any{"after": map[string]any{"flagReasons": flagReasons}},
				map[string]any{"context": ctxName, "flagDetails": flags, "merchantId": c.MerchantID}, now); err != nil {
				return err
			}
			if notify {
				if err := tx.Enqueue(ctx, events.TopicProfileFlagged, id, events.ProfileFlagged{ProfileID: id, MerchantID: c.MerchantID,
					MerchantName: m.LegalBusinessName, CountryID: m.CountryId, DisplayName: *displayName, Flags: flags, Context: ctxName}); err != nil {
					return err
				}
			}
		}
		if err := tx.Enqueue(ctx, events.TopicMerchantChanged, c.MerchantID,
			events.MerchantChanged{MerchantID: c.MerchantID, CountryID: m.CountryId, Action: "profile_changed"}); err != nil {
			return err
		}
		if exists {
			dropped = orphans(str(existing.LogoStorageKey), str(existing.CoverStorageKey), logo, cover)
		}
		saved, err := q.MerchantProfileByMerchant(ctx, c.MerchantID)
		if err != nil {
			return err
		}
		out, err = h.present(ctx, q, saved)
		return err
	})
	if err != nil {
		return err
	}
	h.discard(ctx, dropped)
	return httpx.Success(w, http.StatusOK, "Profile saved", out)
}

// discard removes bucket objects a save has just orphaned, best-effort and
// after the commit: a storage hiccup must never undo a save the merchant was
// told succeeded.
func (h *MerchantHandlers) discard(ctx context.Context, keys []string) {
	if len(keys) == 0 || h.Objects == nil || !h.Objects.Enabled() {
		return
	}
	bg := context.WithoutCancel(ctx)
	go func() {
		for _, k := range keys {
			if err := h.Objects.Delete(bg, k); err != nil {
				logger.FromContext(bg).Warn("failed to delete orphaned profile media", "key", k, "err", err.Error())
			}
		}
	}()
}

func mapKeyErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, objectstore.ErrMissingKey):
		return apiErr(400, "MISSING_FIELDS", "storageKey is required")
	case errors.Is(err, objectstore.ErrInvalidKey):
		return apiErr(400, "INVALID_STORAGE_KEY", "Invalid storage key")
	default:
		return apiErr(403, "FORBIDDEN", "That file does not belong to your profile")
	}
}

type presignRequest struct {
	Kind        any    `json:"kind"`
	ContentType string `json:"contentType"`
	FileSize    any    `json:"fileSize"`
}

// PresignMedia serves POST /profile/media/presign: a signed upload URL for the
// logo or cover. The extension comes from the content type, never a filename.
func (h *MerchantHandlers) PresignMedia(w http.ResponseWriter, r *http.Request) error {
	var in presignRequest
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	c := access.From(r)
	kind, _ := in.Kind.(string)
	if kind != "logo" && kind != "cover" {
		return apiErr(400, "INVALID_MEDIA_KIND", "kind must be one of: logo, cover")
	}
	ext, ok := imageExt[in.ContentType]
	if !ok {
		return apiErr(400, "UNSUPPORTED_MEDIA_TYPE", "Unsupported image type — upload a JPEG, PNG or WebP.")
	}
	size := math.NaN()
	switch v := in.FileSize.(type) {
	case float64:
		size = v
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			size = f
		}
	}
	if math.IsNaN(size) || math.IsInf(size, 0) || size <= 0 {
		return apiErr(400, "MISSING_FIELDS", "fileSize is required")
	}
	if size > maxImageBytes {
		return apiErr(400, "FILE_TOO_LARGE", "Image is too large — the maximum size is 5MB.")
	}
	if h.Objects == nil || !h.Objects.Enabled() {
		return errNoStorage
	}
	key := objectstore.ProfileMediaKey(kind, c.MerchantID, ext)
	url, err := h.Objects.PresignPut(r.Context(), key, in.ContentType)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Upload URL generated", map[string]string{"uploadUrl": url, "storageKey": key})
}

// DiscardMedia serves DELETE /profile/media: an upload the merchant abandoned
// before saving. The key must be the merchant's own and must not be one the
// saved profile still points at.
func (h *MerchantHandlers) DiscardMedia(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		StorageKey any `json:"storageKey"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, c := r.Context(), access.From(r)
	key, _ := in.StorageKey.(string)
	if err := mapKeyErr(objectstore.OwnedProfileMediaKey(key, c.MerchantID)); err != nil {
		return err
	}
	p, err := h.Store.Q.MerchantProfileByMerchant(ctx, c.MerchantID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil && ((p.LogoStorageKey.Valid && p.LogoStorageKey.String == key) || (p.CoverStorageKey.Valid && p.CoverStorageKey.String == key)) {
		return apiErr(409, "MEDIA_IN_USE", "That image is still part of your saved profile. Remove it and save first.")
	}
	if h.Objects != nil && h.Objects.Enabled() {
		if derr := h.Objects.Delete(ctx, key); derr != nil {
			logger.FromContext(ctx).Warn("failed to delete discarded profile media", "err", derr.Error())
		}
	}
	return httpx.Success(w, http.StatusOK, "Image removed", map[string]bool{"discarded": true})
}

// Publish serves POST /profile/publish: the merchant goes live. The go-live
// status is the single authority; publish enforces exactly it.
func (h *MerchantHandlers) Publish(w http.ResponseWriter, r *http.Request) error {
	ctx, c := r.Context(), access.From(r)
	now := h.now()
	var out row
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		m, err := merchantOf(ctx, tx.Q, c.MerchantID)
		if err != nil {
			return err
		}
		p, err := tx.Q.MerchantProfileLocked(ctx, c.MerchantID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apiErr(400, "PROFILE_NOT_FOUND", "Create your public profile before going live")
		}
		if err != nil {
			return err
		}
		switch p.ReviewStatus {
		case sqlc.ProfileReviewStatusFLAGGED:
			return apiErr(400, "PROFILE_UNDER_REVIEW", "Your profile is pending review and cannot be published yet")
		case sqlc.ProfileReviewStatusMANUALLYREJECTED:
			msg := "Your profile was rejected by an admin"
			if p.RejectionReason.Valid && p.RejectionReason.String != "" {
				msg = "Your profile was rejected: " + p.RejectionReason.String
			}
			return apiErr(400, "PROFILE_REJECTED", msg)
		}
		st, err := h.Live.GoLive(ctx, c.MerchantID)
		if err != nil {
			return err
		}
		if !st.HasVerifiedPayoutAccount {
			return apiErr(400, "PAYOUT_ACCOUNT_REQUIRED", "Add and verify a payout account before going live")
		}
		if !st.HasActiveOutlet {
			return apiErr(400, "OUTLET_REQUIRED", "Add at least one active outlet before going live")
		}
		if !st.CanGoLive {
			return apiErr(400, "NOT_READY_TO_GO_LIVE", "Your storefront isn't ready to go live yet ("+strings.Join(st.Blockers, ", ")+")")
		}
		if err := tx.Q.PublishProfile(ctx, sqlc.PublishProfileParams{ID: p.ID, Now: store.TS(now)}); err != nil {
			return err
		}
		if err := tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "merchant_profile.published", "MerchantProfile", p.ID,
			map[string]any{"before": map[string]any{"isPublished": p.IsPublished}, "after": map[string]any{"isPublished": true}},
			map[string]any{"merchantId": c.MerchantID}, now); err != nil {
			return err
		}
		if err := tx.Enqueue(ctx, events.TopicMerchantChanged, c.MerchantID,
			events.MerchantChanged{MerchantID: c.MerchantID, CountryID: m.CountryId, Action: "published"}); err != nil {
			return err
		}
		saved, err := tx.Q.MerchantProfileByMerchant(ctx, c.MerchantID)
		out = toRow(saved)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "You're live!", out)
}

// Unpublish serves POST /profile/unpublish.
func (h *MerchantHandlers) Unpublish(w http.ResponseWriter, r *http.Request) error {
	ctx, c := r.Context(), access.From(r)
	now := h.now()
	var out row
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		m, err := merchantOf(ctx, tx.Q, c.MerchantID)
		if err != nil {
			return err
		}
		p, err := tx.Q.MerchantProfileLocked(ctx, c.MerchantID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apiErr(404, "NOT_FOUND", "Profile not found")
		}
		if err != nil {
			return err
		}
		if !p.IsPublished {
			return apiErr(400, "ALREADY_UNPUBLISHED", "Profile is already unpublished")
		}
		if err := tx.Q.UnpublishProfile(ctx, sqlc.UnpublishProfileParams{ID: p.ID, Now: store.TS(now)}); err != nil {
			return err
		}
		if err := tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "merchant_profile.unpublished", "MerchantProfile", p.ID,
			map[string]any{"before": map[string]any{"isPublished": true}, "after": map[string]any{"isPublished": false}},
			map[string]any{"merchantId": c.MerchantID}, now); err != nil {
			return err
		}
		if err := tx.Enqueue(ctx, events.TopicMerchantChanged, c.MerchantID,
			events.MerchantChanged{MerchantID: c.MerchantID, CountryID: m.CountryId, Action: "unpublished"}); err != nil {
			return err
		}
		saved, err := tx.Q.MerchantProfileByMerchant(ctx, c.MerchantID)
		out = toRow(saved)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Profile unpublished", out)
}

// moderateScope loads the merchant for an admin decision: another country's
// merchant, outside the admin's scope, and a missing one are all 404.
func moderateScope(ctx context.Context, q *sqlc.Queries, merchantID string) (sqlc.MerchantCountryForAdminRow, error) {
	a, _ := iam.ActorFrom(ctx)
	au, _ := iam.AdminAuthorityOf(a)
	m, err := q.MerchantCountryForAdmin(ctx, merchantID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !au.Scope.Covers(m.CountryId, "")) {
		return m, errMerchantMissing
	}
	return m, err
}

// Approve serves POST /api/admin/v1/merchants/profiles/{merchantId}/approve.
func (h *MerchantHandlers) Approve(w http.ResponseWriter, r *http.Request) error {
	return h.decide(w, r, true)
}

// Reject serves POST .../reject (a reason is required; a live profile goes down).
func (h *MerchantHandlers) Reject(w http.ResponseWriter, r *http.Request) error {
	return h.decide(w, r, false)
}

func (h *MerchantHandlers) decide(w http.ResponseWriter, r *http.Request, approve bool) error {
	var in struct {
		Reason string `json:"reason"`
	}
	if !approve {
		if err := httpx.Decode(w, r, &in); err != nil {
			return err
		}
		if strings.TrimSpace(in.Reason) == "" {
			return apiErr(400, "MISSING_FIELDS", "reason is required")
		}
	}
	ctx := r.Context()
	a, _ := iam.ActorFrom(ctx)
	now := h.now()
	var out row
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		m, err := moderateScope(ctx, tx.Q, r.PathValue("merchantId"))
		if err != nil {
			return err
		}
		p, err := tx.Q.MerchantProfileLocked(ctx, m.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apiErr(404, "NOT_FOUND", "This merchant has no public profile yet")
		}
		if err != nil {
			return err
		}
		action, to := "merchant_profile.approved", "MANUALLY_APPROVED"
		reason := strings.TrimSpace(in.Reason)
		if approve {
			if p.ReviewStatus == sqlc.ProfileReviewStatusMANUALLYAPPROVED {
				return apiErr(400, "ALREADY_APPROVED", "This profile is already approved")
			}
			err = tx.Q.ApproveProfile(ctx, sqlc.ApproveProfileParams{ID: p.ID, AdminID: store.Text(a.ID), Now: store.TS(now)})
		} else {
			if p.ReviewStatus == sqlc.ProfileReviewStatusMANUALLYREJECTED {
				return apiErr(400, "ALREADY_REJECTED", "This profile is already rejected")
			}
			action, to = "merchant_profile.rejected", "MANUALLY_REJECTED"
			if err = tx.Q.RejectProfile(ctx, sqlc.RejectProfileParams{ID: p.ID, AdminID: store.Text(a.ID), Reason: store.Text(reason), Now: store.TS(now)}); err == nil {
				err = tx.Q.InsertMerchantNotification(ctx, sqlc.InsertMerchantNotificationParams{MerchantID: m.ID, Type: "PROFILE_REJECTED",
					Title: "Your public profile was rejected", Message: reason, CreatedAt: store.TS(now)})
			}
		}
		if err != nil {
			return err
		}
		meta := map[string]any{"merchantId": m.ID}
		if !approve {
			meta["reason"], meta["forceUnpublished"] = reason, p.IsPublished
		}
		if err := tx.Audit(ctx, store.Admin(a.ID), action, "MerchantProfile", p.ID,
			map[string]any{"before": map[string]any{"reviewStatus": string(p.ReviewStatus), "isPublished": p.IsPublished},
				"after": map[string]any{"reviewStatus": to, "isPublished": p.IsPublished && approve}}, meta, now); err != nil {
			return err
		}
		if err := tx.Enqueue(ctx, events.TopicMerchantChanged, m.ID,
			events.MerchantChanged{MerchantID: m.ID, CountryID: m.CountryId, Action: "profile_moderated"}); err != nil {
			return err
		}
		saved, err := tx.Q.MerchantProfileByMerchant(ctx, m.ID)
		out = toRow(saved)
		return err
	})
	if err != nil {
		return err
	}
	msg := "Profile approved"
	if !approve {
		msg = "Profile rejected"
	}
	return httpx.Success(w, http.StatusOK, msg, out)
}
