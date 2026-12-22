package applications

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/review"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/reviewtest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
)

type fx struct {
	*reviewtest.Fx
	h *Handlers
	e *review.Engine
}

func setup(t *testing.T, db store.TxDB) *fx {
	f := reviewtest.New(t, db)
	k := &Kind{Store: f.Store, Documents: f.Docs, Now: f.Now}
	return &fx{f, &Handlers{Store: f.Store, Geography: f.Gate, Documents: f.Docs, Admins: f.Admins, Now: f.Now},
		&review.Engine{Store: f.Store, Kind: k, Admins: f.Admins, Now: f.Now}}
}

var reviewer = []iam.PermissionKey{iam.PermMerchantsApplicationsRead, iam.PermMerchantsApplicationsReview, iam.PermMerchantsApplicationsApprove,
	iam.PermMerchantsApplicationsReject, iam.PermMerchantsApplicationsClaim, iam.PermMerchantsApplicationsReassign, iam.PermMerchantsApplicationsEscalate}

func with(ks []iam.PermissionKey, more ...iam.PermissionKey) []iam.PermissionKey {
	return append(append([]iam.PermissionKey{}, ks...), more...)
}

func details(n string) string {
	return fmt.Sprintf(`{"legalBusinessName":"ZZ Foods %[1]s","registrationNumber":"REG-%[1]s","taxId":"TAX-%[1]s","businessEmail":"foods-%[1]s@example.test",
		"businessPhone":"+2547000%[1]s","ownerFirstName":"A","ownerLastName":"B","businessAddress":"1 Road"}`, n)
}

// draft is a complete draft of user, with its documents uploaded.
func (f *fx) draft(user, n, docStatus string) string {
	f.T.Helper()
	var a struct{ ID string }
	f.Want(f.By(user, f.h.Create, `{"countryId":"`+f.Country+`","merchantTypeId":"`+f.Type+`"}`), 201, "").Into(f.T, &a)
	f.Want(f.By(user, f.h.Update, details(n)), 200, "")
	f.Upload(a.ID, f.Critical, docStatus)
	f.Upload(a.ID, f.Medium, docStatus)
	return a.ID
}

func (f *fx) submitted(n, docStatus string) (id, user string) {
	f.T.Helper()
	user = f.User()
	id = f.draft(user, n, docStatus)
	f.Want(f.By(user, f.h.Submit, ""), 200, "")
	return id, user
}

func (f *fx) status(id string) string {
	return f.One(`SELECT "status"::text FROM "MerchantApplication" WHERE "id" = $1`, id)
}

