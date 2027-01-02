// Package customer is IAM's customer realm: a storefront user's principal
// (ConsumerAccount), its session, and the writes the Clerk webhook and
// first-request provisioning make to its IAM-owned columns. A customer has no
// authority beyond being itself (core.Actor.Authority is nil).
//
// It imports IAM's core only, never another realm (TestRealmIsolation).
package customer

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// WebhookPath is the customer Clerk instance's webhook endpoint (ADR-0002 §2.10).
const WebhookPath = "/webhooks/clerk/customer"

// Directory is where the customer realm reads its principals, by Clerk user
// id. A missing principal is (nil, nil).
type Directory interface {
	Customer(ctx context.Context, externalAuthID string) (*Record, error)
}

// Record is a customer principal: only its identity and status.
type Record struct {
	ID      string
	Email   string
	Status  string // ConsumerStatus: ACTIVE | SUSPENDED | DELETED
	Deleted bool   // deletedAt is set
}

// Refusals, with the Express backend's exact status, code and message (recon
// §A): the storefront branches on the codes.
var (
	ErrPending = httpx.NewError(http.StatusServiceUnavailable, "CUSTOMER_ACCOUNT_PENDING", "Your account is still being set up. Try again in a moment.")
	ErrDeleted = httpx.NewError(http.StatusForbidden, "CUSTOMER_DELETED", "This account no longer exists.")
)

// ErrSuspended is what a suspended customer is told: that they are, and who to
// ask. Never why: the reason is the platform's own, so nothing here may take it.
func ErrSuspended(supportEmail string) error {
	who := supportEmail
	if who == "" {
		who = "DailyBread support"
	}
	return httpx.NewError(http.StatusForbidden, "CUSTOMER_SUSPENDED", "Your DailyBread account is suspended. If you think this is a mistake, contact "+who+".")
}

// RecentMinutes is how recently a customer must have proved who they are to Clerk for
// what cannot be undone. Clerk's own window for a sensitive action.
const RecentMinutes = 10

// ErrReauthenticate: they are signed in, but it is too long since they proved it.
var ErrReauthenticate = httpx.NewError(http.StatusForbidden, "REAUTHENTICATION_REQUIRED", "Confirm that it is you, then try again.")

// Recent refuses an actor whose last first factor is not recent, or not known.
func Recent(a *core.Actor) error {
	if a == nil || a.SignedInMinutesAgo == nil || *a.SignedInMinutesAgo < 0 || *a.SignedInMinutesAgo >= RecentMinutes {
		return ErrReauthenticate
	}
	return nil
}

// Refusal is what a customer whose account has this status is told; nil when they may
// go on.
func Refusal(status, supportEmail string) error {
	switch status {
	case "ACTIVE":
		return nil
	case "SUSPENDED":
		return ErrSuspended(supportEmail)
	}
	return ErrDeleted
}

// Resolver is the customer realm's core.Resolver.
type Resolver struct {
	dir          Directory
	firstRequest *core.FirstRequest // nil: no first-request provisioning
	supportEmail string
}

// NewResolver resolves customers from dir and provisions a missing one
// through firstRequest (nil: off).
func NewResolver(dir Directory, firstRequest *core.FirstRequest, supportEmail string) *Resolver {
	return &Resolver{dir: dir, firstRequest: firstRequest, supportEmail: supportEmail}
}

// Resolve loads the customer, refusing a deleted or suspended one with the
// Express backend's code.
func (r *Resolver) Resolve(ctx context.Context, extID string) (*core.Actor, error) {
	rec, err := r.dir.Customer(ctx, extID)
	if err != nil {
		return nil, err
	}
	if rec == nil && r.firstRequest.Try(ctx, extID) {
		if rec, err = r.dir.Customer(ctx, extID); err != nil {
			return nil, err
		}
	}
	if rec == nil {
		logger.FromContext(ctx).Warn("No consumer account for a verified customer token", slog.String("externalAuthId", extID))
		return nil, ErrPending
	}
	if rec.Deleted {
		return nil, ErrDeleted
	}
	if err := Refusal(rec.Status, r.supportEmail); err != nil {
		logger.FromContext(ctx).Warn("Blocked request: customer "+rec.Status, slog.String("consumerId", rec.ID))
		return nil, err
	}
	return &core.Actor{ID: rec.ID, Email: rec.Email}, nil
}

// Sessions answers the whole customer session payload: the account's
// profile, its address book and its markets are all Customer-module data.
type Sessions interface {
	CustomerSession(ctx context.Context, customerID string) (any, error)
}

// Session serves GET /api/customer/v1/auth/session (customer.account.controller.ts).
type Session struct{ Sessions Sessions }

// Serve answers the session from the Customer module.
func (h *Session) Serve(w http.ResponseWriter, r *http.Request) error {
	a, _ := core.ActorFrom(r.Context())
	data, err := h.Sessions.CustomerSession(r.Context(), a.ID)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Session fetched", data)
}
