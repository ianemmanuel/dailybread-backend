package merchant

import (
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The Express backend's requireMerchantState refusals (status, code and
// message), which the merchant app branches on.
var (
	ErrMissingContext = httpx.NewError(http.StatusUnauthorized, "MISSING_MERCHANT_CONTEXT", "Unauthorized")
	ErrInvalidState   = httpx.NewError(http.StatusForbidden, "INVALID_MERCHANT_STATE",
		"This action isn't available for your account's current state")
)

const tagNotBanned = "merchant:not-banned"

// NotBanned is Express's requireMerchantState(...NON_BANNED_STATES): any
// merchant principal whose login is not banned. The ban is IAM's own state
// (MerchantUser.isBanned); a route needing a later lifecycle state gates on
// it in the module that owns that state.
func NotBanned() auth.Policy {
	return auth.Gated(tagNotBanned, func(r *http.Request) error {
		a, _ := core.ActorFrom(r.Context())
		id, ok := Of(a)
		if !ok {
			return ErrMissingContext
		}
		if id.Banned {
			return ErrInvalidState
		}
		return nil
	})
}
