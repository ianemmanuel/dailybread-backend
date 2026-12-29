package preview

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/market"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// MaxMerchants bounds one question about merchants.
const MaxMerchants = 200

type sellingBody struct {
	MerchantIDs []string `json:"merchantIds"`
}

func (b *sellingBody) Validate() []httpx.FieldError {
	if len(b.MerchantIDs) == 0 || len(b.MerchantIDs) > MaxMerchants || slices.Contains(b.MerchantIDs, "") {
		return []httpx.FieldError{{Field: "merchantIds", Message: "send from 1 to 200 merchant ids"}}
	}
	return nil
}

// Selling: POST /internal/v1/merchants/selling. Of these merchants, those that sell
// at all. The Express backend asks, and only for the pages where offers are
// written: an offer of a merchant that sells nowhere waits. It goes when those
// pages do.
func (h *Handlers) Selling(w http.ResponseWriter, r *http.Request) error {
	var b sellingBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	out := []string{}
	err := h.Read(r.Context(), func(db market.DB) error {
		found, err := h.selling(r.Context(), db, b.MerchantIDs, h.Clock())
		for _, id := range b.MerchantIDs {
			if found[id] && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
		return err
	})
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"merchantIds": out})
}

// selling are the merchants with an outlet that may trade.
func (h *Handlers) selling(ctx context.Context, db market.DB, merchantIDs []string, now time.Time) (map[string]bool, error) {
	ids := []string{}
	for _, m := range merchantIDs {
		outlets, err := h.Merchants.OutletsOf(ctx, db, m)
		if err != nil {
			return nil, err
		}
		for _, o := range outlets {
			ids = append(ids, o.ID)
		}
	}
	trading, err := h.Merchants.OutletTrading(ctx, db, ids, now)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, o := range trading {
		if o.Operational() {
			out[o.MerchantID] = true
		}
	}
	return out, nil
}
