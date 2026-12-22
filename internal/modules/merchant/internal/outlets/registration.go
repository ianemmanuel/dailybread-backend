package outlets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/access"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/moderation"
)

// Outlet registration and editing (merchant PLAN 1.8): the merchant registers
// an outlet (PENDING_ACTIVATION: approval is not trading), edits it, and picks
// the primary one. Where an outlet may be registered is Geography's decision;
// whether its documents clear it is Compliance's; moderation is the
// platform's. Merchant owns the identity, location, delivery terms, review
// status and primary flag, and never writes clearance (only Compliance does).
// Wire shapes and error codes are the Express backend's.

// The delivery-radius bounds (Express lib/delivery/radius.ts).
const (
	defaultRadiusKm = 10
	minRadiusKm     = 0.5
	maxRadiusKm     = 30
	// proximityDegrees is how close another of the merchant's outlets must be
	// to flag DUPLICATE_COORDINATES (Express OUTLET_PROXIMITY_DEGREES).
	proximityDegrees = 0.00045
)

// Geography's registration refusals, in merchant-facing words. Generic on
// purpose: a restriction's reason and category are never shown.
var registrationRefusal = map[string]string{
	"COUNTRY_NOT_OPEN":           "New outlets can't be registered in your country right now.",
	"OTHER_MARKETPLACE_AREA":     "This location is outside the areas where outlets can be registered.",
	"LOCATION_RESTRICTED":        "Outlets can't be registered at this location right now.",
	"OUTSIDE_MARKETPLACE_AREA":   "This location is outside the areas where outlets can be registered.",
	"DESTINATION_NOT_OPEN":       "Outlets can't be registered at this location right now.",
	"REGISTRATION_CLOSED":        "Outlet registration isn't open in this area yet.",
	"ARRANGEMENT_NOT_AVAILABLE":  "Outlets can't be registered at this location right now.",
	"EXTERNAL_DELIVERY_DISABLED": "Outlets can't be registered at this location right now.",
}

// RegistrationGeography answers Geography's §5.1: may an outlet of a merchant
// registered in the country be registered at the point? Reasons are
// Geography's codes; an error means it could not be asked.
type RegistrationGeography interface {
	RegistrationAt(ctx context.Context, countryID string, latitude, longitude float64, at time.Time) (allowed bool, reasons []string, err error)
}

// Clearance is Compliance's outlet clearance (the Compliance module owns the
// rule and the stored value). Status is the LIVE verdict (writes nothing);
// Recompute decides and stores it. An error is never approval.
type Clearance interface {
	Status(ctx context.Context, outletID string, at time.Time) (string, error)
	Recompute(ctx context.Context, outletID string, at time.Time) (string, error)
}

// Registration serves the merchant's outlet registration and editing routes.
type Registration struct {
	Store     *store.Store
	Geography RegistrationGeography
	Clearance Clearance
	Now       func() time.Time
}

func (h *Registration) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

func apiErr(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	errGeoDown       = apiErr(http.StatusServiceUnavailable, "GEOGRAPHY_UNAVAILABLE", "Outlet locations can't be checked right now. Please try again in a moment.")
	errNotYours      = apiErr(http.StatusNotFound, "NOT_FOUND", "Outlet not found")
	errAccountGone   = apiErr(http.StatusNotFound, "NOT_FOUND", "Merchant account not found")
	errAccountStatus = apiErr(http.StatusForbidden, "ACCOUNT_INACTIVE", "Your account is not active")
)

