package iam

import (
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/provision"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/webhook"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin/identity"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// IAM's realm wiring: everything here names a realm, nothing in internal/core
// does. A realm is its package under internal/realms, its CLERK_<REALM>_*
// configuration, its entry in realmDefs and its line in pgDirectory (plus its
// public aliases in contract.go).

// realmDef is everything IAM wires for one realm.
type realmDef struct {
	audience auth.Audience
	// resolver builds the realm's principal resolution. firstRequest is nil
	// unless the realm has principals and its secret key is set.
	resolver func(d Deps, firstRequest *core.FirstRequest) core.Resolver
	// session is the realm's GET …/auth/session handler and its policy.
	session func(c SessionContributors) (path string, policy auth.Policy, h httpx.HandlerFunc)
	// principals are the realm's IAM-owned writes; nil when IAM does not
	// create the realm's principals (admin: invited by an admin, not
	// provisioned from Clerk).
	principals func(d Deps) provision.Principals
	// processor applies the realm's webhook events when the core's
	// provisioner does not (admin, 8F-2d).
	processor func(w *identity.Writes) webhook.Processor
	// webhookPath is the realm's Clerk webhook endpoint, served by Go when
	// principals or processor is set; "" while it is not Go's.
	webhookPath string
	// webhookAliases are the realm's old webhook paths, served for one
	// release after a rename and logged at warn on every hit (§2.10).
	webhookAliases []string
	// forgetful: what Clerk sent is not kept in the inbox (webhook.Handler.Forgetful).
	forgetful bool
}

// realmDefs are the realms IAM resolves, in startup-log order. A realm not
// listed (courier) stays auth.DenyAll even when configured.
var realmDefs = []realmDef{
	{
		audience: auth.Admin,
		resolver: func(d Deps, _ *core.FirstRequest) core.Resolver {
			r := admin.NewResolver(d.Directory)
			if d.AdminLastSeen {
				r = r.WithLastSeen(d.DB)
			}
			return r
		},
		session: func(c SessionContributors) (string, auth.Policy, httpx.HandlerFunc) {
			h := &admin.Session{MerchantNav: c.MerchantNav, MealNav: c.MealNav, Markets: c.Markets}
			return "/api/admin/v1/auth/session", admin.SelfScoped("the admin's own session"), h.Serve
		},
		// 8F-2d: served, but the gateway sends /webhooks/clerk/admin to
		// Express until the 8F-2 cutover.
		processor:   func(w *identity.Writes) webhook.Processor { return &identity.Webhook{W: w} },
		webhookPath: "/webhooks/clerk/admin",
	},
	{
		audience: auth.Merchant,
		resolver: func(d Deps, fr *core.FirstRequest) core.Resolver {
			return merchant.NewResolver(d.Directory, d.Tenants, fr)
		},
		session: func(c SessionContributors) (string, auth.Policy, httpx.HandlerFunc) {
			h := &merchant.Session{Sessions: c.Merchant}
			return "/api/merchant/v1/auth/session", auth.Required, h.Serve
		},
		principals:     func(Deps) provision.Principals { return merchant.Principals{} },
		webhookPath:    merchant.WebhookPath,
		webhookAliases: merchant.WebhookAliases,
	},
	{
		audience: auth.Customer,
		resolver: func(d Deps, fr *core.FirstRequest) core.Resolver {
			return customer.NewResolver(d.Directory, fr, d.SupportEmail)
		},
		session: func(c SessionContributors) (string, auth.Policy, httpx.HandlerFunc) {
			h := &customer.Session{Sessions: c.Customer}
			return "/api/customer/v1/auth/session", auth.Required, h.Serve
		},
		principals: func(d Deps) provision.Principals {
			return customer.Principals{Admission: d.CustomerAdmission, Closure: d.CustomerClosure}
		},
		webhookPath: customer.WebhookPath,
		forgetful:   true,
	},
}

// adminRoute is one admin identity-management route (8F), with the policy the
// Express backend's router gives it (admin.user.routes.ts).
type adminRoute struct {
	pattern string
	policy  auth.Policy
	h       httpx.HandlerFunc
}

// adminIdentityRoutes are the 8F-1 reads (8F plan §1.1 R1-R8), which the
// ERP's Identity pages reach through the gateway's GET-only rule, and the
// 8F-2 writes built so far (8F-2a: W1, W5-W8, W13; 8F-2b: W3, W4; 8F-2c: W2, W9-W12; 8F-2d: A1-A3), each with its Express
// route's permission. The writes are unrouted until the 8F-2 cutover: the
// gateway sends every non-GET under /users to Express.
func adminIdentityRoutes(wr *identity.Writes, caseload ReviewerCaseload) []adminRoute {
	h := &identity.Reads{DB: wr.DB}
	rv := &identity.Reviewers{Writes: wr, Caseload: caseload}
	reviewers := admin.AnyPermission(admin.PermMerchantsReviewersManageAvailability)
	perm := func(k admin.PermissionKey) auth.Policy { return admin.AnyPermission(k) }
	read := admin.AnyPermission(admin.PermAdminUsersProfilesRead)
	assign := admin.AnyPermission(admin.PermAdminUsersPermissionsManage, admin.PermAdminUsersPermissionsRecover)
	const base = "GET /api/admin/v1/users"
	return []adminRoute{
		{base + "/meta/roles", read, h.Roles},
		{base + "/meta/roles/{roleId}/pool", read, h.RolePool},
		{base + "/delegable", assign, h.Delegable},
		{base + "/permission-setup", assign, h.Setups},
		{base + "/permission-setup/summary", assign, h.SetupSummary},
		{base + "/{id}/permission-options", assign, h.PermissionOptions},
		{base, read, h.List},
		{base + "/{$}", read, h.List}, // Express routes are not strict: "/users/" is the list
		{base + "/{id}", read, h.Detail},

		// 8F-2a: provisioning and assignment.
		{"POST /api/admin/v1/users", perm(admin.PermAdminUsersAccountsCreate), wr.Create},
		{"POST /api/admin/v1/users/{$}", perm(admin.PermAdminUsersAccountsCreate), wr.Create},
		{"PATCH /api/admin/v1/users/{id}/role", perm(admin.PermAdminUsersRolesAssign), wr.UpdateRole},
		{"PATCH /api/admin/v1/users/{id}/scopes", perm(admin.PermAdminUsersRolesAssign), wr.UpdateScopes},
		{"PUT /api/admin/v1/users/{id}/assignment", perm(admin.PermAdminUsersRolesAssign), wr.UpdateAssignment},
		{"PATCH /api/admin/v1/users/{id}/profile", perm(admin.PermAdminUsersProfilesUpdate), wr.UpdateProfile},
		{"PATCH /api/admin/v1/users/{id}/availability", perm(admin.PermAdminUsersAccountsManageAvailability), wr.SetAvailability},

		// 8F-2b: grants (the route decides the mode).
		{"PUT /api/admin/v1/users/{id}/permissions", perm(admin.PermAdminUsersPermissionsManage), wr.UpdatePermissions(identity.ModeDelegation)},
		{"PUT /api/admin/v1/users/{id}/permissions/recovery", perm(admin.PermAdminUsersPermissionsRecover), wr.UpdatePermissions(identity.ModeRecovery)},

		// 8F-2c: the lifecycle writes with Clerk.
		{"POST /api/admin/v1/users/{id}/invite", perm(admin.PermAdminUsersInvitationsSend), wr.Invite},
		{"POST /api/admin/v1/users/{id}/suspend", perm(admin.PermAdminUsersAccountsSuspend), wr.Suspend},
		{"POST /api/admin/v1/users/{id}/reinstate", perm(admin.PermAdminUsersAccountsReinstate), wr.Reinstate},
		{"POST /api/admin/v1/users/{id}/reactivate", perm(admin.PermAdminUsersAccountsReinstate), wr.Reactivate},
		{"POST /api/admin/v1/users/{id}/deactivate", perm(admin.PermAdminUsersAccountsDeactivate), wr.Deactivate},

		// 8F-2d: reviewer availability (A1-A3), unrouted like the writes.
		{"PATCH /api/admin/v1/merchant-reviewers/me/availability", admin.SelfScoped("the admin's own review availability"), wr.OwnAvailability},
		{"GET /api/admin/v1/merchant-reviewers/unavailable", reviewers, rv.Unavailable},
		{"PATCH /api/admin/v1/merchant-reviewers/{adminUserId}/availability", reviewers, wr.ReviewerAvailability},
	}
}

// webhookAliases maps every old webhook path to its realm.
var webhookAliases = func() map[string]auth.Audience {
	out := map[string]auth.Audience{}
	for _, d := range webhookRealms() {
		for _, old := range d.webhookAliases {
			out[old] = d.audience
		}
	}
	return out
}()

// webhookRealms are the realms whose Clerk webhook Go serves, in realmDefs order.
func webhookRealms() []realmDef {
	var out []realmDef
	for _, d := range realmDefs {
		if (d.principals != nil || d.processor != nil) && d.webhookPath != "" {
			out = append(out, d)
		}
	}
	return out
}

// WebhookPaths are the Clerk webhook endpoints Go serves (ADR-0002 §2.10).
// The gateway sends the admin realm's to Express until the 8F-2 cutover.
var WebhookPaths = func() map[auth.Audience]string {
	out := map[auth.Audience]string{}
	for _, d := range webhookRealms() {
		out[d.audience] = d.webhookPath
	}
	return out
}()

// NewPostgresDirectory is the Directory internal/app gives New: principals
// read from Postgres with the Express backend's statements, each realm's by
// its own package.
func NewPostgresDirectory(db store.DB) Directory {
	return pgDirectory{admin.NewDirectory(db), merchant.NewDirectory(db), customer.NewDirectory(db)}
}

// The realms' directories, embedded under distinct names.
type (
	adminDirectory    = admin.Directory
	merchantDirectory = merchant.Directory
	customerDirectory = customer.Directory
)

type pgDirectory struct {
	adminDirectory
	merchantDirectory
	customerDirectory
}

// registerOutboxHandlers registers each realm's outbox topics: the admin
// realm's Clerk revocations (recon 05 PR B) and the customer realm's deletions.
func registerOutboxHandlers(o *outbox.Outbox, adminWrites *identity.Writes, customerClerk *clerkapi.Client) {
	identity.RegisterRevocation(o, adminWrites.Clerk)
	customer.RegisterRemoval(o, customerClerk)
}

// CustomerRefusal is what a customer whose account has this status is told; nil when
// they may go on. For a write that checks again once it holds the account.
func CustomerRefusal(status, supportEmail string) error {
	return customer.Refusal(status, supportEmail)
}
