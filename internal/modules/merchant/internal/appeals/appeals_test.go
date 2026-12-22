package appeals

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/reviewtest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
)

var keys = []iam.PermissionKey{iam.PermMerchantsAppealsRead, iam.PermMerchantsAppealsManage, iam.PermMerchantsAppealsClaim,
	iam.PermMerchantsAppealsEscalate, iam.PermMerchantsAppealsReassign}

type fx struct {
	*reviewtest.Fx
	h *Handlers
}

func setup(t *testing.T, db store.TxDB) *fx {
	f := reviewtest.New(t, db)
	return &fx{f, &Handlers{Store: f.Store, Admins: f.Admins, Now: f.Now}}
}

func with(more ...iam.PermissionKey) []iam.PermissionKey {
	return append(append([]iam.PermissionKey{}, keys...), more...)
}

func (f *fx) suspended(by string) string {
	m, _ := f.Merchant(f.Country)
	f.Exec(`INSERT INTO "MerchantSuspension" ("merchantId","source","reason","startsAt","createdByAdminId") VALUES ($1,'PLATFORM','r',now(),$2)`, m, by)
	f.Exec(`UPDATE "MerchantAccount" SET "status" = 'SUSPENDED' WHERE "id" = $1`, m)
	return m
}

func (f *fx) log(a *reviewtest.Admin, subject, field, id string) string {
	f.T.Helper()
	var out struct{ ID string }
	f.Want(f.As(a, f.h.Log, "", `{"subjectType":"`+subject+`","`+field+`":"`+id+`","reason":"They dispute it"}`), 201, "").Into(f.T, &out)
	return out.ID
}

func (f *fx) state(m string) string {
	return f.One(`SELECT "status"::text FROM "MerchantAccount" WHERE "id" = $1`, m)
}

func TestSuspensionAppeal(t *testing.T) {
	f := setup(t, testdb.Tx(t))
	in := iam.CountryScope(f.Country)
	decider, plain := f.Admin(in, with(iam.PermMerchantsAccountsReinstate)...), f.Admin(in, keys...)
	foreign, market := f.Admin(iam.CountryScope(f.Elsewhere), keys...), f.Admin(iam.MarketScope("area", f.Country), keys...)
	m := f.suspended(decider.ID)
	body := `{"subjectType":"ACCOUNT_SUSPENSION","merchantId":"` + m + `","reason":"r"}`
	f.Want(f.As(foreign, f.h.Log, "", body), 404, "NOT_FOUND")
	f.Want(f.As(market, f.h.Log, "", body), 404, "NOT_FOUND")
	id := f.log(plain, "ACCOUNT_SUSPENSION", "merchantId", m)
	f.Want(f.As(plain, f.h.Log, "", `{"subjectType":"ACCOUNT_BAN","merchantId":"`+m+`","reason":"r"}`), 400, "INVALID_STATUS")
	f.Want(f.As(foreign, f.h.Get, id, ""), 404, "NOT_FOUND")

	f.Want(f.As(plain, f.h.Resolve, id, `{"outcome":"UPHELD"}`), 403, "NOT_CLAIMED")
	f.Want(f.As(plain, f.h.Claim, id, ""), 200, "")
	f.Want(f.As(decider, f.h.Claim, id, ""), 409, "ALREADY_CLAIMED")
	f.Want(f.As(plain, f.h.Resolve, id, `{"outcome":"MAYBE"}`), 400, "INVALID_OUTCOME")
	// Overturning a suspension is a reinstatement, and needs that permission.
	f.Want(f.As(plain, f.h.Resolve, id, `{"outcome":"OVERTURNED"}`), 403, "REINSTATE_NOT_ALLOWED")
	if s := f.state(m); s != "SUSPENDED" {
		t.Fatal(s)
	}
	f.Want(f.As(plain, f.h.Reassign, id, `{"targetAdminId":"`+foreign.ID+`"}`), 400, "TARGET_OUT_OF_SCOPE")
	f.Want(f.As(plain, f.h.Reassign, id, `{"targetAdminId":"`+decider.ID+`"}`), 200, "")
	// Whoever took the decision must say why they judge its appeal.
	f.Want(f.As(decider, f.h.Resolve, id, `{"outcome":"OVERTURNED","sameReviewerJustification":"short"}`), 400, "SAME_REVIEWER_JUSTIFICATION_REQUIRED")
	f.Want(f.As(decider, f.h.Resolve, id, `{"outcome":"OVERTURNED","sameReviewerJustification":"I am the only admin on duty in this country."}`), 200, "")
	if s := f.state(m); s != "ACTIVE" {
		t.Fatalf("overturned suspension: %s", s)
	}
	f.Want(f.As(decider, f.h.Resolve, id, `{"outcome":"UPHELD"}`), 400, "ALREADY_RESOLVED")
	for sql, want := range map[string]int{
		`SELECT count(*) FROM "ReviewAssignment" WHERE "appealId" = $1`:                                                                                        2,
		`SELECT count(*) FROM "AuditLog" WHERE "entityType" = 'MerchantAppeal' AND "entityId" = $1`:                                                            4,
		`SELECT count(*) FROM "OutboxMessage" WHERE "topic" = 'merchant.appeal.notice' AND "key" = $1 AND "payload"->>'recipientAdminId' = '` + plain.ID + `'`: 1,
	} {
		if n := f.Count(sql, id); n != want {
			t.Errorf("%d, want %d: %s", n, want, sql)
		}
	}
}