// outletRow is the outlet as Express serialises it (Prisma field order).
type outletRow struct {
	ID                      string          `json:"id"`
	MerchantID              string          `json:"merchantId"`
	Name                    string          `json:"name"`
	Slug                    *string         `json:"slug"`
	Avatar                  *string         `json:"avatar"`
	Bio                     *string         `json:"bio"`
	CoverBanner             *string         `json:"coverBanner"`
	Images                  []string        `json:"images"`
	CityID                  string          `json:"cityId"`
	AddressLine1            string          `json:"addressLine1"`
	AddressLine2            *string         `json:"addressLine2"`
	PostalCode              *string         `json:"postalCode"`
	Neighborhood            *string         `json:"neighborhood"`
	Latitude                float64         `json:"latitude"`
	Longitude               float64         `json:"longitude"`
	DeliveryRadius          *float64        `json:"deliveryRadius"`
	DeliveryZones           json.RawMessage `json:"deliveryZones"`
	Phone                   *string         `json:"phone"`
	Email                   *string         `json:"email"`
	Ratings                 float64         `json:"ratings"`
	TotalReviews            int32           `json:"totalReviews"`
	IsFeatured              bool            `json:"isFeatured"`
	AdminStatus             string          `json:"adminStatus"`
	AdminSuspendedAt        *httpx.Time     `json:"adminSuspendedAt"`
	AdminSuspendUntil       *httpx.Time     `json:"adminSuspendUntil"`
	AdminBannedAt           *httpx.Time     `json:"adminBannedAt"`
	MerchantDisabledAt      *httpx.Time     `json:"merchantDisabledAt"`
	DeletedAt               *httpx.Time     `json:"deletedAt"`
	MerchantUpdatedAt       *httpx.Time     `json:"merchantUpdatedAt"`
	CreatedAt               *httpx.Time     `json:"createdAt"`
	ReviewStatus            string          `json:"reviewStatus"`
	AdminReviewedBy         *string         `json:"adminReviewedBy"`
	FlagReasons             []string        `json:"flagReasons"`
	FlaggedAt               *httpx.Time     `json:"flaggedAt"`
	ReviewedAt              *httpx.Time     `json:"reviewedAt"`
	IsMainOutlet            bool            `json:"isMainOutlet"`
	TemporarilyClosedUntil  *httpx.Time     `json:"temporarilyClosedUntil"`
	RejectionReason         *string         `json:"rejectionReason"`
	AdminSuspensionReason   *string         `json:"adminSuspensionReason"`
	AdminBanReason          *string         `json:"adminBanReason"`
	ClearanceStatus         string          `json:"clearanceStatus"`
	ClearanceUpdatedAt      *httpx.Time     `json:"clearanceUpdatedAt"`
	DeliveryFeeMinor        *int32          `json:"deliveryFeeMinor"`
	MinimumOrderMinor       *int32          `json:"minimumOrderMinor"`
	Status                  string          `json:"status"`
	UpdatedAt               *httpx.Time     `json:"updatedAt"`
	ActivatedAt             *httpx.Time     `json:"activatedAt"`
	ActivatedByAdminID      *string         `json:"activatedByAdminId"`
	DecommissionedAt        *httpx.Time     `json:"decommissionedAt"`
	DecommissionReason      *string         `json:"decommissionReason"`
	DecommissionedByAdminID *string         `json:"decommissionedByAdminId"`
	OperatingFormatID       *string         `json:"operatingFormatId"`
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

func i32(v pgtype.Int4) *int32 {
	if !v.Valid {
		return nil
	}
	x := v.Int32
	return &x
}

func toOutletRow(o sqlc.Outlet) outletRow {
	r := outletRow{ID: o.ID, MerchantID: o.MerchantId, Name: o.Name, Slug: str(o.Slug), Avatar: str(o.Avatar), Bio: str(o.Bio),
		CoverBanner: str(o.CoverBanner), Images: o.Images, CityID: o.CityId, AddressLine1: o.AddressLine1,
		AddressLine2: str(o.AddressLine2), PostalCode: str(o.PostalCode), Neighborhood: str(o.Neighborhood),
		Latitude: o.Latitude, Longitude: o.Longitude, Phone: str(o.Phone), Email: str(o.Email), Ratings: o.Ratings,
		TotalReviews: o.TotalReviews, IsFeatured: o.IsFeatured, AdminStatus: string(o.AdminStatus),
		AdminSuspendedAt: tm(o.AdminSuspendedAt), AdminSuspendUntil: tm(o.AdminSuspendUntil), AdminBannedAt: tm(o.AdminBannedAt),
		MerchantDisabledAt: tm(o.MerchantDisabledAt), DeletedAt: tm(o.DeletedAt), MerchantUpdatedAt: tm(o.MerchantUpdatedAt),
		CreatedAt: tm(o.CreatedAt), ReviewStatus: string(o.ReviewStatus), AdminReviewedBy: str(o.AdminReviewedBy),
		FlagReasons: o.FlagReasons, FlaggedAt: tm(o.FlaggedAt), ReviewedAt: tm(o.ReviewedAt), IsMainOutlet: o.IsMainOutlet,
		TemporarilyClosedUntil: tm(o.TemporarilyClosedUntil), RejectionReason: str(o.RejectionReason),
		AdminSuspensionReason: str(o.AdminSuspensionReason), AdminBanReason: str(o.AdminBanReason),
		ClearanceStatus: string(o.ClearanceStatus), ClearanceUpdatedAt: tm(o.ClearanceUpdatedAt),
		DeliveryFeeMinor: i32(o.DeliveryFeeMinor), MinimumOrderMinor: i32(o.MinimumOrderMinor), Status: string(o.Status),
		UpdatedAt: tm(o.UpdatedAt), ActivatedAt: tm(o.ActivatedAt), ActivatedByAdminID: str(o.ActivatedByAdminId),
		DecommissionedAt: tm(o.DecommissionedAt), DecommissionReason: str(o.DecommissionReason),
		DecommissionedByAdminID: str(o.DecommissionedByAdminId), OperatingFormatID: str(o.OperatingFormatId)}
	if o.DeliveryRadius.Valid {
		v := o.DeliveryRadius.Float64
		r.DeliveryRadius = &v
	}
	if len(o.DeliveryZones) > 0 {
		r.DeliveryZones = o.DeliveryZones
	}
	if r.FlagReasons == nil {
		r.FlagReasons = []string{}
	}
	return r
}

// loose is a JSON value that may be absent, null, a number or a numeric
// string: Express coerces with Number(), so a form may send either.
type loose struct {
	Present bool
	Null    bool
	Num     float64
	Bad     bool // present, not null, not a number
}

func (l *loose) UnmarshalJSON(b []byte) error {
	l.Present = true
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch x := v.(type) {
	case nil:
		l.Null = true
	case float64:
		l.Num = x
	case string:
		if strings.TrimSpace(x) == "" {
			l.Null = true // Express: "" is "not given" for the radius
			return nil
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			l.Bad = true
		}
		l.Num = f
	default:
		l.Bad = true
	}
	return nil
}

// has reports a value to use (present, not null).
func (l loose) has() bool { return l.Present && !l.Null }

type outletBody struct {
	Name              *string `json:"name"`
	AddressLine1      *string `json:"addressLine1"`
	AddressLine2      *string `json:"addressLine2"`
	CityID            *string `json:"cityId"`
	Neighborhood      *string `json:"neighborhood"`
	PostalCode        *string `json:"postalCode"`
	Latitude          loose   `json:"latitude"`
	Longitude         loose   `json:"longitude"`
	Phone             *string `json:"phone"`
	Email             *string `json:"email"`
	Bio               *string `json:"bio"`
	DeliveryRadius    loose   `json:"deliveryRadius"`
	MinimumOrderMinor loose   `json:"minimumOrderMinor"`
	DeliveryFeeMinor  loose   `json:"deliveryFeeMinor"`
}

// Validate bounds what a form can send.
func (b *outletBody) Validate() []httpx.FieldError {
	var errs []httpx.FieldError
	for _, f := range []struct {
		name string
		v    *string
		max  int
	}{{"name", b.Name, 150}, {"addressLine1", b.AddressLine1, 300}, {"addressLine2", b.AddressLine2, 300},
		{"neighborhood", b.Neighborhood, 150}, {"postalCode", b.PostalCode, 30}, {"phone", b.Phone, 40},
		{"email", b.Email, 254}, {"bio", b.Bio, 2000}} {
		if f.v != nil && len([]rune(*f.v)) > f.max {
			errs = append(errs, httpx.FieldError{Field: f.name, Message: "must be at most " + strconv.Itoa(f.max) + " characters"})
		}
	}
	coord := func(name string, l loose, lim float64) {
		if l.has() && (l.Bad || math.IsNaN(l.Num) || math.IsInf(l.Num, 0) || math.Abs(l.Num) > lim) {
			errs = append(errs, httpx.FieldError{Field: name, Message: "is not a valid coordinate"})
		}
	}
	coord("latitude", b.Latitude, 90)
	coord("longitude", b.Longitude, 180)
	money := func(name string, l loose) {
		if l.has() && (l.Bad || l.Num < 0 || l.Num != math.Trunc(l.Num) || l.Num > math.MaxInt32) {
			errs = append(errs, httpx.FieldError{Field: name, Message: "must be a whole number of minor units, zero or more"})
		}
	}
	money("minimumOrderMinor", b.MinimumOrderMinor)
	money("deliveryFeeMinor", b.DeliveryFeeMinor)
	return errs
}

// radius is validateDeliveryRadiusKm: absent/null/"" is the platform default
// (stored null); anything else must be a number in [0.5, 30], kept to 100 m.
func radius(l loose) (*float64, error) {
	if !l.has() {
		return nil, nil
	}
	if l.Bad || math.IsNaN(l.Num) || math.IsInf(l.Num, 0) {
		return nil, apiErr(400, "NOT_A_NUMBER", "Delivery radius must be a number of kilometres.")
	}
	if l.Num < minRadiusKm {
		return nil, apiErr(400, "TOO_SMALL", fmt.Sprintf("Delivery radius must be at least %v km. Leave it blank to use the default of %d km.", minRadiusKm, defaultRadiusKm))
	}
	if l.Num > maxRadiusKm {
		return nil, apiErr(400, "TOO_LARGE", fmt.Sprintf("Delivery radius cannot be more than %d km.", maxRadiusKm))
	}
	km := math.Round(l.Num*10) / 10
	return &km, nil
}

func minor(l loose) pgtype.Int4 {
	if !l.has() {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: int32(l.Num), Valid: true}
}

func radiusCol(km *float64) pgtype.Float8 {
	if km == nil {
		return pgtype.Float8{}
	}
	return pgtype.Float8{Float64: *km, Valid: true}
}

func txt(s *string) pgtype.Text { return store.TextPtr(s) }

// checkRegistration asks Geography whether an outlet may be registered at the
// point: 422 with its strongest reason, 503 when it cannot be asked. It never
// falls back to another rule.
func (h *Registration) checkRegistration(ctx context.Context, countryID string, lat, lng float64, now time.Time) error {
	if h.Geography == nil {
		return errGeoDown
	}
	ok, reasons, err := h.Geography.RegistrationAt(ctx, countryID, lat, lng, now)
	if err != nil {
		slog.WarnContext(ctx, "outlet registration: geography unavailable", slog.Any("err", err))
		return errGeoDown
	}
	if ok {
		return nil
	}
	code := "LOCATION_RESTRICTED"
	if len(reasons) > 0 {
		code = reasons[0]
	}
	msg, known := registrationRefusal[code]
	if !known {
		msg = "Outlets can't be registered at this location right now."
	}
	fe := make([]httpx.FieldError, len(reasons))
	for i, r := range reasons {
		fe[i] = httpx.FieldError{Field: "location", Message: r}
	}
	return &httpx.Error{Status: http.StatusUnprocessableEntity, Code: code, Message: msg, Fields: fe}
}

// flagChecks is Express's runFlagChecks: moderation of the name and bio, a
// duplicate name in the city, and another outlet within ~50 m. It only ever
// raises a flag for review; it never refuses the save.
func flagChecks(ctx context.Context, q *sqlc.Queries, merchantID, cityID, name string, lat, lng float64, excludeID string, bio *string) ([]string, error) {
	var flags []string
	add := func(f string) {
		if !slices.Contains(flags, f) {
			flags = append(flags, f)
		}
	}
	for _, hit := range moderation.ScreenText(moderation.Field{Name: "name", Value: name}, moderation.Field{Name: "bio", Value: deref(bio)}) {
		switch hit.Field {
		case "name":
			add("INAPPROPRIATE_NAME")
		case "bio":
			add("INAPPROPRIATE_DESCRIPTION")
		}
	}
	dup, err := q.DuplicateOutletNameInCity(ctx, sqlc.DuplicateOutletNameInCityParams{MerchantID: merchantID, CityID: cityID, Name: name, ExcludeID: excludeID})
	if err != nil {
		return nil, err
	}
	if dup {
		add("DUPLICATE_NAME_IN_CITY")
	}
	near, err := q.NearbyOutlet(ctx, sqlc.NearbyOutletParams{MerchantID: merchantID, ExcludeID: excludeID, Latitude: lat, Longitude: lng, Degrees: proximityDegrees})
	if err != nil {
		return nil, err
	}
	if near {
		add("DUPLICATE_COORDINATES")
	}
	return flags, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func trimmedPtr(s *string) *string {
	if s == nil {
		return nil
	}
	v := strings.TrimSpace(*s)
	return &v
}

func statusFor(flags []string) sqlc.OutletReviewStatus {
	if len(flags) > 0 {
		return sqlc.OutletReviewStatusFLAGGED
	}
	return sqlc.OutletReviewStatusAUTOAPPROVED
}

// Create serves POST /api/merchant/v1/outlets.
func (h *Registration) Create(w http.ResponseWriter, r *http.Request) error {
	var b outletBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	name, addr := trimmedPtr(b.Name), trimmedPtr(b.AddressLine1)
	if name == nil || *name == "" || addr == nil || *addr == "" || b.CityID == nil || *b.CityID == "" || !b.Latitude.has() || !b.Longitude.has() {
		return apiErr(400, "MISSING_FIELDS", "name, addressLine1, cityId, latitude, and longitude are required")
	}
	ctx, c, now := r.Context(), access.From(r), h.now()
	km, err := radius(b.DeliveryRadius)
	if err != nil {
		return err
	}
	lat, lng := b.Latitude.Num, b.Longitude.Num

	var created sqlc.Outlet
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		q := tx.Q
		if _, err := q.MerchantLockForOutlets(ctx, c.MerchantID); errors.Is(err, pgx.ErrNoRows) {
			return errAccountGone
		} else if err != nil {
			return err
		}
		m, err := q.MerchantForProfile(ctx, c.MerchantID)
		if err != nil {
			return err
		}
		if m.Status != "ACTIVE" {
			return errAccountStatus
		}
		city, err := q.CityForOutlet(ctx, *b.CityID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apiErr(404, "NOT_FOUND", "City not found")
		}
		if err != nil {
			return err
		}
		if city.CountryId != m.CountryId {
			return apiErr(400, "CITY_COUNTRY_MISMATCH", "City does not belong to your registered country")
		}
		if city.Status != "ACTIVE" {
			return apiErr(400, "CITY_INACTIVE", "This city is not currently active")
		}
		if err := h.checkRegistration(ctx, m.CountryId, lat, lng, now); err != nil {
			return err
		}
		flags, err := flagChecks(ctx, q, c.MerchantID, city.ID, *name, lat, lng, "", trimmedPtr(b.Bio))
		if err != nil {
			return err
		}
		count, err := q.MerchantOutletCount(ctx, c.MerchantID)
		if err != nil {
			return err
		}
		var flaggedAt pgtype.Timestamp
		if len(flags) > 0 {
			flaggedAt = store.TS(now)
		}
		// The INSERT omits the clearance columns: the outlet starts
		// PENDING_DOCUMENTS (fail-closed) until Compliance has decided.
		created, err = q.InsertOutlet(ctx, sqlc.InsertOutletParams{MerchantID: c.MerchantID, CityID: city.ID, Name: *name,
			AddressLine1: *addr, AddressLine2: txt(trimmedPtr(b.AddressLine2)), Neighborhood: txt(trimmedPtr(b.Neighborhood)),
			PostalCode: txt(trimmedPtr(b.PostalCode)), Latitude: lat, Longitude: lng, Phone: txt(trimmedPtr(b.Phone)),
			Email: txt(trimmedPtr(b.Email)), Bio: txt(trimmedPtr(b.Bio)), DeliveryRadius: radiusCol(km),
			MinimumOrderMinor: minor(b.MinimumOrderMinor), DeliveryFeeMinor: minor(b.DeliveryFeeMinor),
			IsMainOutlet: count == 0, ReviewStatus: statusFor(flags), FlagReasons: flags, FlaggedAt: flaggedAt, Now: store.TS(now)})
		if err != nil {
			return err
		}
		if err := tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "outlet.created", "Outlet", created.ID,
			map[string]any{"after": map[string]any{"name": *name, "cityId": city.ID, "isMainOutlet": count == 0, "reviewStatus": string(statusFor(flags))}},
			map[string]any{"merchantId": c.MerchantID}, now); err != nil {
			return err
		}
		if len(flags) > 0 {
			if err := tx.Audit(ctx, store.System, "outlet.flagged", "Outlet", created.ID,
				map[string]any{"after": map[string]any{"flagReasons": flags}}, map[string]any{"context": "created"}, now); err != nil {
				return err
			}
		}
		return tx.Enqueue(ctx, events.TopicOutletChanged, created.ID,
			events.OutletChanged{OutletID: created.ID, MerchantID: c.MerchantID, Action: "created"})
	})
	if err != nil {
		return err
	}
	// Compliance decides the new outlet's clearance, after the commit. If it
	// cannot, the outlet stays PENDING_DOCUMENTS (closed) and reconciliation
	// repairs it: a failure here is never approval.
	if h.Clearance != nil {
		if _, err := h.Clearance.Recompute(ctx, created.ID, now); err != nil {
			slog.WarnContext(ctx, "outlet clearance not decided at creation; it stays closed", slog.String("outletId", created.ID), slog.Any("err", err))
		} else if fresh, err := h.Store.Q.OutletOwnedForUpdate(ctx, sqlc.OutletOwnedForUpdateParams{ID: created.ID, MerchantID: c.MerchantID}); err == nil {
			created = fresh
		}
	}
	return httpx.Success(w, http.StatusCreated, "Outlet created successfully", toOutletRow(created))
}

