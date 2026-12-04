package app

import (
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// modules holds every module the process builds, wired to each other.
type modules struct {
	iam      *iam.Module
	merchant *merchant.Module
}

// newModules builds the modules. It touches no database (connections are
// used lazily), so the route tests can call it with zero Deps.
func newModules(d Deps) modules {
	m := merchant.New(d.DB)
	return modules{
		merchant: m,
		iam: iam.New(d.Config.Clerk, iam.Deps{
			Directory: iam.NewPostgresDirectory(d.DB),
			Tenants:   m, // IAM declares TenantResolver; Merchant Management answers it
			Log:       d.Log,
		}),
	}
}

// enabled is THE list of modules the process runs, in mount order.
// A module is enabled by adding it here and nowhere else.
func (m modules) enabled() []Module {
	return []Module{m.iam, m.merchant}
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
