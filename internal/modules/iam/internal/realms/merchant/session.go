package merchant

import (
	"context"
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The merchant session (Go ADR-0002 §3.1, slice 8D), byte-equal to the
// Express backend's (cmd/sessiondiff). IAM answers the principal; the
// Merchant module answers its lifecycle.

// Lifecycle is Merchant Management's part of the merchant session.
// Application, Account and GoLiveStatus are the module's own JSON shapes; nil
// is JSON null.
type Lifecycle struct {
	State        string
	Application  any
	Account      any
	GoLiveStatus any
	// Membership is the principal's role, permissions and outlet scope in
	// the merchant it acts for (Merchant Management PLAN 1.2); nil = none.
	Membership any
}

// Sessions answers the lifecycle of a merchant principal that is not banned
// (a banned one is answered by IAM without loading anything, as Express's
// loadMerchantContext does).
type Sessions interface {
	MerchantLifecycle(ctx context.Context, merchantUserID string) (Lifecycle, error)
}

// Session serves GET /api/merchant/v1/auth/session.
type Session struct{ Sessions Sessions }

type sessionUser struct {
	ID        string      `json:"id"`
	Email     string      `json:"email"`
	IsActive  bool        `json:"isActive"`
	IsBanned  bool        `json:"isBanned"`
	BanReason *string     `json:"banReason"`
	BannedAt  *httpx.Time `json:"bannedAt"`
}

// session is MerchantSessionData (merchant.session.service.ts).
type session struct {
	State           string      `json:"state"`
	MerchantUser    sessionUser `json:"merchantUser"`
	Application     any         `json:"application"`
	MerchantAccount any         `json:"merchantAccount"`
	GoLiveStatus    any         `json:"goLiveStatus"`
	// Membership is additive to the Express shape (Merchant Management PLAN 1.2).
	Membership any `json:"membership"`
}

// Serve is merchant.session.controller.ts. A banned merchant still gets its
// session: it must be able to see that it is banned.
func (h *Session) Serve(w http.ResponseWriter, r *http.Request) error {
	a, _ := core.ActorFrom(r.Context())
	mi, _ := Of(a)
	s := session{
		MerchantUser: sessionUser{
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
		lc, err := h.Sessions.MerchantLifecycle(r.Context(), a.ID)
		if err != nil {
			return err
		}
		s.State, s.Application, s.MerchantAccount, s.GoLiveStatus = lc.State, lc.Application, lc.Account, lc.GoLiveStatus
		s.Membership = lc.Membership
	}
	return httpx.Success(w, http.StatusOK, "Session fetched", s)
}