func TestApplyReviseApprove(t *testing.T) {
	f := setup(t, testdb.Tx(t))
	rev := f.Admin(iam.CountryScope(f.Country), reviewer...)
	user := f.User()
	id := f.draft(user, "10001", "PENDING")

	// A second start answers the open application.
	f.Want(f.By(user, f.h.Create, `{"countryId":"`+f.Country+`","merchantTypeId":"`+f.Type+`"}`), 200, "")
	f.Want(f.By(user, f.h.Submit, `{"termsVersion":"v1"}`), 200, "")
	f.Want(f.By(user, f.h.Update, `{"taxId":"X"}`), 403, "APPLICATION_NOT_EDITABLE")

	// Nobody decides a case they do not hold.
	f.Want(f.As(rev, f.e.Approve, id, ""), 400, "INVALID_STATUS")
	f.Want(f.As(rev, f.e.Claim, id, ""), 200, "")
	f.Want(f.As(rev, f.e.Claim, id, ""), 409, "ALREADY_CLAIMED")
	f.Want(f.As(rev, f.e.Approve, id, ""), 400, "DOCUMENTS_NOT_APPROVED")
	f.Want(f.As(rev, f.e.RequestRevision, id, `{}`), 400, "MISSING_FIELDS")
	f.Want(f.As(rev, f.e.RequestRevision, id, `{"reasonCode":"OTHER","revisionNotes":"short"}`), 400, "OTHER_NEEDS_EXPLANATION")
	f.Want(f.As(rev, f.e.RequestRevision, id, `{"reasonCode":"OTHER","revisionNotes":"Please correct your tax number.","items":[{"target":"FIELD","field":"nope","message":"x"}]}`), 400, "VALIDATION_ERROR")
	f.Want(f.As(rev, f.e.RequestRevision, id, `{"reasonCode":"OTHER","revisionNotes":"Please correct your tax number.","internalNote":"SECRET-NOTE",
		"items":[{"target":"FIELD","field":"taxId","message":"Wrong number"},{"target":"DOCUMENT","documentTypeId":"`+f.Medium+`","message":"Blurred"}]}`), 200, "")
	if s := f.status(id); s != "NEEDS_REVISION" {
		t.Fatal(s)
	}

	// The applicant sees what to fix, and nothing internal.
	got := f.Want(f.By(user, f.h.Get, ""), 200, "")
	if s := string(got.Data); !strings.Contains(s, "Wrong number") || !strings.Contains(s, "Blurred") || strings.Contains(s, "SECRET-NOTE") || strings.Contains(s, rev.ID) {
		t.Fatalf("applicant view: %s", s)
	}
	// An edit keeps the revision open and its history.
	f.Want(f.By(user, f.h.Update, `{"taxId":"TAX-FIXED"}`), 200, "")
	if s := f.status(id); s != "NEEDS_REVISION" {
		t.Fatal(s)
	}
	f.Want(f.By(user, f.h.Withdraw, ""), 409, "APPLICATION_NOT_WITHDRAWABLE")
	f.Want(f.By(user, f.h.Submit, ""), 200, "")
	f.Want(f.As(rev, f.e.Start, id, ""), 200, "") // the same reviewer still holds it
	f.Exec(`UPDATE "MerchantDocument" SET "status" = 'APPROVED' WHERE "applicationId" = $1`, id)
	f.Want(f.As(rev, f.e.Approve, id, `{"submissionId":"old"}`), 409, "APPLICATION_CHANGED")
	f.Want(f.As(rev, f.e.Approve, id, ""), 200, "")

	m := f.One(`SELECT "id" FROM "MerchantAccount" WHERE "applicationId" = $1 AND "status" = 'ACTIVE' AND "taxRegistrationNumber" = 'TAX-FIXED' AND "legalEntityId" IS NOT NULL`, id)
	for sql, want := range map[string]int{
		`SELECT count(*) FROM "MerchantMember" WHERE "merchantId" = $1 AND "role" = 'MERCHANT_ADMIN' AND "status" = 'ACTIVE'`:                   1,
		`SELECT count(*) FROM "MerchantDocument" WHERE "merchantId" = $1`:                                                                       2,
		`SELECT count(*) FROM "MerchantProfile" WHERE "merchantAccountId" = $1 AND NOT "isPublished"`:                                           1,
		`SELECT count(*) FROM "Outlet" WHERE "merchantId" = $1`:                                                                                 0,
		`SELECT count(*) FROM "AuditLog" WHERE "action" = 'merchant_account.created' AND "entityId" = $1`:                                       1,
		`SELECT count(*) FROM "OutboxMessage" WHERE "topic" = 'merchant.merchant.changed' AND "key" = $1 AND "payload"->>'action' = 'approved'`: 1,
	} {
		if n := f.Count(sql, m); n != want {
			t.Errorf("%d, want %d: %s", n, want, sql)
		}
	}
	// Every round survives, as it was sent.
	var d struct {
		Review struct {
			Submissions []struct {
				Round    int
				Snapshot struct{ TaxID string }
			}
			Decisions   []struct{ Kind string }
			Assignments []struct{ Action string }
			Clocks      review.Clocks
		}
	}
	r := f.Want(f.As(rev, f.e.Get, id, ""), 200, "")
	r.Into(t, &d)
	if s := d.Review.Submissions; len(s) != 2 || s[0].Snapshot.TaxID != "TAX-10001" || s[1].Snapshot.TaxID != "TAX-FIXED" {
		t.Fatalf("submissions: %+v", s)
	}
	if len(d.Review.Decisions) != 2 || len(d.Review.Assignments) != 1 || d.Review.Clocks.WaitingOn != "NONE" || d.Review.Clocks.ApplicantSeconds == 0 {
		t.Fatalf("review: %+v", d.Review)
	}
	if n := f.Count(`SELECT count(*) FROM "OutboxMessage" WHERE "topic" = 'merchant.application.notice' AND "key" = $1`, id); n != 4 {
		t.Fatalf("notices: %d", n)
	}
	f.Want(f.As(rev, f.e.Reject, id, `{"reasonCode":"OTHER","rejectionReason":"Too late to reject this one."}`), 400, "INVALID_STATUS")
	f.Want(f.By(user, f.h.Create, `{"countryId":"`+f.Country+`","merchantTypeId":"`+f.Type+`"}`), 409, "ALREADY_A_MEMBER")
}

