package access

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Refusals. INVALID_MERCHANT_STATE is the Express backend's
// requireMerchantState code, which the merchant app already branches on.
var (
	ErrMerchantState = httpx.NewError(http.StatusForbidden, "INVALID_MERCHANT_STATE",
		"This action isn't available for your account's current state")
	ErrForbidden      = httpx.NewError(http.StatusForbidden, "MERCHANT_PERMISSION_DENIED", "Your role does not allow this action.")
	ErrOutletNotFound = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Outlet not found")
)

// StatusReader reads a merchant's lifecycle status ("" when it does not
// exist or is deleted).
type StatusReader interface {
	MerchantStatus(ctx context.Context, merchantID string) (string, error)
}

// StoreStatus reads the status the gate applies from the store: a timed
// suspension that has ended is over even before the expiry job records it.
type StoreStatus struct {
	Store *store.Store
	Now   func() time.Time
}

// MerchantStatus implements StatusReader.
func (s StoreStatus) MerchantStatus(ctx context.Context, merchantID string) (string, error) {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	return s.Store.Q.EffectiveMerchantStatus(ctx, sqlc.EffectiveMerchantStatusParams{MerchantID: merchantID, Now: store.TS(now)})
}

// Caller is the member a gated request acts as.
type Caller struct {
	MerchantUserID string
	MerchantID     string
	Role           Role
	Outlets        iam.OutletScope
}

// Can reports whether the caller holds p.
func (c Caller) Can(p Permission) bool { return Has(c.Role, p) }

// CoversOutlet reports whether the caller's scope includes the outlet.
func (c Caller) CoversOutlet(id string) bool { return c.Outlets.Covers(id) }

// CoversEveryOutlet reports whether the caller may make a change that reaches
// every outlet at once (Gate.EveryOutlet).
func (c Caller) CoversEveryOutlet() bool { return c.Outlets.All && c.Role != Staff }

// From is the caller of a request a Gate policy admitted (it re-reads the
// resolved actor; no database access).
func From(r *http.Request) Caller {
	c, _ := caller(r)
	return c
}

// SuspendedOnlyByCompliance implements ComplianceHold.
func (s StoreStatus) SuspendedOnlyByCompliance(ctx context.Context, merchantID string) (bool, error) {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	return s.Store.Q.SuspendedOnlyByCompliance(ctx, sqlc.SuspendedOnlyByComplianceParams{MerchantID: merchantID, Now: store.TS(now)})
}

// ComplianceHold answers whether Compliance, and nobody else, suspended a
// merchant.
type ComplianceHold interface {
	SuspendedOnlyByCompliance(ctx context.Context, merchantID string) (bool, error)
}

// Gate builds the merchant routes' policies.
type Gate struct {
	Merchants StatusReader
	// Holds is asked by Documents only.
	Holds ComplianceHold
}

// Permission is a merchant route's policy (PLAN 1.2):
//   - a merchant principal that IAM has not banned;
//   - acting for one merchant, chosen by the server from its membership
//     (404 MERCHANT_NOT_FOUND with none);
//   - that merchant is ACTIVE: a suspended or banned merchant reaches only
//     its session (403 INVALID_MERCHANT_STATE);
//   - the member's role holds p (403 MERCHANT_PERMISSION_DENIED).
func (g Gate) Permission(p Permission) auth.Policy {
	return g.policy("merchant-permission:"+string(p), p, "", false)
}

// OutletPermission is Permission on a route naming an outlet in the path
// value pathKey: an outlet outside the member's scope is 404, as if it did
// not exist (out-of-scope ids are never 403).
func (g Gate) OutletPermission(p Permission, pathKey string) auth.Policy {
	return g.policy("merchant-permission:"+string(p)+":outlet", p, pathKey, false)
}

// EveryOutlet is Permission for a change that reaches every outlet at once: the
// member must cover them all, and STAFF never do, whatever their scope (their
// permissions are for one outlet at a time).
func (g Gate) EveryOutlet(p Permission) auth.Policy {
	return auth.Gated("merchant-permission:"+string(p)+":every-outlet", func(r *http.Request) error {
		if err := g.admit(r, p, "", false); err != nil {
			return err
		}
		if !From(r).CoversEveryOutlet() {
			return ErrForbidden
		}
		return nil
	})
}

// Documents is Permission (OutletPermission with a pathKey) for the documents
// and inspections pages: it also admits a merchant that Compliance alone
// suspended, because sending the missing document is how it gets back. One the
// platform suspended, or a banned one, is refused as everywhere.
func (g Gate) Documents(p Permission, pathKey string) auth.Policy {
	tag := "merchant-permission:" + string(p)
	if pathKey != "" {
		tag += ":outlet"
	}
	return g.policy(tag+":compliance-suspended", p, pathKey, true)
}

// Member is a policy for routes any member may use whatever the merchant's
// state (leaving a merchant, its team view): a principal acting for a
// merchant, with no permission or state check.
func (g Gate) Member() auth.Policy {
	return auth.Gated("merchant-member", func(r *http.Request) error {
		_, err := caller(r)
		return err
	})
}

func (g Gate) policy(tag string, p Permission, pathKey string, documents bool) auth.Policy {
	return auth.Gated(tag, func(r *http.Request) error { return g.admit(r, p, pathKey, documents) })
}

func (g Gate) admit(r *http.Request, p Permission, pathKey string, documents bool) error {
	c, err := caller(r)
	if err != nil {
		return err
	}
	status, err := g.Merchants.MerchantStatus(r.Context(), c.MerchantID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && status == "") {
		return iam.ErrMerchantNotFound
	}
	if err != nil {
		return err
	}
	if status != "ACTIVE" {
		open := false
		if documents && status == "SUSPENDED" && g.Holds != nil {
			if open, err = g.Holds.SuspendedOnlyByCompliance(r.Context(), c.MerchantID); err != nil {
				return err
			}
		}
		if !open {
			return ErrMerchantState
		}
	}
	if !c.Can(p) {
		return ErrForbidden
	}
	if pathKey != "" && !c.CoversOutlet(strings.TrimSpace(r.PathValue(pathKey))) {
		return ErrOutletNotFound
	}
	return nil
}

func caller(r *http.Request) (Caller, error) {
	a, ok := iam.ActorFrom(r.Context())
	if !ok {
		return Caller{}, iam.ErrMissingMerchantContext
	}
	id, ok := iam.MerchantIdentityOf(a)
	if !ok {
		return Caller{}, iam.ErrMissingMerchantContext
	}
	if id.Banned {
		return Caller{}, ErrMerchantState
	}
	acting, err := iam.ActingMerchant(r)
	if err != nil {
		return Caller{}, err
	}
	return Caller{MerchantUserID: a.ID, MerchantID: acting.MerchantID, Role: acting.Role, Outlets: acting.Outlets}, nil
}
