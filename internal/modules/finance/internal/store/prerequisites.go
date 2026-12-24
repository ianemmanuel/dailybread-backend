package store

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/finance/internal/store/sqlc"
)

// Prerequisites is a merchant's financial onboarding: Met once one of its
// payout accounts is verified. AccountState is the current account's
// verification (the default one, else the latest); NONE without an account.
type Prerequisites struct {
	Met          bool
	AccountState string
}

// PrerequisitesOf answers for merchants by id, read on db; every one asked
// about is present.
func PrerequisitesOf(ctx context.Context, db DB, merchantIDs []string) (map[string]Prerequisites, error) {
	rows, err := sqlc.New(db).MerchantPayoutAccounts(ctx, merchantIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Prerequisites, len(merchantIDs))
	for _, id := range merchantIDs {
		out[id] = Prerequisites{AccountState: "NONE"}
	}
	for _, r := range rows {
		p := out[r.MerchantId]
		if p.AccountState == "NONE" { // the first row is the current account
			p.AccountState = r.State
		}
		p.Met = p.Met || r.State == "VERIFIED"
		out[r.MerchantId] = p
	}
	return out, nil
}
