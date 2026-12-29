package quote

import (
	"net/http"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/market"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

type body struct {
	OutletID    string     `json:"outletId"`
	FulfilAt    *time.Time `json:"fulfilAt"`
	AddressID   string     `json:"addressId"`
	Latitude    *float64   `json:"latitude"`
	Longitude   *float64   `json:"longitude"`
	ReviewedKey string     `json:"reviewedKey"`
	Lines       []struct {
		OfferingID string   `json:"offeringId"`
		Quantity   int      `json:"quantity"`
		ChoiceIDs  []string `json:"choiceIds"`
		Parts      []struct {
			SlotID    string   `json:"slotId"`
			ItemID    string   `json:"itemId"`
			ChoiceIDs []string `json:"choiceIds"`
		} `json:"parts"`
	} `json:"lines"`
}

func (b *body) Validate() []httpx.FieldError {
	var out []httpx.FieldError
	if strings.TrimSpace(b.OutletID) == "" {
		out = append(out, httpx.FieldError{Field: "outletId", Message: "Required"})
	}
	if (b.Latitude == nil) != (b.Longitude == nil) {
		out = append(out, httpx.FieldError{Field: "latitude", Message: "Send latitude and longitude together"})
	}
	return out
}

// Post: POST /api/customer/v1/selection-quotes. A price anywhere in the body is not
// read. What is wrong with a selection is answered 200, in problems.
func (q Quoter) Post(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	s := Selection{OutletID: b.OutletID, FulfilAt: b.FulfilAt, ReviewedKey: b.ReviewedKey, Lines: make([]Line, len(b.Lines))}
	for i, l := range b.Lines {
		s.Lines[i] = Line{OfferingID: l.OfferingID, Quantity: l.Quantity, ChoiceIDs: l.ChoiceIDs}
		for _, p := range l.Parts {
			s.Lines[i].Parts = append(s.Lines[i].Parts, Part(p))
		}
	}
	ctx, now := r.Context(), q.Clock()
	var out Quote
	err := q.Read(ctx, func(db market.DB) error {
		if where := (market.Where{AddressID: strings.TrimSpace(b.AddressID), Latitude: b.Latitude, Longitude: b.Longitude}); where.Given() {
			spot, err := q.Locate(ctx, db, where, now)
			if err != nil {
				return err
			}
			s.To = &spot.Point
		}
		var err error
		out, err = q.Quote(ctx, db, s, now)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Selection quoted", out)
}
