// Package moderation is the ERP's side of the catalogue (menu architecture
// §15): the review queues of items, groups, add-ons and labels, the platform's
// sanctions, one offering's controls, and a market admin's escalations. An admin
// never edits what a merchant wrote.
package moderation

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
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Handlers serve the ERP's catalogue routes.
type Handlers struct{ *core.Env }

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	errItem     = refuse(http.StatusNotFound, "NOT_FOUND", "Menu item not found")
	errGroup    = refuse(http.StatusNotFound, "NOT_FOUND", "Group not found")
	errAddOn    = refuse(http.StatusNotFound, "NOT_FOUND", "Add-on not found")
	errOffering = refuse(http.StatusNotFound, "NOT_FOUND", "Offering not found")
	errWide     = refuse(http.StatusForbidden, "DISH_WIDE_ACTION_NEEDS_COUNTRY_SCOPE",
		"This acts on the item at every outlet that sells it. A country or global admin decides that; act on a single offering instead.")
	errApproved = refuse(http.StatusBadRequest, "ALREADY_APPROVED", "This is already approved")
	errDraft    = refuse(http.StatusConflict, "INVALID_STATUS_TRANSITION", "This is still a draft. It is reviewed once the merchant puts it on the menu.")
	errStatus   = refuse(http.StatusConflict, "STATUS_CHANGED", "This changed since you opened it. Reload and try again.")
	errExpected = refuse(http.StatusBadRequest, "MISSING_FIELDS", "Send the state you were looking at.")
)

// admin is who asks, and what they can reach.
type admin struct {
	id    string
	scope iam.Scope
	// countries: nil is every country. reach: the outlets of a market admin, nil
	// for anyone whose scope is a country or wider.
	countries, reach []string
}

// admin reads the actor. A market admin's outlets are placed first, so that a
// page and its counts cover the same ground.
func (h *Handlers) admin(r *http.Request) (admin, error) {
	actor, _ := iam.ActorFrom(r.Context())
	au, _ := iam.AdminAuthorityOf(actor)
	a := admin{id: actor.ID, scope: au.Scope}
	switch {
	case a.scope.IsGlobal():
	case a.scope.IsCountryWide():
		a.countries = append([]string{}, a.scope.CountryIDs()...)
	default: // a market, or nothing at all
		a.countries, a.reach = []string{a.scope.MarketCountryID()}, []string{}
		if areas := a.scope.MarketplaceAreaIDs(); len(areas) > 0 {
			ids, err := h.Geography.OutletsInMarkets(r.Context(), h.Store.DB(), a.scope.MarketCountryID(), areas)
			if err != nil {
				return a, err
			}
			a.reach = append(a.reach, ids...)
		}
	}
	return a, nil
}

// wide refuses an act on an item, a group or an add-on by someone who holds only
// a market: it would reach outlets that are not theirs. 403, not 404: they see it.
func (a admin) wide() error {
	if !a.scope.IsCountryWide() {
		return errWide
	}
	return nil
}

// country resolves the ?country filter, an id or a slug, inside the scope.
func (h *Handlers) country(ctx context.Context, a admin, ref string) (string, error) {
	if ref == "" {
		return "", nil
	}
	id, err := h.Store.Q.CountryByRefInScope(ctx, sqlc.CountryByRefInScopeParams{Ref: ref, Countries: a.countries})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", refuse(http.StatusNotFound, "COUNTRY_NOT_FOUND", "Country not found")
	}
	return id, err
}

// currencies of countries, by id.
func (h *Handlers) currencies(ctx context.Context, countryIDs ...string) (map[string]core.Currency, error) {
	out := map[string]core.Currency{}
	for _, id := range countryIDs {
		if _, known := out[id]; known {
			continue
		}
		c, err := h.Geography.Country(ctx, h.Store.DB(), id)
		if err != nil {
			return nil, err
		}
		out[id] = c.Currency
	}
	return out, nil
}

// oneOf reads a filter that has a fixed set of values.
func oneOf(r *http.Request, name string, values ...string) (string, error) {
	v := core.Query(r, name)
	if v != "" && !slices.Contains(values, v) {
		return "", httpx.Validation(httpx.FieldError{Field: name, Message: "must be one of " + strings.Join(values, ", ")})
	}
	return v, nil
}

var reviews = []string{rules.AutoApproved, rules.Flagged, rules.ManuallyApproved, rules.ManuallyRejected}

