package readiness

import (
	"reflect"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/availability"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/trading"
)

func ready() Facts {
	yes := ports.Capability{Allowed: true}
	return Facts{
		Outlet: trading.Outlet{Status: "PENDING_ACTIVATION", ReviewStatus: "AUTO_APPROVED", MerchantStatus: "ACTIVE", ProfileReview: "AUTO_APPROVED", Listings: 1,
			Place: ports.Place{Ordering: yes}, Schedule: availability.Schedule{Own: []availability.Day{{DayOfWeek: "MONDAY", OpenTime: "08:00", CloseTime: "17:00"}}}},
		Clearance: ports.Clearance{Cleared: true}, Finance: ports.Prerequisites{Met: true}, Country: ports.Country{InspectionPolicy: "NONE"}, Policy: Default,
	}
}

// The readiness matrix: what each missing thing stops, by the default policy and
// by the policies that say otherwise.
func TestCheck(t *testing.T) {
	expired := "INSPECTION_EXPIRED"
	for name, c := range map[string]struct {
		change func(*Facts)
		want   []Item
	}{
		"ready":                        {func(*Facts) {}, []Item{}},
		"merchant suspended":           {func(f *Facts) { f.Outlet.MerchantStatus = "SUSPENDED" }, []Item{{trading.MerchantNotActive, Blocker}}},
		"no profile":                   {func(f *Facts) { f.Outlet.ProfileReview = "" }, []Item{{trading.ProfileMissing, Blocker}}},
		"profile flagged":              {func(f *Facts) { f.Outlet.ProfileReview = "FLAGGED" }, []Item{{trading.ProfileUnderReview, Blocker}}},
		"no schedule":                  {func(f *Facts) { f.Outlet.Schedule = availability.Schedule{} }, []Item{{ScheduleMissing, Blocker}}},
		"closed all week":              {func(f *Facts) { f.Outlet.Schedule.Own[0].IsClosed = true }, []Item{{ScheduleMissing, Blocker}}},
		"follows a default nobody set": {func(f *Facts) { f.Outlet.Schedule.Inherits = true }, []Item{{ScheduleMissing, Blocker}}},
		"follows the default": {func(f *Facts) {
			f.Outlet.Schedule = availability.Schedule{Inherits: true, Default: f.Outlet.Schedule.Own}
		}, []Item{}},
		"rejected":                      {func(f *Facts) { f.Outlet.ReviewStatus = "MANUALLY_REJECTED" }, []Item{{trading.ReviewRejected, Blocker}}},
		"flagged":                       {func(f *Facts) { f.Outlet.ReviewStatus = "FLAGGED" }, []Item{{trading.UnderReview, Review}}},
		"suspension open":               {func(f *Facts) { f.Outlet.PlatformSuspended = true }, []Item{{SuspensionOpen, Review}}},
		"documents missing":             {func(f *Facts) { f.Clearance.Cleared = false }, []Item{{trading.PendingDocuments, Blocker}}},
		"stored clearance is not asked": {func(f *Facts) { f.Outlet.Cleared = false }, []Item{}},
		"future zone": {func(f *Facts) {
			f.Outlet.Place.Ordering = ports.Capability{Reasons: []string{"ORDERING_NOT_ACTIVATED"}}
		},
			[]Item{{"ORDERING_NOT_ACTIVATED", Blocker}}},
		"nothing to sell":                 {func(f *Facts) { f.Outlet.Listings = 0 }, []Item{{trading.NothingToSell, Blocker}}},
		"nothing to sell, advised":        {func(f *Facts) { f.Outlet.Listings, f.Policy.Catalogue = 0, Advisory }, []Item{{trading.NothingToSell, Info}}},
		"payout unverified":               {func(f *Facts) { f.Finance.Met = false }, []Item{{PayoutUnverified, Info}}},
		"payout to be looked at":          {func(f *Facts) { f.Finance.Met, f.Policy.Finance = false, Reviewed }, []Item{{PayoutUnverified, Review}}},
		"payout required":                 {func(f *Facts) { f.Finance.Met, f.Policy.Finance = false, Required }, []Item{{PayoutUnverified, Blocker}}},
		"payout advised":                  {func(f *Facts) { f.Finance.Met, f.Policy.Finance = false, Advisory }, []Item{{PayoutUnverified, Info}}},
		"a manual country":                {func(f *Facts) { f.Policy.Activation = Manual }, []Item{{ManualActivation, Review}}},
		"inspections for meal plans only": {func(f *Facts) { f.Country.InspectionPolicy = "MEAL_PLAN_ONLY" }, []Item{}},
		"inspection for every outlet":     {func(f *Facts) { f.Country.InspectionPolicy = "ALL" }, []Item{{InspectionRequired, Blocker}}},
		"inspection expired": {func(f *Facts) { f.Country.InspectionPolicy, f.Clearance.Inspection.Blocker = "ALL", &expired },
			[]Item{{expired, Blocker}}},
		"inspection by policy": {func(f *Facts) { f.Policy.Inspection = Required }, []Item{{InspectionRequired, Blocker}}},
		"inspected":            {func(f *Facts) { f.Policy.Inspection, f.Clearance.Inspection.Valid = Required, true }, []Item{}},
	} {
		f := ready()
		c.change(&f)
		r := Check(f)
		if !reflect.DeepEqual(r.Items, c.want) {
			t.Errorf("%s: %v, want %v", name, r.Items, c.want)
		}
		blocks, asks := false, false
		for _, i := range c.want {
			blocks, asks = blocks || i.Severity == Blocker, asks || i.Severity == Review
		}
		if r.Ready() == blocks || r.Automatic() != (!blocks && !asks) {
			t.Errorf("%s: ready %v, automatic %v", name, r.Ready(), r.Automatic())
		}
	}
}

func TestResolve(t *testing.T) {
	for name, c := range map[string]struct {
		stated []Stated
		want   Policy
	}{
		"none":                 {nil, Default},
		"one speaks":           {[]Stated{{Finance: Advisory}}, Policy{Automatic, Advisory, Required, ""}},
		"the strictest stands": {[]Stated{{Finance: Required, Activation: Manual}, {Finance: Advisory, Activation: Automatic, Inspection: Required}}, Policy{Manual, Required, Required, Required}},
	} {
		if got := Resolve(c.stated); got != c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
