package session

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
)

// Ported from loadMerchantContext's deriveState and getMerchantGoLiveStatus.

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

func TestGoLive(t *testing.T) {
	clear := &sqlc.ProfileForAccountRow{IsPublished: true, ReviewStatus: "MANUALLY_APPROVED"}
	flagged := &sqlc.ProfileForAccountRow{ReviewStatus: "FLAGGED"}
	for _, c := range []struct {
		name     string
		payout   bool
		outlet   bool
		profile  *sqlc.ProfileForAccountRow
		blockers []string
	}{
		{"ready", true, true, clear, []string{}},
		{"nothing", false, false, nil, []string{"VERIFIED_PAYOUT_ACCOUNT", "PROFILE", "OUTLET"}},
		{"profile under review", true, true, flagged, []string{"PROFILE_UNDER_REVIEW"}},
	} {
		s := goLive(c.payout, "VERIFIED", c.outlet, c.profile)
		if !reflect.DeepEqual(s.Blockers, c.blockers) || s.CanGoLive != (len(c.blockers) == 0) {
			t.Errorf("%s: %+v", c.name, s)
		}
	}
	b, _ := json.Marshal(goLive(false, "NONE", false, nil))
	want := `{"hasVerifiedPayoutAccount":false,"payoutAccountState":"NONE","hasActiveOutlet":false,"hasProfile":false,` +
		`"isProfileReviewClear":false,"isPublished":false,"canGoLive":false,"blockers":["VERIFIED_PAYOUT_ACCOUNT","PROFILE","OUTLET"]}`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
}
