// Package store reads the offers. It writes none of them: merchants make their
// offers, and admins stop one, in the Express backend (docs/table-ownership.md).
package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/promotions/internal/offers"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/promotions/internal/store/sqlc"
)

// DB is a caller's connection.
type DB = sqlc.DBTX

// Of are the offers of merchants, by merchant, the earliest first.
func Of(ctx context.Context, db DB, merchantIDs []string) (map[string][]offers.Offer, error) {
	rows, err := sqlc.New(db).OffersOfMerchants(ctx, merchantIDs)
	if err != nil {
		return nil, err
	}
	out := map[string][]offers.Offer{}
	for _, r := range rows {
		o := offers.Offer{ID: r.ID, MerchantID: r.MerchantId, Name: r.Name, Type: r.Type, PercentBps: number(r.PercentBps), AmountMinor: number(r.AmountMinor),
			MinSubtotalMinor: number(r.MinSubtotalMinor), AllOutlets: r.AppliesToAllOutlets, AllItems: r.AppliesToAllItems, StartsAt: r.StartsAt.Time, Days: r.DaysOfWeek,
			StartTime: text(r.StartTime), EndTime: text(r.EndTime), Paused: r.IsPaused, BudgetMinor: number(r.BudgetMinor), MaxRedemptions: number(r.MaxRedemptions),
			SpentMinor: int(r.SpentMinor), RedemptionCount: int(r.RedemptionCount), Outlets: r.Outlets, Items: r.Items}
		if r.EndsAt.Valid {
			o.EndsAt = &r.EndsAt.Time
		}
		if r.SuspendedAt.Valid {
			o.SuspendedAt = &r.SuspendedAt.Time
		}
		out[o.MerchantID] = append(out[o.MerchantID], o)
	}
	return out, nil
}

func number(v pgtype.Int4) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int32)
	return &n
}

func text(v pgtype.Text) *string {
	if !v.Valid {
		return nil
	}
	return &v.String
}
