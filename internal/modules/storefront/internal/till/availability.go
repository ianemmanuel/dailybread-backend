package till

import (
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/market"
)

// Why something shown cannot be had at the time asked about, the most lasting
// first. It is shown all the same: somebody's usual has not left the menu.
const (
	OutOfStock   = "OUT_OF_STOCK"          // it, or a choice it cannot be had without
	NotServed    = "OUTSIDE_SERVING_HOURS" // no menu it is on serves then
	OutletClosed = "OUTLET_CLOSED"
)

// Unavailable is why an item cannot be had from an outlet then; "" when it can.
func Unavailable(o market.Outlet, i catalogue.ShelfItem) string {
	switch {
	case i.SoldOut || len(i.Short) > 0:
		return OutOfStock
	case !i.Serving.Now:
		return NotServed
	case !o.AcceptingOrders:
		return OutletClosed
	}
	return ""
}

// Image is a photo customers are served: a public address that never changes.
type Image struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Blur   string `json:"blurDataUrl"`
}

// ImageOf presents one.
func ImageOf(i catalogue.ShelfImage) Image { return Image{i.URL, i.Width, i.Height, i.Blur} }
