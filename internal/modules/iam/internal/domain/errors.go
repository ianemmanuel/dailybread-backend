package domain

import (
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Refusals, with the Express backend's exact status, code and message (recon
// §A): the frontends branch on the codes.
var (
	ErrAdminNotFound       = httpx.NewError(http.StatusUnauthorized, "ADMIN_USER_NOT_FOUND", "Unauthorized")
	ErrAdminSuspended      = httpx.NewError(http.StatusForbidden, "ACCOUNT_SUSPENDED", "This account has been suspended. Contact your administrator.")
	ErrAdminDeactivated    = httpx.NewError(http.StatusForbidden, "ACCOUNT_DEACTIVATED", "This account has been deactivated. Contact your administrator.")
	ErrAdminNotActivated   = httpx.NewError(http.StatusForbidden, "ACCOUNT_NOT_ACTIVATED", "This account has not been activated yet.")
	ErrForbidden           = httpx.NewError(http.StatusForbidden, "FORBIDDEN", "You do not have permission to perform this action")
	ErrMerchantNotFound    = httpx.NewError(http.StatusUnauthorized, "MERCHANT_USER_NOT_FOUND", "Unauthorized")
	ErrMerchantDeleted     = httpx.NewError(http.StatusForbidden, "MERCHANT_DELETED", "This account no longer exists.")
	ErrMerchantInactive    = httpx.NewError(http.StatusForbidden, "MERCHANT_INACTIVE", "This account has been deactivated.")
	ErrCustomerPending     = httpx.NewError(http.StatusServiceUnavailable, "CUSTOMER_ACCOUNT_PENDING", "Your account is still being set up. Try again in a moment.")
	ErrCustomerDeleted     = httpx.NewError(http.StatusForbidden, "CUSTOMER_DELETED", "This account no longer exists.")
	defaultSuspendedReason = "This account has been suspended."

	// New in Go (ADR-0002 §2.5): REQUIRE_MFA is on and the token has no
	// verified second factor.
	ErrMFARequired = httpx.NewError(http.StatusUnauthorized, "MFA_REQUIRED", "Multi-factor authentication is required.")
)

// ErrCustomerSuspended carries the suspension reason as its message, as Express does.
func ErrCustomerSuspended(reason string) error {
	if reason == "" {
		reason = defaultSuspendedReason
	}
	return httpx.NewError(http.StatusForbidden, "CUSTOMER_SUSPENDED", reason)
}