func TestComplianceSuspensionIsNotLiftedByAnAppeal(t *testing.T) {
	f := setup(t, testdb.Tx(t))
	a := f.Admin(iam.CountryScope(f.Country), with(iam.PermMerchantsAccountsReinstate)...)
	other := f.Admin(iam.CountryScope(f.Country), keys...)
	m := f.suspended(other.ID)
	f.Exec(`INSERT INTO "MerchantSuspension" ("merchantId","source","reason","startsAt") VALUES ($1,'COMPLIANCE','expired permit',now())`, m)
	id := f.log(a, "ACCOUNT_SUSPENSION", "merchantId", m)
	f.Want(f.As(a, f.h.Claim, id, ""), 200, "")
	f.Want(f.As(a, f.h.Resolve, id, `{"outcome":"OVERTURNED"}`), 200, "")
	if s := f.state(m); s != "SUSPENDED" {
		t.Fatalf("compliance bypassed: %s", s)
	}
	f.Want(f.As(a, f.h.Log, "", `{"subjectType":"ACCOUNT_SUSPENSION","merchantId":"`+m+`","reason":"again"}`), 400, "INVALID_STATUS")
}

const unknown = "The decision was imported without its author."

// A known decider is not the resolver: nothing to justify, and it is recorded so.
func TestBanAppealWithAKnownDecider(t *testing.T) {
	f := setup(t, testdb.Tx(t))
	in := iam.CountryScope(f.Country)
	decider, a := f.Admin(in, keys...), f.Admin(in, keys...)
	m, _ := f.Merchant(f.Country)
	f.Exec(`UPDATE "MerchantAccount" SET "status" = 'BANNED', "bannedAt" = now(), "banReason" = 'fraud' WHERE "id" = $1`, m)
	f.Exec(`INSERT INTO "AuditLogArchive" ("adminUserId","action","entityType","entityId","createdAt") VALUES ($1,'vendor_account.banned','VendorAccount',$2,now())`, decider.ID, m)
	id := f.log(a, "ACCOUNT_BAN", "merchantId", m)
	f.Want(f.As(a, f.h.Claim, id, ""), 200, "")
	f.Want(f.As(a, f.h.Resolve, id, `{"outcome":"UPHELD"}`), 200, "")
	if n := f.Count(`SELECT count(*) FROM "MerchantAppeal" WHERE "id" = $1 AND "originalDecisionByAdminId" = $2 AND "sameReviewerJustification" IS NULL`, id, decider.ID); n != 1 {
		t.Fatal("the decider is not recorded")
	}
	// Upheld: the ban keeps everything it holds.
	if n := f.Count(`SELECT count(*) FROM "MerchantAccount" a JOIN "MerchantMember" x ON x."merchantId" = a."id" AND x."status" = 'ACTIVE' WHERE a."id" = $1 AND a."identityReleasedAt" IS NULL`, m); n != 1 {
		t.Fatal("an upheld ban released the merchant's identity")
	}
	own := f.log(decider, "ACCOUNT_BAN", "merchantId", m)
	f.Want(f.As(decider, f.h.Claim, own, ""), 200, "")
	f.Want(f.As(decider, f.h.Resolve, own, `{"outcome":"OVERTURNED"}`), 400, "SAME_REVIEWER_JUSTIFICATION_REQUIRED")
}