func TestApplicantRules(t *testing.T) {
	f := setup(t, testdb.Tx(t))
	user := f.User()
	start := `{"countryId":"` + f.Country + `","merchantTypeId":"` + f.Type + `"}`
	f.Want(f.By(user, f.h.Get, ""), 404, "MERCHANT_APPLICATION_NOT_FOUND")
	f.Gate.Down = true
	f.Want(f.By(user, f.h.Create, start), 503, "GEOGRAPHY_UNAVAILABLE")
	f.Gate.Down, f.Gate.Closed = false, true
	f.Want(f.By(user, f.h.Create, start), 422, "COUNTRY_NOT_OPEN")
	f.Gate.Closed = false
	f.Exec(`UPDATE "MerchantTypeCountry" SET "status" = 'INACTIVE' WHERE "countryId" = $1`, f.Country)
	f.Want(f.By(user, f.h.Create, start), 422, "MERCHANT_TYPE_NOT_AVAILABLE")
	f.Exec(`UPDATE "MerchantTypeCountry" SET "status" = 'ACTIVE' WHERE "countryId" = $1`, f.Country)

	f.Want(f.By(user, f.h.Create, start), 201, "")
	f.Want(f.By(user, f.h.Submit, ""), 400, "APPLICATION_INCOMPLETE")
	f.Want(f.By(user, f.h.Update, `{"businessEmail":"nope"}`), 400, "VALIDATION_ERROR")
	f.Want(f.By(user, f.h.Update, details("20001")), 200, "")
	f.Want(f.By(user, f.h.Submit, ""), 400, "MISSING_REQUIRED_DOCUMENTS")
	id := f.One(`SELECT "id" FROM "MerchantApplication" WHERE "userId" = $1`, user)
	f.Upload(id, f.Critical, "REJECTED")
	f.Upload(id, f.Medium, "PENDING")
	f.Want(f.By(user, f.h.Submit, ""), 400, "MISSING_REQUIRED_DOCUMENTS")

	// Another country asks for other documents: the draft's go.
	f.Want(f.By(user, f.h.ChangeScope, `{"countryId":"`+f.Elsewhere+`","merchantTypeId":"`+f.Type+`"}`), 200, "")
	if n := f.Count(`SELECT count(*) FROM "MerchantDocument" WHERE "applicationId" = $1`, id); n != 0 {
		t.Fatalf("documents kept: %d", n)
	}
	// Withdrawn is history; the next application follows it, empty.
	f.Want(f.By(user, f.h.Withdraw, ""), 200, "")
	var next struct {
		ID, PreviousApplicationID string
		LegalBusinessName         *string
	}
	f.Want(f.By(user, f.h.Create, start), 201, "").Into(t, &next)
	if next.ID == id || next.PreviousApplicationID != id || next.LegalBusinessName != nil {
		t.Fatalf("next: %+v", next)
	}
	// A contact another merchant uses is refused before review.
	m, _ := f.Merchant(f.Country)
	f.Want(f.By(user, f.h.Update, details("20002")), 200, "")
	f.Upload(next.ID, f.Critical, "PENDING")
	f.Upload(next.ID, f.Medium, "PENDING")
	f.Want(f.By(user, f.h.Update, `{"businessEmail":"`+f.One(`SELECT "businessEmail" FROM "MerchantAccount" WHERE "id" = $1`, m)+`"}`), 200, "")
	f.Want(f.By(user, f.h.Submit, ""), 409, "BUSINESS_CONTACT_IN_USE")
}

