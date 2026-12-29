// Package library is the platform's controlled reasons: what a consequential
// admin action is justified by, and what its merchant is told. A platform reason
// serves every country; a country's own version, which shares its code, replaces
// it there. One rule decides what an admin may give (Resolve), whoever asks.
package library

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/reasons/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/reasons/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Other is the reserved code of "none of the listed reasons fits". It is never a
// row: it has its own rule.
const Other = "OTHER"

const (
	otherAtLeast = 20
	mostText     = 1000
)

// action is something a reason can justify, named by its audit verb.
type action struct {
	// governs is the permission to do it, and so to write its reasons.
	governs iam.PermissionKey
	// asked: the action takes its reason from the library today. The others take
	// free text; reasons written for them keep them, and nobody is offered them.
	asked bool
	// ownWords: who acts may say what they found in place of a listed reason's text. An application
	// is one applicant's; what is said of an item is the platform's standard.
	ownWords bool
}

var actions = map[string]action{
	"menu_item.sent_back":      {governs: iam.PermMerchantsMealsModerate, asked: true},
	"modifier_group.sent_back": {governs: iam.PermMerchantsMealsModerate, asked: true},
	"meal.hidden":              {governs: iam.PermMerchantsMealsModerate, asked: true},
	"menu_item.suspended":      {governs: iam.PermMerchantsMealsEnforce, asked: true},
	"menu_item.banned":         {governs: iam.PermMerchantsMealsEnforce, asked: true},
	"meal.suspended":           {governs: iam.PermMerchantsMealsEnforce, asked: true},

	"merchant_application.rejected":       {governs: iam.PermMerchantsApplicationsReject, asked: true, ownWords: true},
	"merchant_application.needs_revision": {governs: iam.PermMerchantsApplicationsReview, asked: true, ownWords: true},
	"outlet_application.rejected":         {governs: iam.PermMerchantsOutletApplicationsReject, asked: true, ownWords: true},
	"outlet_application.needs_revision":   {governs: iam.PermMerchantsOutletApplicationsReview, asked: true, ownWords: true},

	"merchant_account.suspended": {governs: iam.PermMerchantsAccountsSuspend},
	"merchant_account.banned":    {governs: iam.PermMerchantsAccountsBan},
	"outlet.suspended":           {governs: iam.PermMerchantsOutletsModerate},
	"customer.suspended":         {governs: iam.PermCustomersAccountsSuspend},
	"customer.refund":            {governs: iam.PermCustomersOrdersRefund},
	"admin_user.suspended":       {governs: iam.PermAdminUsersAccountsSuspend},
	"admin_user.deactivated":     {governs: iam.PermAdminUsersAccountsDeactivate},
}

// asked are the actions that take a reason, by name.
func asked() []string {
	out := []string{}
	for name, a := range actions {
		if a.asked {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// Deciding are the permissions of the actions that take a reason.
func Deciding() []iam.PermissionKey {
	out := []iam.PermissionKey{}
	for _, name := range asked() {
		if k := actions[name].governs; !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

// Choice is what an admin gave for an action on something in a country.
type Choice struct {
	Action, CountryID, Code string
	// Words are the admin's own, for the merchant.
	Words string
	Scope iam.Scope
}

// Reason is why, as a snapshot: whoever acts keeps it, and a later edit of the
// library rewrites nothing. The shape is the audit trail's.
type Reason struct {
	ReasonID        *string `json:"reasonId"`
	Code            string  `json:"code"`
	Label           string  `json:"label"`
	MerchantMessage string  `json:"merchantMessage"`
	IsOther         bool    `json:"isOther"`
}

// Resolve checks a choice. A listed reason brings its own explanation, which the
// admin may replace only where the action takes their words. "Other" needs one of
// at least 20 characters, and is not for a market admin, who escalates instead.
// Read on db.
func Resolve(ctx context.Context, db store.DB, c Choice) (Reason, error) {
	c.Code, c.Words = strings.TrimSpace(c.Code), strings.TrimSpace(c.Words)
	if len([]rune(c.Words)) > mostText {
		return Reason{}, refuse(http.StatusBadRequest, "MESSAGE_TOO_LONG", "The message to the merchant must be at most 1000 characters")
	}
	switch c.Code {
	case "":
		return Reason{}, refuse(http.StatusBadRequest, "REASON_REQUIRED", "Choose a reason for this action")
	case Other:
		if !c.Scope.IsCountryWide() {
			return Reason{}, refuse(http.StatusForbidden, "OTHER_REASON_NOT_ALLOWED", "Market admins choose a predefined reason. If none fits, escalate to a country admin.")
		}
		if len([]rune(c.Words)) < otherAtLeast {
			return Reason{}, refuse(http.StatusBadRequest, "OTHER_NEEDS_EXPLANATION", `"Other" needs an explanation for the merchant of at least 20 characters`)
		}
		return Reason{Code: Other, Label: "Other", MerchantMessage: c.Words, IsOther: true}, nil
	}
	if c.Words != "" && !actions[c.Action].ownWords {
		return Reason{}, refuse(http.StatusBadRequest, "MERCHANT_MESSAGE_ONLY_FOR_OTHER", `A predefined reason carries its own explanation; only "Other" takes one`)
	}
	row, err := sqlc.New(db).ReasonFor(ctx, sqlc.ReasonForParams{Code: c.Code, CountryID: c.CountryID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Reason{}, refuse(http.StatusBadRequest, "INVALID_REASON_CODE", "Unknown or inactive reason")
	case err != nil:
		return Reason{}, err
	case !slices.Contains(row.AppliesTo, c.Action):
		return Reason{}, refuse(http.StatusBadRequest, "REASON_NOT_APPLICABLE", `"`+row.Label+`" is not a reason for this action`)
	}
	message := strings.TrimSpace(row.Description)
	if message == "" {
		return Reason{}, refuse(http.StatusBadRequest, "REASON_HAS_NO_EXPLANATION", `"`+row.Label+`" has no merchant explanation configured`)
	}
	if c.Words != "" {
		message = c.Words
	}
	return Reason{ReasonID: &row.ID, Code: row.Code, Label: row.Label, MerchantMessage: message}, nil
}