type merchantRef struct {
	ID                string `json:"id"`
	LegalBusinessName string `json:"legalBusinessName"`
	CountryID         string `json:"countryId"`
}

func (h *Handlers) photo(key string) *string {
	if key == "" || h.Images.Public == nil {
		return nil
	}
	if u := h.Images.Public.URL(key); u != "" {
		return &u
	}
	return nil
}

// ─── Reasons ─────────────────────────────────────────────────────────────────

// The actions a governed reason justifies: each is its audit verb, as
// AdminActionReason.appliesTo stores it and the ERP offers it (MealReasonActions).
const (
	sendBackItem  = "menu_item.sent_back"
	banItem       = "menu_item.banned"
	suspendItem   = "menu_item.suspended"
	sendBackGroup = "modifier_group.sent_back"
	hideOffering  = "meal.hidden"
	suspendOffer  = "meal.suspended"
)

var reasonActions = []string{sendBackItem, banItem, suspendItem, sendBackGroup, hideOffering, suspendOffer}

const (
	otherReason  = "OTHER"
	otherAtLeast = 20
	reasonText   = 1000
)

// verdict is the body of every decision: the state the admin was looking at, and
// a reason where the action needs one.
type verdict struct {
	UpdatedAt       *httpx.Time `json:"expectedUpdatedAt"`
	Status          string      `json:"status"`
	ExpectedStatus  string      `json:"expectedStatus"`
	ExpectedHidden  *bool       `json:"expectedHidden"`
	ReasonCode      string      `json:"reasonCode"`
	MerchantMessage string      `json:"merchantMessage"`
	InternalNote    string      `json:"internalNote"`
	// Reason was free text once. Refused, not ignored: whoever still sends it would
	// believe the merchant was told.
	Reason any `json:"reason"`
}

func (b *verdict) Validate() []httpx.FieldError {
	b.ReasonCode, b.MerchantMessage, b.InternalNote = strings.TrimSpace(b.ReasonCode), strings.TrimSpace(b.MerchantMessage), strings.TrimSpace(b.InternalNote)
	var errs []httpx.FieldError
	for name, v := range map[string]string{"merchantMessage": b.MerchantMessage, "internalNote": b.InternalNote} {
		if len([]rune(v)) > reasonText {
			errs = append(errs, httpx.FieldError{Field: name, Message: "must be at most 1000 characters"})
		}
	}
	return errs
}

func decide(w http.ResponseWriter, r *http.Request) (verdict, error) {
	var b verdict
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return b, err
	}
	if b.Reason != nil {
		return b, refuse(http.StatusBadRequest, "UNSUPPORTED_FIELD", `"reason" is not accepted: send reasonCode, with merchantMessage for Other, and internalNote if you like`)
	}
	return b, nil
}

// reason is a snapshot of why: a later edit of the library never rewrites what
// an action was justified by. The shape is the audit trail's.
type reason struct {
	ReasonID        *string `json:"reasonId"`
	Code            string  `json:"code"`
	Label           string  `json:"label"`
	MerchantMessage string  `json:"merchantMessage"`
	IsOther         bool    `json:"isOther"`
}