func TestScopeAndCustody(t *testing.T) {
	f := setup(t, testdb.Tx(t))
	id, _ := f.submitted("30001", "PENDING")
	in := iam.CountryScope(f.Country)
	a, b := f.Admin(in, reviewer...), f.Admin(in, reviewer...)
	foreign := f.Admin(iam.CountryScope(f.Elsewhere), reviewer...)
	market := f.Admin(iam.MarketScope("area", f.Country), reviewer...)
	for _, x := range []*reviewtest.Admin{foreign, market} {
		f.Want(f.As(x, f.e.Get, id, ""), 404, "NOT_FOUND")
		f.Want(f.As(x, f.e.Claim, id, ""), 404, "NOT_FOUND")
		var l struct{ Total int }
		f.Want(f.List(x, f.h.List, ""), 200, "").Into(t, &l)
		if l.Total != 0 {
			t.Fatalf("out of scope list: %d", l.Total)
		}
	}
	a.Unavailable = true
	f.Want(f.As(a, f.e.Claim, id, ""), 403, "REVIEWER_UNAVAILABLE")
	a.Unavailable = false
	f.Want(f.As(a, f.e.Claim, id, ""), 200, "")
	f.Want(f.As(b, f.e.Reject, id, `{"reasonCode":"OTHER","rejectionReason":"Not my application to reject."}`), 403, "NOT_ASSIGNED_REVIEWER")
	f.Want(f.As(a, f.e.Reassign, id, `{"targetAdminId":"`+foreign.ID+`"}`), 400, "TARGET_OUT_OF_SCOPE")
	f.Want(f.As(a, f.e.Reassign, id, `{"targetAdminId":"`+b.ID+`","reason":"load"}`), 200, "")

	// Escalation: a receiver must exist; the escalator never acts on it again.
	f.Want(f.As(b, f.e.Escalate, id, `{"reason":"unsure"}`), 400, "NO_ESCALATION_RECEIVER")
	rcv := f.Admin(in, with(reviewer, iam.PermMerchantsApplicationsReceiveEscalation)...)
	global := f.Admin(iam.GlobalScope, with(reviewer, iam.PermMerchantsApplicationsReceiveEscalation)...)
	f.Want(f.As(b, f.e.Escalate, id, `{"reason":"unsure"}`), 200, "")
	f.Want(f.As(b, f.e.Claim, id, ""), 403, "ESCALATED_BY_YOU")
	f.Want(f.As(a, f.e.Claim, id, ""), 403, "ESCALATION_RECEIVER_ONLY")
	f.Want(f.As(global, f.e.Claim, id, ""), 403, "GLOBAL_CANNOT_CLAIM_ESCALATION")
	f.Want(f.As(rcv, f.e.Reassign, id, `{"targetAdminId":"`+b.ID+`"}`), 400, "TARGET_IS_ESCALATOR")
	f.Want(f.As(rcv, f.e.Claim, id, ""), 200, "")
	f.Want(f.As(rcv, f.e.Escalate, id, `{"reason":"again"}`), 409, "ALREADY_ESCALATED")
	if n := f.Count(`SELECT count(*) FROM "ReviewAssignment" x JOIN "ReviewCase" c ON c."id" = x."caseId" WHERE c."merchantApplicationId" = $1`, id); n != 4 {
		t.Fatalf("assignment history: %d", n)
	}
	var l struct {
		Total        int
		Applications []struct{ ID, AssignedReviewerName string }
	}
	f.Want(f.List(rcv, f.h.List, "queue=mine&status=UNDER_REVIEW&search=foods&countrySlug=zz-review"), 200, "").Into(t, &l)
	if l.Total != 1 || l.Applications[0].ID != id || l.Applications[0].AssignedReviewerName == "" {
		t.Fatalf("mine: %+v", l)
	}
	if csv := f.List(rcv, f.h.Export, ""); csv.Status != 200 || !strings.Contains(string(csv.Data), "ZZ Foods 30001") {
		t.Fatalf("export: %s", csv.Data)
	}
}

