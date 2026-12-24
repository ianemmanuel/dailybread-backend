package session

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/trading"
)

// Ported from loadMerchantContext's deriveState.

func TestLifecycleState(t *testing.T) {
	for _, c := range []struct {
		app, acc   string
		hasAccount bool
		want       string
	}{
		{"", "", false, "NOT_STARTED"},
		{"DRAFT", "", false, "DRAFT"},
		{"SUBMITTED", "", false, "PENDING_REVIEW"},
		{"UNDER_REVIEW", "", false, "PENDING_REVIEW"},
		{"NEEDS_REVISION", "", false, "NEEDS_REVISION"},
		{"REJECTED", "", false, "REJECTED"},
		{"WITHDRAWN", "", false, "WITHDRAWN"},
		{"APPROVED", "", false, "PENDING_REVIEW"}, // no account: an inconsistency, logged
		{"", "ACTIVE", true, "ACTIVE"},
		{"", "SUSPENDED", true, "SUSPENDED"},
		{"", "BANNED", true, "BANNED"}, // a banned merchant is terminal (architecture §2.1); the app shows the ban
	} {
		if got := lifecycleState(c.app, c.acc, c.hasAccount); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestSetupStatus(t *testing.T) {
	trades, active, waiting := trading.Outlet{Status: "ACTIVE"}, trading.Outlet{Status: "ACTIVE", Reasons: []string{trading.NothingToSell}}, trading.Outlet{Status: "PENDING_ACTIVATION", Reasons: []string{trading.PendingActivation}}
	for _, c := range []struct {
		name                string
		paid                bool
		review              string
		outlets             []trading.Outlet
		operational, active bool
		outstanding         []string
	}{
		{"selling", true, "MANUALLY_APPROVED", []trading.Outlet{waiting, trades}, true, true, []string{}},
		{"selling without a verified payout account", false, "AUTO_APPROVED", []trading.Outlet{trades}, true, true, []string{"VERIFIED_PAYOUT_ACCOUNT"}},
		{"active with nothing to sell", true, "AUTO_APPROVED", []trading.Outlet{active}, false, true, []string{}},
		{"nothing", false, "", nil, false, false, []string{"VERIFIED_PAYOUT_ACCOUNT", "PROFILE", "OUTLET"}},
		{"profile under review", true, "FLAGGED", []trading.Outlet{waiting}, false, false, []string{"PROFILE_UNDER_REVIEW", "OUTLET"}},
	} {
		s := setupOf(ports.Prerequisites{Met: c.paid}, c.review, c.outlets)
		if s.Operational != c.operational || s.HasActiveOutlet != c.active || !reflect.DeepEqual(s.Outstanding, c.outstanding) {
			t.Errorf("%s: %+v", c.name, s)
		}
	}
	b, _ := json.Marshal(setupOf(ports.Prerequisites{AccountState: "NONE"}, "", nil))
	want := `{"hasVerifiedPayoutAccount":false,"payoutAccountState":"NONE","hasProfile":false,"isProfileReviewClear":false,` +
		`"hasActiveOutlet":false,"operational":false,"outstanding":["VERIFIED_PAYOUT_ACCOUNT","PROFILE","OUTLET"]}`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
}
