package admin

import (
	"context"
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The admin session (Go ADR-0002 §3.1, slice 8D). IAM's root package declares
// the route and its policy; Session assembles the response, byte-equal to the
// Express backend's (cmd/sessiondiff), from read-only contributors that the
// owning modules implement: IAM decides who is asking and what they may see.

// MerchantNavFlags answers the admin sidebar's merchant dots (Merchant
// Management): admin.merchant.compliance/appeal and admin.merchantProfile.
type MerchantNavFlags interface {
	HasOpenComplianceIssues(ctx context.Context, countryIDs []string) (bool, error)
	HasOpenAppealIssues(ctx context.Context, countryIDs []string) (bool, error)
	HasFlaggedProfiles(ctx context.Context, countryIDs []string) (bool, error)
}

// ReviewerCaseload answers, for the unavailable-reviewers list (8F plan §1.2
// A3), how many open merchant applications each reviewer is assigned:
// Merchant Management's data, reached through its module.
type ReviewerCaseload interface {
	OpenApplicationCounts(ctx context.Context, reviewerIDs []string) (map[string]int, error)
}

// MealNavFlags answers the admin sidebar's flagged-dish dot (Meals).
type MealNavFlags interface {
	HasFlaggedMeals(ctx context.Context, countryIDs []string) (bool, error)
}

// Session serves GET /api/admin/v1/auth/session.
type Session struct {
	MerchantNav MerchantNavFlags
	MealNav     MealNavFlags
}

type adminSessionRole struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

type adminSessionScopeRow struct {
	ID          string  `json:"id"`
	AdminUserID string  `json:"adminUserId"`
	ScopeType   string  `json:"scopeType"`
	CountryID   *string `json:"countryId"`
	CityID      *string `json:"cityId"`
}

type adminSessionScope struct {
	Valid         bool                   `json:"valid"`
	InvalidReason *string                `json:"invalidReason"`
	IsGlobal      bool                   `json:"isGlobal"`
	CountryIDs    []string               `json:"countryIds"`
	CityIDs       []string               `json:"cityIds"`
	Tier          Tier                   `json:"tier"`
	Scopes        []adminSessionScopeRow `json:"scopes"`
}

// adminSession is AdminSessionData (admin.session.service.ts buildAdminSession),
// plus the nav dots the controller adds after it, in the controller's order.
type adminSession struct {
	ID          string            `json:"id"`
	Email       string            `json:"email"`
	FirstName   string            `json:"firstName"`
	LastName    string            `json:"lastName"`
	MiddleName  *string           `json:"middleName"`
	Role        *adminSessionRole `json:"role"`
	Permissions []PermissionKey   `json:"permissions"`
	Scope       adminSessionScope `json:"scope"`

	HasOpenComplianceIssues *bool `json:"hasOpenComplianceIssues,omitempty"`
	HasOpenAppealIssues     *bool `json:"hasOpenAppealIssues,omitempty"`
	HasFlaggedProfiles      *bool `json:"hasFlaggedProfiles,omitempty"`
	HasFlaggedMeals         *bool `json:"hasFlaggedMeals,omitempty"`
}

// GET /api/admin/v1/auth/session (admin.session.controller.ts).
func (h *Session) Serve(w http.ResponseWriter, r *http.Request) error {
	a, _ := core.ActorFrom(r.Context())
	ad, _ := Of(a)
	s := adminSession{
		ID: a.ID, Email: a.Email,
		FirstName: ad.Profile.FirstName, LastName: ad.Profile.LastName, MiddleName: ad.Profile.MiddleName,
		Permissions: ad.Permissions.Keys(),
		Scope: adminSessionScope{
			Valid:      ad.ScopeValid,
			IsGlobal:   ad.Scope.IsGlobal(),
			CountryIDs: ad.Scope.CountryIDs(),
			CityIDs:    ad.Scope.CityIDs(),
			Tier:       ad.Scope.Tier(),
			Scopes:     []adminSessionScopeRow{},
		},
	}
	if s.Permissions == nil {
		s.Permissions = []PermissionKey{}
	}
	if s.Scope.CountryIDs == nil {
		s.Scope.CountryIDs = []string{}
	}
	if s.Scope.CityIDs == nil {
		s.Scope.CityIDs = []string{}
	}
	if ad.Role != "" {
		s.Role = &adminSessionRole{Name: ad.Role, DisplayName: ad.Profile.RoleDisplayName}
	}
	if ad.ScopeInvalidReason != "" {
		reason := string(ad.ScopeInvalidReason)
		s.Scope.InvalidReason = &reason
	}
	for _, row := range ad.Rows {
		s.Scope.Scopes = append(s.Scope.Scopes, adminSessionScopeRow{
			ID: row.ID, AdminUserID: a.ID, ScopeType: row.ScopeType,
			CountryID: nonEmpty(row.CountryID), CityID: nonEmpty(row.CityID),
		})
	}

	// The nav dots: only for a country- or city-scoped admin who holds the
	// permission (a GLOBAL admin's sidebar shows no dots). A flagged dish is
	// decided dish-wide, so its dot is never shown to a CITY-tier admin.
	if countries := ad.Scope.CountryIDs(); !ad.Scope.IsGlobal() && len(countries) > 0 {
		ctx, p := r.Context(), ad.Permissions
		var err error
		if p.Has(PermMerchantsComplianceRead) {
			if s.HasOpenComplianceIssues, err = flag(h.MerchantNav.HasOpenComplianceIssues(ctx, countries)); err != nil {
				return err
			}
		}
		if p.Has(PermMerchantsAppealsRead) {
			if s.HasOpenAppealIssues, err = flag(h.MerchantNav.HasOpenAppealIssues(ctx, countries)); err != nil {
				return err
			}
		}
		if p.Has(PermMerchantsProfilesModerate) {
			if s.HasFlaggedProfiles, err = flag(h.MerchantNav.HasFlaggedProfiles(ctx, countries)); err != nil {
				return err
			}
		}
		if p.Has(PermMerchantsMealsModerate) && ad.Scope.Tier() != TierCity {
			if s.HasFlaggedMeals, err = flag(h.MealNav.HasFlaggedMeals(ctx, countries)); err != nil {
				return err
			}
		}
	}
	return httpx.OK(w, s)
}

func flag(v bool, err error) (*bool, error) {
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