func TestOverrides(t *testing.T) {
	f := setup(t, testdb.Tx(t))
	in := iam.CountryScope(f.Country)
	id, _ := f.submitted("40001", "PENDING")
	a := f.Admin(in, reviewer...)
	f.Want(f.As(a, f.e.Claim, id, ""), 200, "")
	f.Exec(`UPDATE "MerchantDocument" SET "status" = 'APPROVED' WHERE "applicationId" = $1 AND "documentTypeId" = $2`, id, f.Critical)
	over := `{"overrides":[{"code":"DOCUMENT_` + f.Medium + `","justification":"Certified copy seen in person"},{"code":"DOCUMENT_` + f.Critical + `","justification":"Certified copy seen in person"}]}`
	f.Want(f.As(a, f.e.Approve, id, over), 403, "OVERRIDE_NOT_ALLOWED")
	a.Keys = with(reviewer, iam.PermMerchantsApplicationsOverride)
	f.Exec(`UPDATE "MerchantDocument" SET "status" = 'PENDING' WHERE "applicationId" = $1`, id)
	f.Want(f.As(a, f.e.Approve, id, over), 400, "DOCUMENTS_NOT_APPROVED") // critical: never
	f.Exec(`UPDATE "MerchantDocument" SET "status" = 'APPROVED' WHERE "applicationId" = $1 AND "documentTypeId" = $2`, id, f.Critical)
	f.Want(f.As(a, f.e.Approve, id, `{"overrides":[{"code":"DOCUMENT_`+f.Medium+`","justification":"no"}]}`), 400, "VALIDATION_ERROR")
	f.Want(f.As(a, f.e.Approve, id, over), 200, "")
	if n := f.Count(`SELECT count(*) FROM "ReviewDecision" d JOIN "ReviewCase" c ON c."id" = d."caseId"
		WHERE c."merchantApplicationId" = $1 AND d."kind" = 'APPROVED' AND jsonb_array_length(d."overrides") = 1`, id); n != 1 {
		t.Fatal("override not recorded")
	}
}