func TestBanAndRejectionStayTerminal(t *testing.T) {
	f := setup(t, testdb.Tx(t))
	a := f.Admin(iam.CountryScope(f.Country), keys...)
	m, _ := f.Merchant(f.Country)
	f.Exec(`UPDATE "MerchantAccount" SET "status" = 'BANNED', "bannedAt" = now(), "banReason" = 'fraud' WHERE "id" = $1`, m)
	app := f.One(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status","legalBusinessName") VALUES ($1,$2,$3,'REJECTED','ZZ No') RETURNING "id"`,
		f.Country, f.Type, f.User())
	for _, x := range [][3]string{{"ACCOUNT_BAN", "merchantId", m}, {"APPLICATION_REJECTION", "applicationId", app}} {
		id := f.log(a, x[0], x[1], x[2])
		f.Want(f.As(a, f.h.Log, "", `{"subjectType":"`+x[0]+`","`+x[1]+`":"`+x[2]+`","reason":"twice"}`), 409, "APPEAL_ALREADY_OPEN")
		f.Want(f.As(a, f.h.Claim, id, ""), 200, "")
		// Nobody is recorded as having decided: whoever resolves it says why it is them.
		var seen struct {
			OriginalDecisionByAdminID *string
			Capabilities              struct{ NeedsJustification bool }
		}
		f.Want(f.As(a, f.h.Get, id, ""), 200, "").Into(t, &seen)
		if seen.OriginalDecisionByAdminID != nil || !seen.Capabilities.NeedsJustification {
			t.Fatalf("unknown decider: %+v", seen)
		}
		f.Want(f.As(a, f.h.Resolve, id, `{"outcome":"OVERTURNED"}`), 400, "ORIGINAL_DECIDER_UNKNOWN")
		f.Want(f.As(a, f.h.Resolve, id, `{"outcome":"UPHELD","sameReviewerJustification":"short"}`), 400, "ORIGINAL_DECIDER_UNKNOWN")
		f.Want(f.As(a, f.h.Resolve, id, `{"outcome":"OVERTURNED","sameReviewerJustification":"`+unknown+`"}`), 200, "")
		if n := f.Count(`SELECT count(*) FROM "MerchantAppeal" p JOIN "AuditLog" l ON l."entityId" = p."id" AND l."action" = 'merchant_appeal.resolved'
			WHERE p."id" = $1 AND p."sameReviewerJustification" = $2 AND p."originalDecisionByAdminId" IS NULL
			  AND l."metadata"->>'originalDeciderKnown' = 'false' AND l."metadata"->>'sameReviewer' = 'false'`, id, unknown); n != 1 {
			t.Fatal("the justification is not recorded, or an identity was made up")
		}
		f.Want(f.As(a, f.h.Log, "", `{"subjectType":"`+x[0]+`","`+x[1]+`":"`+x[2]+`","reason":"twice"}`), 409, "ALREADY_OVERTURNED")
	}
	if s := f.state(m); s != "BANNED" {
		t.Fatalf("an appeal reversed a ban: %s", s)
	}
	if s := f.One(`SELECT "status"::text FROM "MerchantApplication" WHERE "id" = $1`, app); s != "REJECTED" {
		t.Fatalf("an appeal reopened an application: %s", s)
	}
}

