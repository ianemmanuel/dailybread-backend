package iam

import (
	"context"
	"errors"
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// ErrEmailVerificationUnavailable: the merchant realm has no Backend API
// key, so an email's verification cannot be confirmed (503).
var ErrEmailVerificationUnavailable = httpx.NewError(http.StatusServiceUnavailable, "EMAIL_VERIFICATION_UNAVAILABLE",
	"We can't confirm your email address right now. Please try again shortly.")

// VerifiedMerchantEmail is a merchant principal's primary email as Clerk
// holds it, lower-cased, and whether Clerk has verified it (Merchant
// Management PLAN 1.5: an invitation is accepted only by the person whose
// verified email it was sent to). Clerk establishes identity; IAM is the
// only module that asks it.
func (m *Module) VerifiedMerchantEmail(ctx context.Context, merchantUserID string) (email string, verified bool, err error) {
	if m.merchantClerk == nil || m.merchantClerk.SecretKey == "" {
		return "", false, ErrEmailVerificationUnavailable
	}
	var extID string
	err = m.db.QueryRow(ctx, `SELECT "externalAuthId" FROM "MerchantUser" WHERE "id" = $1 AND NOT "isDeleted"`, merchantUserID).Scan(&extID)
	if err != nil {
		return "", false, err
	}
	u, err := m.merchantClerk.GetUser(ctx, extID)
	if err != nil {
		return "", false, err
	}
	if u == nil {
		return "", false, errors.New("iam: merchant user not found in Clerk")
	}
	return u.PrimaryEmail(), u.PrimaryEmailVerified(), nil
}
