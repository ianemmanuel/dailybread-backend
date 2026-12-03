package app

import "github.com/ianemmanuel/dailybread-backend/internal/platform/auth"

// enabledModules is THE list of modules the process runs, in mount order.
// A module is enabled by adding it here and nowhere else.
func enabledModules(d Deps) []Module {
	_ = d
	return []Module{
		// iam.New(d.DB, d.Log), // stage 8
	}
}

// authenticators returns one Authenticator per audience (one Clerk instance
// each). Until IAM provides real ones, every audience gets auth.DenyAll:
// Required routes answer 401, Public routes work.
func authenticators(d Deps) map[auth.Audience]auth.Authenticator {
	_ = d
	return map[auth.Audience]auth.Authenticator{
		auth.Admin:    auth.DenyAll{},
		auth.Merchant: auth.DenyAll{},
		auth.Customer: auth.DenyAll{},
		auth.Courier:  auth.DenyAll{},
	}
}
