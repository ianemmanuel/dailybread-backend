package iam

import (
	"context"
	"net/http"
	"strings"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin/catalog"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin/identity"
)

// The admin operator tools (8F-2e): the permission-catalog sync
// (cmd/admincatalog) and the super-admin bootstrap (cmd/superadmin). Wiring
// only; the work is in realms/admin/catalog and realms/admin/identity.

type (
	// CatalogDB is a pool the catalog sync opens its transaction on.
	CatalogDB = catalog.DB
	// CatalogOptions choose a dry run or an apply.
	CatalogOptions = catalog.Options
	// CatalogReport is what a sync did or would do.
	CatalogReport = catalog.Report
	// SuperAdmins is the super-admin bootstrap.
	SuperAdmins = identity.SuperAdmins
	// SuperAdminCandidate is an existing account for the bootstrap's email.
	SuperAdminCandidate = identity.Candidate
	// SuperAdminClerkFailure is a failed invitation.
	SuperAdminClerkFailure = identity.ClerkFailure
	// SuperAdminDB is a pool the bootstrap reads, writes and opens transactions on.
	SuperAdminDB = store.TxDB
	// AdminLockResult is what an emergency lock or unlock did.
	AdminLockResult = identity.LockResult
)

// Errors of the operator tools.
var (
	ErrCatalogRemovalsNeedConfirm = catalog.ErrRemovalsNeedConfirm
	ErrNoSuperAdminRole           = identity.ErrNoSuperAdminRole
	ErrSuperAdminPoolEmpty        = identity.ErrEmptyPool
	ErrNoSuchAdmin                = identity.ErrNoSuchAdmin
	ErrLockDeactivated            = identity.ErrLockDeactivated
	ErrUnlockNotSuspended         = identity.ErrUnlockNotSuspended
)

// SyncAdminCatalog makes the database's permission catalog equal the code's.
func SyncAdminCatalog(ctx context.Context, db CatalogDB, o CatalogOptions) (CatalogReport, error) {
	return catalog.Sync(ctx, db, o)
}

// NewSuperAdmins builds the bootstrap. clerkAPIURL is CLERK_API_URL's host
// ("" = the real Clerk); the client adds /v1, as the app does.
func NewSuperAdmins(db SuperAdminDB, clerkAPIURL, secretKey, inviteURL string, hc *http.Client) *SuperAdmins {
	return &identity.SuperAdmins{DB: db, InviteURL: inviteURL,
		Clerk: &clerkapi.Client{BaseURL: ClerkBackendURL(clerkAPIURL), SecretKey: secretKey, HTTP: hc}}
}

// ClerkBackendURL is the Backend API base for CLERK_API_URL, which names the
// host as the Express SDK reads it (8F-2c): "" keeps the real Clerk; else /v1
// is added.
func ClerkBackendURL(apiURL string) string {
	if apiURL == "" {
		return ""
	}
	return strings.TrimRight(apiURL, "/") + "/v1"
}

// NormalizeAdminEmail is the app's email normalisation (trim, lower case).
func NormalizeAdminEmail(s string) string { return identity.NormalizeEmail(s) }

// SuperAdminResendAllowed reports whether the bootstrap may re-invite an
// account in this status (pending, invited).
func SuperAdminResendAllowed(status string) bool { return identity.ResendAllowed(status) }