// Update serves PATCH /api/merchant/v1/outlets/{id}. Only the fields sent are
// changed; a null radius clears it back to the platform default.
func (h *Registration) Update(w http.ResponseWriter, r *http.Request) error {
	var b outletBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, c, now := r.Context(), access.From(r), h.now()
	id := r.PathValue("id")
	var out sqlc.Outlet
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		q := tx.Q
		cur, err := q.OutletOwnedForUpdate(ctx, sqlc.OutletOwnedForUpdateParams{ID: id, MerchantID: c.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !c.CoversOutlet(cur.ID)) {
			return errNotYours
		}
		if err != nil {
			return err
		}
		switch {
		case cur.Status == "DECOMMISSIONED":
			return apiErr(403, "OUTLET_DECOMMISSIONED", "This outlet has been decommissioned and cannot be edited")
		case cur.Status == "SUSPENDED":
			return apiErr(403, "OUTLET_SUSPENDED", "This outlet is suspended and cannot be edited")
		case cur.AdminStatus == "SUSPENDED_COMPLIANCE":
			return apiErr(403, "OUTLET_SUSPENDED_COMPLIANCE", "This outlet is suspended because a required document expired. Upload a current version under Documents to restore it.")
		}
		set := func(p *string, old string) string {
			if p == nil {
				return old
			}
			return strings.TrimSpace(*p)
		}
		opt := func(p *string, old pgtype.Text) pgtype.Text {
			if p == nil {
				return old
			}
			return txt(trimmedPtr(p))
		}
		name, addr := set(b.Name, cur.Name), set(b.AddressLine1, cur.AddressLine1)
		if name == "" || addr == "" {
			return httpx.Validation(httpx.FieldError{Field: map[bool]string{true: "name", false: "addressLine1"}[name == ""], Message: "must not be empty"})
		}
		lat, lng := cur.Latitude, cur.Longitude
		if b.Latitude.has() {
			lat = b.Latitude.Num
		}
		if b.Longitude.has() {
			lng = b.Longitude.Num
		}
		bio := opt(b.Bio, cur.Bio)

		// A moved pin must still be somewhere outlets may register; an edit
		// that keeps the pin (the form sends it back) is not re-judged.
		pinMoved := lat != cur.Latitude || lng != cur.Longitude
		if pinMoved {
			m, err := q.MerchantForProfile(ctx, c.MerchantID)
			if err != nil {
				return err
			}
			if err := h.checkRegistration(ctx, m.CountryId, lat, lng, now); err != nil {
				return err
			}
		}

		reviewStatus, flags, rejection, flaggedAt := cur.ReviewStatus, cur.FlagReasons, cur.RejectionReason, cur.FlaggedAt
		nameChanged := b.Name != nil && name != cur.Name
		bioChanged := b.Bio != nil && bio != cur.Bio
		var newFlags []string
		reflagged := pinMoved || nameChanged || bioChanged
		if reflagged {
			newFlags, err = flagChecks(ctx, q, c.MerchantID, cur.CityId, name, lat, lng, cur.ID, str(bio))
			if err != nil {
				return err
			}
			flags, reviewStatus = newFlags, statusFor(newFlags)
			// A fresh edit supersedes a prior rejection.
			rejection = pgtype.Text{}
			if len(newFlags) > 0 {
				flaggedAt = store.TS(now)
			}
		}
		km := cur.DeliveryRadius
		if b.DeliveryRadius.Present {
			v, err := radius(b.DeliveryRadius)
			if err != nil {
				return err
			}
			km = radiusCol(v)
		}
		minOrder, fee := cur.MinimumOrderMinor, cur.DeliveryFeeMinor
		if b.MinimumOrderMinor.has() {
			minOrder = minor(b.MinimumOrderMinor)
		}
		if b.DeliveryFeeMinor.has() {
			fee = minor(b.DeliveryFeeMinor)
		}
		out, err = q.UpdateOutletDetails(ctx, sqlc.UpdateOutletDetailsParams{ID: cur.ID, Name: name, AddressLine1: addr,
			AddressLine2: opt(b.AddressLine2, cur.AddressLine2), Neighborhood: opt(b.Neighborhood, cur.Neighborhood),
			PostalCode: opt(b.PostalCode, cur.PostalCode), Phone: opt(b.Phone, cur.Phone), Email: opt(b.Email, cur.Email),
			Bio: bio, Latitude: lat, Longitude: lng, DeliveryRadius: km, MinimumOrderMinor: minOrder, DeliveryFeeMinor: fee,
			ReviewStatus: reviewStatus, FlagReasons: flags, FlaggedAt: flaggedAt, RejectionReason: rejection, Now: store.TS(now)})
		if err != nil {
			return err
		}
		if err := tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "outlet.updated", "Outlet", cur.ID,
			map[string]any{"before": map[string]any{"reviewStatus": string(cur.ReviewStatus)}, "after": map[string]any{"reviewStatus": string(reviewStatus)}},
			map[string]any{"merchantId": c.MerchantID, "pinMoved": pinMoved}, now); err != nil {
			return err
		}
		if reflagged && len(newFlags) > 0 {
			if err := tx.Audit(ctx, store.System, "outlet.flagged", "Outlet", cur.ID,
				map[string]any{"after": map[string]any{"flagReasons": newFlags}}, map[string]any{"context": "updated"}, now); err != nil {
				return err
			}
		}
		return tx.Enqueue(ctx, events.TopicOutletChanged, cur.ID, events.OutletChanged{OutletID: cur.ID, MerchantID: c.MerchantID, Action: "updated"})
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Outlet updated successfully", toOutletRow(out))
}

