package trading

import (
	"reflect"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/ports"
)

func good() Outlet {
	yes := ports.Capability{Allowed: true}
	return Outlet{Status: "ACTIVE", ReviewStatus: "AUTO_APPROVED", MerchantStatus: "ACTIVE", ProfileReview: "MANUALLY_APPROVED", Cleared: true, Listings: 1,
		Place: ports.Place{Ordering: yes, MealPlans: yes}}
}

// Each thing that stops an outlet, alone: its reason, and whether meal plans
// (which need neither a listing nor on-demand ordering at the point) stop too.
func TestOperational(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*Outlet)
		want   []string
		plans  []string
	}{
		"nothing":                {func(*Outlet) {}, []string{}, []string{}},
		"merchant suspended":     {func(o *Outlet) { o.MerchantStatus = "SUSPENDED" }, []string{MerchantNotActive}, []string{NotCleared}},
		"merchant banned":        {func(o *Outlet) { o.MerchantStatus = "BANNED" }, []string{MerchantNotActive}, []string{NotCleared}},
		"no profile":             {func(o *Outlet) { o.ProfileReview = "" }, []string{ProfileMissing}, []string{NotCleared}},
		"profile flagged":        {func(o *Outlet) { o.ProfileReview = "FLAGGED" }, []string{ProfileUnderReview}, []string{NotCleared}},
		"profile rejected":       {func(o *Outlet) { o.ProfileReview = "MANUALLY_REJECTED" }, []string{ProfileUnderReview}, []string{NotCleared}},
		"waiting for activation": {func(o *Outlet) { o.Status = "PENDING_ACTIVATION" }, []string{PendingActivation}, []string{NotCleared}},
		"suspended by an admin":  {func(o *Outlet) { o.Status, o.PlatformSuspended = "SUSPENDED", true }, []string{Suspended}, []string{NotCleared}},
		"suspended by documents": {func(o *Outlet) { o.Status, o.ComplianceSuspended = "SUSPENDED", true }, []string{ComplianceSuspended}, []string{NotCleared}},
		"suspended by both": {func(o *Outlet) { o.Status, o.ComplianceSuspended, o.PlatformSuspended = "SUSPENDED", true, true },
			[]string{ComplianceSuspended, Suspended}, []string{NotCleared}},
		"decommissioned":        {func(o *Outlet) { o.Status = "DECOMMISSIONED" }, []string{Decommissioned}, []string{NotCleared}},
		"a status nobody knows": {func(o *Outlet) { o.Status = "NEW" }, []string{Decommissioned}, []string{NotCleared}},
		"flagged":               {func(o *Outlet) { o.ReviewStatus = "FLAGGED" }, []string{UnderReview}, []string{NotCleared}},
		"rejected":              {func(o *Outlet) { o.ReviewStatus = "MANUALLY_REJECTED" }, []string{ReviewRejected}, []string{NotCleared}},
		"not cleared":           {func(o *Outlet) { o.Cleared = false }, []string{PendingDocuments}, []string{NotCleared}},
		"the zone takes no orders": {func(o *Outlet) { o.Place.Ordering = ports.Capability{Reasons: []string{"ORDERING_NOT_ACTIVATED"}} },
			[]string{"ORDERING_NOT_ACTIVATED"}, []string{}},
		"no orders, no reason given": {func(o *Outlet) { o.Place.Ordering = ports.Capability{} }, []string{"ARRANGEMENT_NOT_AVAILABLE"}, []string{}},
		"nothing to sell":            {func(o *Outlet) { o.Listings = 0 }, []string{NothingToSell}, []string{}},
		"the zone takes no plans": {func(o *Outlet) { o.Place.MealPlans = ports.Capability{Reasons: []string{"MEAL_PLANS_NOT_ACTIVATED"}} },
			[]string{}, []string{"MEAL_PLANS_NOT_ACTIVATED"}},
	} {
		o := good()
		c.change(&o)
		if o.Reasons = o.judge(); !reflect.DeepEqual(o.Reasons, c.want) || o.Operational() != (len(c.want) == 0) {
			t.Errorf("%s: %v, want %v", name, o.Reasons, c.want)
		}
		if p := MealPlansOf(o, ports.Inspection{}); !reflect.DeepEqual(p.Blockers, c.plans) || p.Eligible != (len(c.plans) == 0) {
			t.Errorf("%s: meal plans %v, want %v", name, p, c.plans)
		}
	}
	why := "INSPECTION_EXPIRED"
	if p := MealPlansOf(good(), ports.Inspection{Blocker: &why}); p.Eligible || p.Blockers[0] != why {
		t.Errorf("meal plans without an inspection: %+v", p)
	}
}