func TestHighRiskNeedsTwoPeopleAndABanIsNotBypassed(t *testing.T) {
	f := setup(t, testdb.Tx(t))
	in := iam.CountryScope(f.Country)
	senior := with(reviewer, iam.PermMerchantsApplicationsApproveHighRisk, iam.PermMerchantsApplicationsOverride)
	a := f.Admin(in, reviewer...)

	// A contact of a banned merchant, under a new login: reviewed, never auto-rejected.
	banned, _ := f.Merchant(f.Country)
	f.Exec(`UPDATE "MerchantAccount" SET "status" = 'BANNED', "bannedAt" = now(), "banReason" = 'x', "companyRegNumber" = 'BAN-77', "ownerPhone" = '+254 700 050001' WHERE "id" = $1`, banned)
	id, _ := f.submitted("50001", "APPROVED")
	if r := f.One(`SELECT "riskLevel"::text FROM "ReviewCase" WHERE "merchantApplicationId" = $1`, id); r != "HIGH" {
		t.Fatalf("risk: %s", r)
	}
	f.Want(f.As(a, f.e.Claim, id, ""), 200, "")
	why := `{"overrides":[{"code":"BAN_MATCH_UNRESOLVED","justification":"The number was reissued by the carrier"}]}`
	f.Want(f.As(a, f.e.Approve, id, ""), 409, "BAN_MATCH_UNRESOLVED")
	a.Keys = senior
	f.Want(f.As(a, f.e.Approve, id, why), 409, "NO_SENIOR_APPROVER")
	b, junior := f.Admin(in, senior...), f.Admin(in, reviewer...)
	f.Want(f.As(a, f.e.Approve, id, why), 200, "")
	if s := f.status(id); s != "UNDER_REVIEW" || f.Count(`SELECT count(*) FROM "MerchantAccount" WHERE "applicationId" = $1`, id) != 0 {
		t.Fatalf("one person approved a high-risk application: %s", s)
	}
	f.Want(f.As(a, f.e.Claim, id, ""), 403, "RECOMMENDED_BY_YOU")
	f.Want(f.As(junior, f.e.Claim, id, ""), 403, "SENIOR_APPROVER_ONLY")
	f.Want(f.As(junior, f.e.Reassign, id, `{"targetAdminId":"`+a.ID+`"}`), 400, "TARGET_IS_RECOMMENDER")
	f.Want(f.As(b, f.e.Claim, id, ""), 200, "")
	f.Want(f.As(b, f.e.Approve, id, why), 200, "")
	if n := f.Count(`SELECT count(*) FROM "ReviewDecision" WHERE "kind" = 'APPROVED' AND "firstApproverAdminId" = $1 AND "decidedByAdminId" = $2`, a.ID, b.ID); n != 1 {
		t.Fatal("two-person approval not recorded")
	}

	// The same registered business, new login and email: held until the ban is overturned.
	user := f.User()
	id2 := f.draft(user, "50002", "APPROVED")
	f.Want(f.By(user, f.h.Update, `{"registrationNumber":"ban 77"}`), 200, "")
	f.Want(f.By(user, f.h.Submit, ""), 200, "")
	f.Want(f.As(a, f.e.Claim, id2, ""), 200, "")
	f.Want(f.As(a, f.e.Approve, id2, why), 409, "BANNED_BUSINESS")
	f.Exec(`INSERT INTO "MerchantAppeal" ("merchantId","subjectType","reason","status","createdByAdminId","resolvedAt") VALUES ($1,'ACCOUNT_BAN','r','OVERTURNED',$2,now())`, banned, b.ID)
	f.Want(f.As(a, f.e.Approve, id2, ""), 200, "") // still high-risk: recommended
	f.Want(f.As(b, f.e.Claim, id2, ""), 200, "")
	f.Want(f.As(b, f.e.Approve, id2, ""), 200, "")
	if s := f.One(`SELECT "status"::text FROM "MerchantAccount" WHERE "id" = $1`, banned); s != "BANNED" {
		t.Fatalf("the ban was reversed: %s", s)
	}
}

func TestOverturnedRejectionStartsALinkedApplication(t *testing.T) {
	f := setup(t, testdb.Tx(t))
	a := f.Admin(iam.CountryScope(f.Country), reviewer...)
	id, user := f.submitted("60001", "PENDING")
	f.Want(f.As(a, f.e.Claim, id, ""), 200, "")
	f.Exec(`INSERT INTO "AdminActionReason" ("code","label","description","appliesTo","isActive") VALUES
		('ZZ_REJ','Fake','We could not verify it.',ARRAY['merchant_application.rejected'],true),('ZZ_REV','Fix','Fix it.',ARRAY['merchant_application.needs_revision'],true)`)
	f.Want(f.As(a, f.e.Reject, id, `{"reasonCode":"ZZ_REV"}`), 400, "REASON_NOT_APPLICABLE")
	f.Want(f.As(a, f.e.Reject, id, `{"reasonCode":"NOPE"}`), 400, "INVALID_REASON_CODE")
	f.Want(f.As(a, f.e.Reject, id, `{"reasonCode":"ZZ_REJ"}`), 200, "")
	if m := f.One(`SELECT "rejectionReason" FROM "MerchantApplication" WHERE "id" = $1`, id); m != "We could not verify it." {
		t.Fatal(m)
	}
	appeal := f.One(`INSERT INTO "MerchantAppeal" ("applicationId","subjectType","reason","status","createdByAdminId","resolvedAt") VALUES ($1,'APPLICATION_REJECTION','r','OVERTURNED',$2,now()) RETURNING "id"`, id, a.ID)
	if s := f.status(id); s != "REJECTED" {
		t.Fatalf("reopened: %s", s)
	}
	var n struct{ ID, AppealID, PreviousApplicationID, LegalBusinessName, Status string }
	f.Want(f.By(user, f.h.Create, `{"countryId":"`+f.Country+`","merchantTypeId":"`+f.Type+`"}`), 201, "").Into(t, &n)
	if n.AppealID != appeal || n.PreviousApplicationID != id || n.LegalBusinessName != "ZZ Foods 60001" || n.Status != "DRAFT" {
		t.Fatalf("%+v", n)
	}
}