// SetPrimary serves POST /api/merchant/v1/outlets/{id}/set-primary: exactly
// one main outlet, changed in one transaction.
func (h *Registration) SetPrimary(w http.ResponseWriter, r *http.Request) error {
	ctx, c, now := r.Context(), access.From(r), h.now()
	id := r.PathValue("id")
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		q := tx.Q
		if _, err := q.MerchantLockForOutlets(ctx, c.MerchantID); err != nil {
			return errAccountGone
		}
		cur, err := q.OutletOwnedForUpdate(ctx, sqlc.OutletOwnedForUpdateParams{ID: id, MerchantID: c.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !c.CoversOutlet(cur.ID)) {
			return errNotYours
		}
		if err != nil {
			return err
		}
		if cur.Status == "DECOMMISSIONED" {
			return apiErr(403, "OUTLET_DECOMMISSIONED", "This outlet has been decommissioned")
		}
		if err := q.ClearMainOutlet(ctx, sqlc.ClearMainOutletParams{MerchantID: c.MerchantID, ID: cur.ID, Now: store.TS(now)}); err != nil {
			return err
		}
		if err := q.SetMainOutlet(ctx, sqlc.SetMainOutletParams{ID: cur.ID, Now: store.TS(now)}); err != nil {
			return err
		}
		if err := tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "outlet.primary_changed", "Outlet", cur.ID,
			map[string]any{"after": map[string]any{"isMainOutlet": true}}, map[string]any{"merchantId": c.MerchantID}, now); err != nil {
			return err
		}
		return tx.Enqueue(ctx, events.TopicOutletChanged, cur.ID, events.OutletChanged{OutletID: cur.ID, MerchantID: c.MerchantID, Action: "updated"})
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Primary outlet updated successfully", map[string]bool{"success": true})
}

