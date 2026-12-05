package app

import (
	"strings"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/meals"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// modules holds every module the process builds, wired to each other.
type modules struct {
	iam       *iam.Module
	merchant  *merchant.Module
	meals     *meals.Module
	geography *geography.Module
	customer  *customer.Module
}

// newModules builds the modules. It touches no database (connections are
// used lazily), so the route tests can call it with zero Deps.
func newModules(d Deps) modules {
	m := modules{
		merchant:  merchant.New(d.DB),
		meals:     meals.New(d.DB),
		geography: geography.New(d.DB),
	}
	m.customer = customer.New(d.DB, m.geography)
	// IAM declares what it needs (TenantResolver, the session contributors);
	// the owning modules answer it.
	m.iam = iam.New(d.Config.Clerk, iam.Deps{
		Directory:   iam.NewPostgresDirectory(d.DB),
		DB:          d.DB,
		ClerkAPIURL: clerkBackendURL(d.Config.ClerkAPIURL),
		// The admin lifecycle writes (8F-2c) send Clerk invitations.
		AdminInviteRedirectURL: d.Config.ClerkAdminInviteRedirectURL,
		Tenants:                m.merchant,
		Caseload:               m.merchant,
		// Off until the 8F-2 cutover (Express writes lastSeenAt until then).
		AdminLastSeen: d.Config.AdminLastSeen,
		Log:           d.Log,
		Sessions: iam.SessionContributors{
			MerchantNav: m.merchant,
			MealNav:     m.meals,
			Merchant:    m.merchant,
			Customer:    m.customer,
		},
	})
	return m
}

// enabled is THE list of modules the process runs, in mount order.
// A module is enabled by adding it here and nowhere else.
func (m modules) enabled() []Module {
	return []Module{m.iam, m.merchant, m.meals, m.geography, m.customer}
}

// authenticators returns one Authenticator per audience (one Clerk instance
// each): IAM's for every configured realm, auth.DenyAll for the rest
// (Required routes answer 401, Public routes work).
func (m modules) authenticators() map[auth.Audience]auth.Authenticator {
	out := map[auth.Audience]auth.Authenticator{}
	for _, a := range auth.Audiences {
		out[a] = auth.DenyAll{}
	}
	for a, authn := range m.iam.Authenticators() {
		out[a] = authn
	}
	return out
}

// clerkBackendURL turns CLERK_API_URL, which means what it means to the
// Express backend's SDK (the host, without the API version), into the
// versioned base the Go client takes. Empty stays empty (the real Clerk).
func clerkBackendURL(apiURL string) string {
	if apiURL == "" {
		return ""
	}
	return strings.TrimRight(apiURL, "/") + "/v1"
}
