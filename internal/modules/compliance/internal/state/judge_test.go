package state

import (
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
)

func required(f func(*rules.Item)) Item {
	i := rules.Item{Requirement: rules.Requirement{DocumentTypeID: "d", Name: "Permit", Required: true, Action: rules.RestrictOrders}}
	f(&i)
	return Item{Item: i}
}

// A document waiting for review, protected or not, is no verified document: it
// keeps a trading outlet open and never opens one.
func TestWaitingIsNotCleared(t *testing.T) {
	waiting := required(func(i *rules.Item) { i.Standing, i.Protected = rules.PendingReview, true })
	for lifecycle, want := range map[string]string{"ACTIVE": Cleared, "PENDING_ACTIVATION": PendingDocuments} {
		s := &State{Kind: store.Outlet, Lifecycle: lifecycle, Items: []Item{waiting}}
		s.finish()
		if s.Clearance() != want || s.Status != ActionNeeded {
			t.Errorf("%s: %s, %s", lifecycle, s.Clearance(), s.Status)
		}
	}
	s := &State{Kind: store.Outlet, Lifecycle: "PENDING_ACTIVATION", Items: []Item{required(func(i *rules.Item) { i.Standing = rules.Approved })}}
	if s.finish(); s.Clearance() != Cleared || s.Status != Compliant {
		t.Errorf("verified: %s, %s", s.Clearance(), s.Status)
	}
}

// What the application was judged by tells news from no news.
func TestOriginOfARequirement(t *testing.T) {
	approved := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	live := rules.Requirement{DocumentTypeID: "d", Name: "Permit", Required: true, RequiresExpiry: true, GraceDays: 7, Action: rules.SuspendMerchant,
		IntroducedAt: approved.AddDate(0, 0, -5), ExpirySince: approved.AddDate(0, 0, -5)}
	judge := func(asked map[string]rules.Requirement) bool {
		return rules.Judge(origin{since: approved, asked: asked}.input(live, nil, nil, time.UTC), approved).Enforced
	}
	if judge(nil) || judge(map[string]rules.Requirement{}) {
		t.Error("the approval suspends over a requirement the application was never judged by")
	}
	if !judge(map[string]rules.Requirement{"d": {DocumentTypeID: "d", Required: true}}) {
		t.Error("a requirement it was judged by got a grace period")
	}
	if judge(map[string]rules.Requirement{"d": {DocumentTypeID: "d"}}) {
		t.Error("it was optional then, and required is news")
	}
	in := origin{since: approved, asked: map[string]rules.Requirement{"d": {Required: true}}}.input(live, nil, nil, time.UTC)
	if !in.Asked || in.AskedExpiry {
		t.Error("the document was asked for, its expiry date was not")
	}
}
