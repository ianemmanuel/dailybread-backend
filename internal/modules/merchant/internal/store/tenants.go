// Package store is Merchant Management's tenancy read: which merchants a
// merchant principal may act for (iam.TenantResolver).
package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
)

// DB is what the module reads through: a pool, a connection or a transaction.
type DB = sqlc.DBTX

// Tenants implements iam.TenantResolver.
type Tenants struct{ q *sqlc.Queries }

// NewTenants reads through db.
func NewTenants(db DB) *Tenants { return &Tenants{q: sqlc.New(db)} }

// MerchantsFor: today a merchant principal owns at most one non-deleted
// MerchantAccount (MerchantAccount.userId is unique), as its owner, over all
// its outlets. The answer is a list so that memberships change this function
// and nothing that calls it.
func (t *Tenants) MerchantsFor(ctx context.Context, merchantUserID string) ([]iam.MerchantAccess, error) {
	ids, err := t.q.MerchantAccountsOwnedBy(ctx, pgtype.Text{String: merchantUserID, Valid: true})
	if err != nil {
		return nil, err
	}
	out := make([]iam.MerchantAccess, 0, len(ids))
	for _, id := range ids {
		out = append(out, iam.MerchantAccess{
			MerchantID: id,
			Role:       iam.RoleOwner,
			Outlets:    iam.OutletScope{All: true},
		})
	}
	return out, nil
}
