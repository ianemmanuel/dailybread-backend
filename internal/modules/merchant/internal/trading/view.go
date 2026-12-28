package trading

import (
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// View is an outlet's trading as the Portal and the ERP are told it: the
// answer and its reasons, nothing to work out.
type View struct {
	// Operational: it may trade; Reasons why not.
	Operational bool     `json:"operational"`
	Reasons     []string `json:"reasons"`
	// AcceptingOrders is operational and open. ClosedBecause is set when it is
	// not open, whether or not it is operational.
	AcceptingOrders bool    `json:"acceptingOrders"`
	Open            bool    `json:"open"`
	ClosedBecause   *string `json:"closedBecause"`
	// Mode is the merchant's setting now, until ModeUntil (null: AUTO).
	Mode      string      `json:"mode"`
	ModeUntil *httpx.Time `json:"modeUntil"`
	// ModeReason is why the merchant closed it by hand; null otherwise.
	ModeReason *string     `json:"modeReason"`
	OpensAt    *httpx.Time `json:"opensAt"`
	ClosesAt   *httpx.Time `json:"closesAt"`
	Timezone   string      `json:"timezone"`
}

// ViewOf renders an outlet's trading.
func ViewOf(o Outlet) View {
	v := View{Operational: o.Operational(), Reasons: o.Reasons, AcceptingOrders: o.AcceptingOrders, Open: o.Open, Mode: string(o.Mode),
		ModeUntil: Instant(o.ModeUntil), OpensAt: Instant(o.OpensAt), ClosesAt: Instant(o.ClosesAt), Timezone: o.Timezone}
	if o.ModeReason != "" {
		v.ModeReason = &o.ModeReason
	}
	if o.ClosedBecause != "" {
		v.ClosedBecause = &o.ClosedBecause
	}
	return v
}

// Instant is a nullable instant on the wire.
func Instant(t *time.Time) *httpx.Time {
	if t == nil {
		return nil
	}
	v := httpx.Time(*t)
	return &v
}

// PlaceView is where an outlet sits and what is permitted there: public names
// only, never a zone's configuration or a restriction's reason.
type PlaceView struct {
	Area         *ports.Named `json:"area"`
	Zone         *ports.Named `json:"zone"`
	Capabilities struct {
		Ordering         bool `json:"ordering"`
		PlatformDelivery bool `json:"platformDelivery"`
		MerchantDelivery bool `json:"merchantDelivery"`
		Pickup           bool `json:"pickup"`
		MealPlans        bool `json:"mealPlans"`
	} `json:"capabilities"`
}

// PlaceOf renders a place.
func PlaceOf(p ports.Place) PlaceView {
	v := PlaceView{Area: p.Area, Zone: p.Zone}
	c := &v.Capabilities
	c.Ordering, c.PlatformDelivery, c.MerchantDelivery, c.Pickup, c.MealPlans = p.Ordering.Allowed, p.PlatformDelivery, p.MerchantDelivery, p.Pickup, p.MealPlans.Allowed
	return v
}
