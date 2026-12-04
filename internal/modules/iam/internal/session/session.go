// Package session assembles IAM's three session responses.
package session

import (
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/domain"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Handlers serve the three session endpoints (Go ADR-0002 §3.1). IAM's root
// package declares the routes and their policies; these assemble each
// response, byte-equal to the Express backend's (cmd/sessiondiff), from the
// contributors the owning modules implement.
type Handlers struct {
	Sessions domain.SessionContributors
}

// ─── Admin ───────────────────────────────────────────────────────────────────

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
	Tier          domain.Tier            `json:"tier"`
	Scopes        []adminSessionScopeRow `json:"scopes"`
}

// adminSession is AdminSessionData (admin.session.service.ts buildAdminSession),
// plus the nav dots the controller adds after it, in the controller's order.
type adminSession struct {
	ID          string                 `json:"id"`
	Email       string                 `json:"email"`
	FirstName   string                 `json:"firstName"`
	LastName    string                 `json:"lastName"`
	MiddleName  *string                `json:"middleName"`
	Role        *adminSessionRole      `json:"role"`
	Permissions []domain.PermissionKey `json:"permissions"`
	Scope       adminSessionScope      `json:"scope"`

	HasOpenComplianceIssues *bool `json:"hasOpenComplianceIssues,omitempty"`
	HasOpenAppealIssues     *bool `json:"hasOpenAppealIssues,omitempty"`
	HasFlaggedProfiles      *bool `json:"hasFlaggedProfiles,omitempty"`
	HasFlaggedMeals         *bool `json:"hasFlaggedMeals,omitempty"`
}

// GET /api/admin/v1/auth/session (admin.session.controller.ts).
func (h *Handlers) Admin(w http.ResponseWriter, r *http.Request) error {
	a, _ := domain.ActorFrom(r.Context())
	ad := a.Admin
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
		s.Permissions = []domain.PermissionKey{}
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
		if p.Has(domain.PermMerchantsComplianceRead) {
			if s.HasOpenComplianceIssues, err = flag(h.Sessions.MerchantNav.HasOpenComplianceIssues(ctx, countries)); err != nil {
				return err
			}
		}
		if p.Has(domain.PermMerchantsAppealsRead) {
			if s.HasOpenAppealIssues, err = flag(h.Sessions.MerchantNav.HasOpenAppealIssues(ctx, countries)); err != nil {
				return err
			}
		}
		if p.Has(domain.PermMerchantsProfilesModerate) {
			if s.HasFlaggedProfiles, err = flag(h.Sessions.MerchantNav.HasFlaggedProfiles(ctx, countries)); err != nil {
				return err
			}
		}
		if p.Has(domain.PermMerchantsMealsModerate) && ad.Scope.Tier() != domain.TierCity {
			if s.HasFlaggedMeals, err = flag(h.Sessions.MealNav.HasFlaggedMeals(ctx, countries)); err != nil {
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

// ─── Merchant ────────────────────────────────────────────────────────────────

type merchantSessionUser struct {
	ID        string      `json:"id"`
	Email     string      `json:"email"`
	IsActive  bool        `json:"isActive"`
	IsBanned  bool        `json:"isBanned"`
	BanReason *string     `json:"banReason"`
	BannedAt  *httpx.Time `json:"bannedAt"`
}

// merchantSession is MerchantSessionData (merchant.session.service.ts).
type merchantSession struct {
	State           string              `json:"state"`
	MerchantUser    merchantSessionUser `json:"merchantUser"`
	Application     any                 `json:"application"`
	MerchantAccount any                 `json:"merchantAccount"`
	GoLiveStatus    any                 `json:"goLiveStatus"`
}

// GET /api/merchant/v1/auth/session (merchant.session.controller.ts). A
// banned merchant still gets its session: it must be able to see that it is
// banned.
func (h *Handlers) Merchant(w http.ResponseWriter, r *http.Request) error {
	a, _ := domain.ActorFrom(r.Context())
	mi := a.Merchant
	s := merchantSession{
		MerchantUser: merchantSessionUser{
			ID: a.ID, Email: a.Email, IsActive: true, IsBanned: mi.Banned,
			BanReason: mi.BanReason,
		},
	}
	if mi.BannedAt != nil {
		t := httpx.Time(*mi.BannedAt)
		s.MerchantUser.BannedAt = &t
	}
	if mi.Banned {
		s.State = "BANNED"
	} else {
		lc, err := h.Sessions.Merchant.MerchantLifecycle(r.Context(), a.ID)
		if err != nil {
			return err
		}
		s.State, s.Application, s.MerchantAccount, s.GoLiveStatus = lc.State, lc.Application, lc.Account, lc.GoLiveStatus
	}
	return httpx.Success(w, http.StatusOK, "Session fetched", s)
}

// ─── Customer ────────────────────────────────────────────────────────────────

// GET /api/customer/v1/auth/session (customer.account.controller.ts).
func (h *Handlers) Customer(w http.ResponseWriter, r *http.Request) error {
	a, _ := domain.ActorFrom(r.Context())
	data, err := h.Sessions.Customer.CustomerSession(r.Context(), a.ID)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Session fetched", data)
}