// choose checks the reason of an action on a target in a country. A reason of the
// library brings its own explanation for the merchant; "Other" needs one written,
// and is not for a market admin, who escalates instead.
func choose(ctx context.Context, q *sqlc.Queries, a admin, b verdict, action, countryID string) (reason, error) {
	switch b.ReasonCode {
	case "":
		return reason{}, refuse(http.StatusBadRequest, "REASON_REQUIRED", "Choose a reason for this action")
	case otherReason:
		if !a.scope.IsCountryWide() {
			return reason{}, refuse(http.StatusForbidden, "OTHER_REASON_NOT_ALLOWED", "Market admins choose a predefined reason. If none fits, escalate to a country admin.")
		}
		if len([]rune(b.MerchantMessage)) < otherAtLeast {
			return reason{}, refuse(http.StatusBadRequest, "OTHER_NEEDS_EXPLANATION", `"Other" needs an explanation for the merchant of at least 20 characters`)
		}
		return reason{Code: otherReason, Label: "Other", MerchantMessage: b.MerchantMessage, IsOther: true}, nil
	}
	if b.MerchantMessage != "" {
		return reason{}, refuse(http.StatusBadRequest, "MERCHANT_MESSAGE_ONLY_FOR_OTHER", `A predefined reason carries its own explanation; only "Other" takes one`)
	}
	row, err := q.ActionReasonByCode(ctx, sqlc.ActionReasonByCodeParams{Code: b.ReasonCode, CountryID: countryID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return reason{}, refuse(http.StatusBadRequest, "INVALID_REASON_CODE", "Unknown or inactive reason")
	case err != nil:
		return reason{}, err
	case !slices.Contains(row.AppliesTo, action):
		return reason{}, refuse(http.StatusBadRequest, "REASON_NOT_APPLICABLE", `"`+row.Label+`" is not a reason for this action`)
	case strings.TrimSpace(row.Description) == "":
		return reason{}, refuse(http.StatusBadRequest, "REASON_HAS_NO_EXPLANATION", `"`+row.Label+`" has no merchant explanation configured`)
	}
	return reason{ReasonID: &row.ID, Code: row.Code, Label: row.Label, MerchantMessage: strings.TrimSpace(row.Description)}, nil
}

// noted is the metadata of a decision.
func noted(why *reason, note string, more map[string]any) map[string]any {
	out := map[string]any{}
	if why != nil {
		out["reason"] = *why
	}
	if note != "" {
		out["internalNote"] = note
	}
	for k, v := range more {
		out[k] = v
	}
	return out
}

func review(from sqlc.ProfileReviewStatus, to string) map[string]any {
	return map[string]any{"before": map[string]any{"reviewStatus": from}, "after": map[string]any{"reviewStatus": to}}
}

// tell notifies the merchant and has the storefront read again, in the
// decision's own transaction: they learn only of what happened.
func tell(ctx context.Context, c *core.Change, kind sqlc.MerchantNotificationType, title, message string) error {
	if kind != "" {
		if err := c.Q.InsertMerchantNotification(ctx, sqlc.InsertMerchantNotificationParams{MerchantID: c.MerchantID, Type: kind, Title: title, Message: message, CreatedAt: store.TS(c.Now)}); err != nil {
			return err
		}
	}
	return storefront.Purge(ctx, c.Tx, c.MerchantID)
}

// Overview: GET /api/admin/v1/catalogue/overview: what is waiting, in scope.
func (h *Handlers) Overview(w http.ResponseWriter, r *http.Request) error {
	ctx, q := r.Context(), h.Store.Q
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	items, err := q.AdminItemCounts(ctx, sqlc.AdminItemCountsParams{Countries: a.countries, Reach: a.reach})
	if err != nil {
		return err
	}
	groups, err := q.AdminGroupCounts(ctx, sqlc.AdminGroupCountsParams{Countries: a.countries, Reach: a.reach})
	if err != nil {
		return err
	}
	addOns, err := q.AdminAddOnCounts(ctx, sqlc.AdminAddOnCountsParams{Countries: a.countries, Reach: a.reach})
	if err != nil {
		return err
	}
	labels, err := q.AdminLabelCounts(ctx, sqlc.AdminLabelCountsParams{Countries: a.countries, Reach: a.reach})
	if err != nil {
		return err
	}
	offerings, err := q.AdminOfferingCounts(ctx, sqlc.AdminOfferingCountsParams{Countries: a.countries, Reach: a.reach, Now: store.TS(h.Now())})
	if err != nil {
		return err
	}
	pending, err := q.PendingEscalations(ctx, sqlc.PendingEscalationsParams{Countries: a.countries, Reach: a.reach})
	if err != nil {
		return err
	}
	latest, err := h.escalations(ctx, a, sqlc.EscalationsParams{Status: "PENDING", Most: 5})
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"items": itemCounts(items), "modifierGroups": queueCounts{groups.Flagged, groups.Rejected}, "addOns": queueCounts{addOns.Flagged, addOns.Rejected}, "labels": queueCounts{labels.Flagged, labels.Rejected},
		"offerings": offeringCounts(offerings), "escalations": map[string]any{"pending": pending, "latest": latest}, "canActItemWide": a.scope.IsCountryWide()})
}

type itemCounts struct {
	Flagged   int32 `json:"flagged"`
	Rejected  int32 `json:"rejected"`
	Suspended int32 `json:"suspended"`
	Banned    int32 `json:"banned"`
}

type queueCounts struct {
	Flagged  int32 `json:"flagged"`
	Rejected int32 `json:"rejected"`
}

type offeringCounts struct {
	Current     int32 `json:"current"`
	Unavailable int32 `json:"unavailable"`
	Hidden      int32 `json:"hidden"`
	Suspended   int32 `json:"suspended"`
}
