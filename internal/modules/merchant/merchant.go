// Package merchant is Merchant Management (ADR-0005). In 8C it is a skeleton:
// it answers IAM's TenantResolver ("which merchants may this principal act
// for") from the tables it will own. Merchant memberships are designed later,
// behind that answer (Go ADR-0002 §2.6).
package merchant

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Module is Merchant Management as the app sees it.
type Module struct{ q *sqlc.Queries }

// New returns the module over db (a pool, or a transaction in tests).
func New(db sqlc.DBTX) *Module { return &Module{q: sqlc.New(db)} }

// Name implements app.Module.
func (*Module) Name() string { return "merchant" }

// RegisterRoutes implements app.Module. No routes yet.
func (*Module) RegisterRoutes(httpx.Routes) {}

// MerchantsFor implements iam.TenantResolver. Today a merchant principal owns
// at most one non-deleted MerchantAccount (MerchantAccount.userId is unique),
// as its owner, over all its outlets. The answer is a list so that
// memberships change this function and nothing that calls it.
func (m *Module) MerchantsFor(ctx context.Context, merchantUserID string) ([]iam.MerchantAccess, error) {
	ids, err := m.q.MerchantAccountsOwnedBy(ctx, pgtype.Text{String: merchantUserID, Valid: true})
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

var _ iam.TenantResolver = (*Module)(nil)