// On a committed database: one decision wins, whole; the rest change nothing.
func TestConcurrentDecisionsHaveOneWinner(t *testing.T) {
	f := setup(t, testdb.Throwaway(t))
	f.e.Now, f.h.Now, f.e.Kind.(*Kind).Now = nil, nil, nil
	in := iam.CountryScope(f.Country)
	a, b := f.Admin(in, reviewer...), f.Admin(in, reviewer...)
	race := func(fs ...func() reviewtest.Reply) (won int) {
		var wg sync.WaitGroup
		out := make([]reviewtest.Reply, len(fs))
		for i, fn := range fs {
			wg.Add(1)
			go func() { defer wg.Done(); out[i] = fn() }()
		}
		wg.Wait()
		for _, r := range out {
			if r.Status == 200 {
				won++
			} else if r.Status >= 500 {
				t.Errorf("%d %s %s", r.Status, r.Code, r.Msg)
			}
		}
		return won
	}
	for i := range 4 {
		n := fmt.Sprintf("7000%d", i)
		id, _ := f.submitted(n, "APPROVED")
		if w := race(func() reviewtest.Reply { return f.As(a, f.e.Claim, id, "") }, func() reviewtest.Reply { return f.As(b, f.e.Claim, id, "") }); w != 1 {
			t.Fatalf("claims won: %d", w)
		}
		who := a
		if f.One(`SELECT "assignedReviewerId" FROM "ReviewCase" WHERE "merchantApplicationId" = $1`, id) == b.ID {
			who = b
		}
		approve := func() reviewtest.Reply { return f.As(who, f.e.Approve, id, "") }
		reject := func() reviewtest.Reply {
			return f.As(who, f.e.Reject, id, `{"reasonCode":"OTHER","rejectionReason":"Decided at the same moment."}`)
		}
		if w := race(approve, reject, approve, reject); w != 1 {
			t.Fatalf("decisions won: %d", w)
		}
		want := 0
		if f.status(id) == "APPROVED" {
			want = 1
		}
		if n := f.Count(`SELECT count(*) FROM "MerchantAccount" WHERE "applicationId" = $1`, id); n != want {
			t.Fatalf("accounts: %d want %d", n, want)
		}
		if n := f.Count(`SELECT count(*) FROM "ReviewDecision" d JOIN "ReviewCase" c ON c."id" = d."caseId" WHERE c."merchantApplicationId" = $1`, id); n != 1 {
			t.Fatalf("decisions: %d", n)
		}
	}
	// Two starts by one login make one application.
	u := f.User()
	start := func() reviewtest.Reply {
		return f.By(u, f.h.Create, `{"countryId":"`+f.Country+`","merchantTypeId":"`+f.Type+`"}`)
	}
	race(start, start, start)
	if n := f.Count(`SELECT count(*) FROM "MerchantApplication" WHERE "userId" = $1`, u); n != 1 {
		t.Fatalf("applications: %d", n)
	}
	// An approval that cannot finish leaves nothing behind.
	id, user := f.submitted("70009", "APPROVED")
	f.Want(f.As(a, f.e.Claim, id, ""), 200, "")
	m, _ := f.Merchant(f.Elsewhere)
	f.Exec(`INSERT INTO "MerchantMember" ("merchantId","merchantUserId","role","status","outletScope","joinedAt") VALUES ($1,$2,'STAFF','ACTIVE','ALL',now())`, m, user)
	if r := f.As(a, f.e.Approve, id, ""); r.Status != 409 {
		t.Fatalf("%d %s", r.Status, r.Code)
	}
	if n := f.Count(`SELECT count(*) FROM "MerchantAccount" WHERE "applicationId" = $1`, id); n != 0 || f.status(id) != "UNDER_REVIEW" {
		t.Fatalf("partial approval: %d %s", n, f.status(id))
	}
}