// Approve serves POST /api/admin/v1/merchants/outlets/{outletId}/approve: the
// review decision on a flagged outlet. Merchant is the single writer of
// reviewStatus; an out-of-scope outlet is 404.
func (h *Lifecycle) Approve(w http.ResponseWriter, r *http.Request) error {
	return h.review(w, r, true)
}

// Reject serves POST .../reject (a reason is required).
func (h *Lifecycle) Reject(w http.ResponseWriter, r *http.Request) error {
	return h.review(w, r, false)
}

func (h *Lifecycle) review(w http.ResponseWriter, r *http.Request, approve bool) error {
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
	a, now := adminOf(r), h.now()
	var out sqlc.Outlet
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		ctx := r.Context()
		o, err := lock(ctx, tx, a, r.PathValue("outletId"))
		if err != nil {
			return err
		}
		action, msgTo := "outlet.approved", "MANUALLY_APPROVED"
		var meta any
		if approve {
			if o.ReviewStatus == "MANUALLY_APPROVED" {
				return apiErr(400, "ALREADY_APPROVED", "This outlet is already approved")
			}
			out, err = tx.Q.ApproveOutletReview(ctx, sqlc.ApproveOutletReviewParams{ID: o.ID, AdminID: store.Text(a.id), Now: store.TS(now)})
		} else {
			if o.ReviewStatus == "MANUALLY_REJECTED" {
				return apiErr(400, "ALREADY_REJECTED", "This outlet is already rejected")
			}
			action, msgTo = "outlet.rejected", "MANUALLY_REJECTED"
			reason := strings.TrimSpace(in.Reason)
			meta = map[string]any{"reason": reason}
			out, err = tx.Q.RejectOutletReview(ctx, sqlc.RejectOutletReviewParams{ID: o.ID, AdminID: store.Text(a.id), Reason: store.Text(reason), Now: store.TS(now)})
		}
		if err != nil {
			return err
		}
		if err := tx.Audit(ctx, store.Admin(a.id), action, "Outlet", o.ID,
			map[string]any{"before": map[string]any{"reviewStatus": o.ReviewStatus}, "after": map[string]any{"reviewStatus": msgTo}}, meta, now); err != nil {
			return err
		}
		return tx.Enqueue(ctx, events.TopicOutletChanged, o.ID, events.OutletChanged{OutletID: o.ID, MerchantID: o.MerchantId, Action: "moderated"})
	})
	if err != nil {
		return err
	}
	msg := "Outlet approved"
	if !approve {
		msg = "Outlet rejected"
	}
	return httpx.Success(w, http.StatusOK, msg, toOutletRow(out))
}