func TestEscalationAndLists(t *testing.T) {
	f := setup(t, testdb.Tx(t))
	in := iam.CountryScope(f.Country)
	a, b := f.Admin(in, keys...), f.Admin(in, keys...)
	id := f.log(a, "ACCOUNT_SUSPENSION", "merchantId", f.suspended(b.ID))
	f.Want(f.As(a, f.h.Claim, id, ""), 200, "")
	f.Want(f.As(a, f.h.Escalate, id, `{}`), 400, "MISSING_FIELDS")
	f.Want(f.As(a, f.h.Escalate, id, `{"reason":"hard"}`), 400, "NO_ESCALATION_RECEIVER")
	senior, global := f.Admin(in, with(iam.PermMerchantsAppealsReceiveEscalation)...), f.Admin(iam.GlobalScope, with(iam.PermMerchantsAppealsReceiveEscalation)...)
	f.Want(f.As(b, f.h.Escalate, id, `{"reason":"hard"}`), 403, "NOT_CLAIMED")
	f.Want(f.As(a, f.h.Escalate, id, `{"reason":"hard"}`), 200, "")
	f.Want(f.As(a, f.h.Claim, id, ""), 403, "ESCALATED_BY_YOU")
	f.Want(f.As(b, f.h.Claim, id, ""), 403, "ESCALATION_RECEIVER_ONLY")
	f.Want(f.As(global, f.h.Claim, id, ""), 403, "GLOBAL_CANNOT_CLAIM_ESCALATION")
	f.Want(f.As(b, f.h.Reassign, id, `{"targetAdminId":"`+b.ID+`"}`), 400, "TARGET_NOT_CAPABLE")
	total := func(who *reviewtest.Admin, q string, want int) {
		t.Helper()
		var l struct{ Total int }
		f.Want(f.List(who, f.h.List, q), 200, "").Into(t, &l)
		if l.Total != want {
			t.Fatalf("%s: %d, want %d", q, l.Total, want)
		}
	}
	total(b, "queue=escalated_unclaimed", 1)
	f.Want(f.As(senior, f.h.Claim, id, ""), 200, "")
	f.Want(f.As(senior, f.h.Escalate, id, `{"reason":"again"}`), 403, "TERMINAL_ESCALATION")
	total(senior, "queue=mine", 1)
	total(b, "queue=escalated_unclaimed", 0)
	total(b, "queue=escalated&subjectType=ACCOUNT_SUSPENSION", 1)
	total(f.Admin(iam.CountryScope(f.Elsewhere), keys...), "", 0)
	total(f.Admin(iam.MarketScope("area", f.Country), keys...), "", 0)
	f.Want(f.List(b, f.h.List, "status=NOPE"), 400, "VALIDATION_ERROR")
}

func TestStaleSweep(t *testing.T) {
	f := setup(t, testdb.Tx(t))
	a := f.Admin(iam.CountryScope(f.Country), keys...)
	id := f.log(a, "ACCOUNT_SUSPENSION", "merchantId", f.suspended(a.ID))
	at := func(d time.Duration) (int, int) {
		t.Helper()
		n, e, err := SweepStale(context.Background(), f.Store, f.Clock.Add(d))
		if err != nil {
			t.Fatal(err)
		}
		return n, e
	}
	for _, x := range []struct {
		after            time.Duration
		notified, raised int
	}{{23 * time.Hour, 0, 0}, {25 * time.Hour, 1, 0}, {26 * time.Hour, 0, 0}, {121 * time.Hour, 0, 1}, {122 * time.Hour, 0, 0}} {
		if n, e := at(x.after); n != x.notified || e != x.raised {
			t.Fatalf("after %v: %d %d", x.after, n, e)
		}
	}
	if s := f.One(`SELECT "status"::text||'/'||"escalatedByAdminId" FROM "MerchantAppeal" WHERE "id" = $1`, id); s != "ESCALATED/"+systemAdminID {
		t.Fatal(s)
	}
}

func TestConcurrentClaimsHaveOneWinner(t *testing.T) {
	f := setup(t, testdb.Throwaway(t))
	in := iam.CountryScope(f.Country)
	admins := []*reviewtest.Admin{f.Admin(in, keys...), f.Admin(in, keys...), f.Admin(in, keys...), f.Admin(in, keys...)}
	id := f.log(admins[0], "ACCOUNT_SUSPENSION", "merchantId", f.suspended(admins[0].ID))
	f.h.Now = nil
	var wg sync.WaitGroup
	codes := make([]int, len(admins))
	for i := range admins {
		wg.Go(func() { codes[i] = f.As(admins[i], f.h.Claim, id, "").Status })
	}
	wg.Wait()
	won := 0
	for _, c := range codes {
		if c == 200 {
			won++
		}
	}
	if n := f.Count(`SELECT count(*) FROM "ReviewAssignment" WHERE "appealId" = $1`, id); won != 1 || n != 1 {
		t.Fatalf("%v, %d assignments", codes, n)
	}
}
