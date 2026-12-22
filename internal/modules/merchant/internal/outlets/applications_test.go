package outlets

import (
	"context"
	"sync"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/review"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/reviewtest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
)

type appFx struct {
	*reviewtest.Fx
	h              *Applications
	e              *review.Engine
	geo            *regGeo
	format, permit string
}

func newAppFx(t *testing.T, db store.TxDB) *appFx {
	f := reviewtest.New(t, db)
	g := &regGeo{allowed: true}
	k := &Kind{Reg: &Registration{Store: f.Store, Geography: g, Clearance: complianceClearance{f.Docs.C}, Now: f.Now}, Documents: f.Docs}
	out := &appFx{Fx: f, geo: g, h: &Applications{Kind: k, Admins: f.Admins}, e: &review.Engine{Store: f.Store, Kind: k, Admins: f.Admins, Now: f.Now}}
	out.format = f.One(`INSERT INTO "OperatingFormat" ("code","name") VALUES ('ZZ_KITCHEN','ZZ Kitchen') RETURNING "id"`)
	f.Exec(`INSERT INTO "OperatingFormatCountry" ("operatingFormatId","countryId","status") VALUES ($1,$2,'ACTIVE')`, out.format, f.Country)
	out.permit = f.DocType("OUTLET", "CRITICAL", true)
	return out
}

var outletReviewer = []iam.PermissionKey{iam.PermMerchantsOutletApplicationsRead, iam.PermMerchantsOutletApplicationsReview, iam.PermMerchantsOutletApplicationsApprove,
	iam.PermMerchantsOutletApplicationsReject, iam.PermMerchantsOutletApplicationsClaim, iam.PermMerchantsOutletApplicationsEscalate}

func (f *appFx) body(extra string) string {
	b := `{"name":"Westlands","operatingFormatId":"` + f.format + `","addressLine1":"1 Road","cityId":"` + f.City + `","latitude":-1.2,"longitude":36.8`
	if extra != "" {
		b += "," + extra
	}
	return b + "}"
}

func (f *appFx) upload(app, status string) {
	f.Exec(`INSERT INTO "OutletDocument" ("outletApplicationId","documentTypeId","storageKey","status") VALUES ($1,$2,$3,$4)`, app, f.permit, "k/"+app, status)
}

func (f *appFx) submitted(user, merchant, extra, docs string) string {
	f.T.Helper()
	var a struct{ ID string }
	f.Want(f.For(user, merchant, f.h.Create, "", f.body(extra)), 201, "").Into(f.T, &a)
	f.upload(a.ID, docs)
	f.Want(f.For(user, merchant, f.h.Submit, a.ID, ""), 200, "")
	return a.ID
}

func (f *appFx) approve(a *reviewtest.Admin, id string) string {
	f.T.Helper()
	f.Want(f.As(a, f.e.Claim, id, ""), 200, "")
	f.Want(f.As(a, f.e.Approve, id, f.Reviewed(id, "")), 200, "")
	return f.One(`SELECT "outletId" FROM "OutletApplication" WHERE "id" = $1 AND "status" = 'APPROVED'`, id)
}

func TestOutletApplicationToOutlet(t *testing.T) {
	f := newAppFx(t, testdb.Tx(t))
	m, user := f.Merchant(f.Country)
	rev := f.Admin(iam.CountryScope(f.Country), outletReviewer...)

	id := f.submitted(user, m, "", "PENDING")
	if n := f.Count(`SELECT count(*) FROM "Outlet" WHERE "merchantId" = $1`, m); n != 0 {
		t.Fatalf("an outlet exists before approval: %d", n)
	}
	f.Want(f.For(user, m, f.h.Update, id, `{"name":"x"}`), 403, "APPLICATION_NOT_EDITABLE")
	f.Want(f.As(rev, f.e.Claim, id, ""), 200, "")
	f.Want(f.As(rev, f.e.Approve, id, f.Reviewed(id, "")), 400, "DOCUMENTS_NOT_APPROVED")
	f.Want(f.As(rev, f.e.RequestRevision, id, f.Reviewed(id, `{"reasonCode":"OTHER","revisionNotes":"The pin is in the wrong place.","items":[{"target":"FIELD","field":"location","message":"Move it"}]}`)), 200, "")
	f.Want(f.For(user, m, f.h.Update, id, `{"latitude":-1.25}`), 200, "")
	f.Want(f.For(user, m, f.h.Submit, id, ""), 200, "")
	f.Want(f.As(rev, f.e.Start, id, ""), 200, "")
	f.Exec(`UPDATE "OutletDocument" SET "status" = 'APPROVED' WHERE "outletApplicationId" = $1`, id)

	// What stopped being true since the submission stops the approval.
	f.geo.allowed, f.geo.reasons = false, []string{"OUTSIDE_MARKETPLACE_AREA"}
	if r := f.As(rev, f.e.Approve, id, f.Reviewed(id, "")); r.Status < 400 || r.Status >= 500 {
		t.Fatalf("approved outside the marketplace: %d", r.Status)
	}
	f.geo.allowed = true
	f.Exec(`UPDATE "MerchantAccount" SET "status" = 'SUSPENDED' WHERE "id" = $1`, m)
	if r := f.As(rev, f.e.Approve, id, f.Reviewed(id, "")); r.Status < 400 || r.Status >= 500 {
		t.Fatalf("approved for a suspended merchant: %d", r.Status)
	}
	f.Exec(`UPDATE "MerchantAccount" SET "status" = 'ACTIVE' WHERE "id" = $1`, m)
	if n := f.Count(`SELECT count(*) FROM "Outlet" WHERE "merchantId" = $1`, m); n != 0 {
		t.Fatalf("a refused approval wrote %d outlets", n)
	}

	f.Want(f.As(rev, f.e.Approve, id, f.Reviewed(id, "")), 200, "")
	o := f.One(`SELECT "outletId" FROM "OutletApplication" WHERE "id" = $1`, id)
	// Approved is not trading: it waits for activation, with its documents and
	// the clearance Compliance decided from them.
	if s := f.One(`SELECT concat_ws('/', "status", "clearanceStatus", "isMainOutlet", "latitude", "operatingFormatId" = $2, "activatedAt") FROM "Outlet" WHERE "id" = $1`, o, f.format); s != "PENDING_ACTIVATION/CLEARED/t/-1.25/t" {
		t.Fatalf("outlet: %s", s)
	}
	if n := f.Count(`SELECT count(*) FROM "OutletDocument" WHERE "outletId" = $1 AND "outletApplicationId" = $2`, o, id); n != 1 {
		t.Fatalf("documents: %d", n)
	}
	if n := f.Count(`SELECT count(*) FROM "ReviewSubmission" s JOIN "ReviewCase" c ON c."id" = s."caseId" WHERE c."outletApplicationId" = $1`, id); n != 2 {
		t.Fatalf("rounds: %d", n)
	}
	// Name, place and language flags are detected at approval and never refuse it.
	o2 := f.approve(rev, f.submitted(user, m, `"name":"WESTLANDS","latitude":-1.25001,"longitude":36.80001,"bio":"shit food"`, "APPROVED"))
	if s := f.One(`SELECT "reviewStatus"||'/'||array_to_string("flagReasons", ',')||'/'||"isMainOutlet" FROM "Outlet" WHERE "id" = $1`, o2); s != "FLAGGED/INAPPROPRIATE_DESCRIPTION,DUPLICATE_NAME_IN_CITY,DUPLICATE_COORDINATES/false" {
		t.Fatalf("flags: %s", s)
	}
	for _, x := range []string{o, o2} {
		if n := f.Count(`SELECT count(*) FROM "AuditLog" WHERE "action" = 'outlet.created' AND "entityId" = $1`, x); n != 1 {
			t.Fatalf("audit: %d", n)
		}
		if n := f.Count(`SELECT count(*) FROM "OutboxMessage" WHERE "topic" = 'merchant.outlet.changed' AND "key" = $1`, x); n != 1 {
			t.Fatalf("event: %d", n)
		}
	}
	f.Want(f.List(rev, f.h.Queue, "status=APPROVED"), 200, "")
	f.Want(f.As(rev, f.e.Get, id, ""), 200, "")
}

func TestOutletApplicationRefusals(t *testing.T) {
	f := newAppFx(t, testdb.Tx(t))
	m, user := f.Merchant(f.Country)
	other, otherUser := f.Merchant(f.Country)
	create := func(b string) reviewtest.Reply { return f.For(user, m, f.h.Create, "", b) }
	f.Want(create(f.body(`"deliveryRadius":0.1`)), 400, "TOO_SMALL")
	f.Want(create(f.body(`"deliveryRadius":99`)), 400, "TOO_LARGE")
	f.Want(create(f.body(`"operatingFormatId":"nope"`)), 422, "OPERATING_FORMAT_NOT_AVAILABLE")
	foreign := f.One(`INSERT INTO "City" ("name","countryId","status") VALUES ('ZZ Foreign',$1,'ACTIVE') RETURNING "id"`, f.Elsewhere)
	f.Want(create(f.body(`"cityId":"`+foreign+`"`)), 400, "CITY_COUNTRY_MISMATCH")
	closed := f.One(`INSERT INTO "City" ("name","countryId","status") VALUES ('ZZ Closed',$1,'INACTIVE') RETURNING "id"`, f.Country)
	f.Want(create(f.body(`"cityId":"`+closed+`"`)), 400, "CITY_INACTIVE")
	f.Want(create(f.body(`"cityId":"nope"`)), 404, "NOT_FOUND")

	var a struct{ ID string }
	f.Want(create(`{"name":"Karen"}`), 201, "").Into(t, &a)
	f.Want(f.For(user, m, f.h.Submit, a.ID, ""), 400, "APPLICATION_INCOMPLETE")
	f.Want(f.For(user, m, f.h.Update, a.ID, f.body("")), 200, "")
	f.Want(f.For(user, m, f.h.Submit, a.ID, ""), 400, "MISSING_REQUIRED_DOCUMENTS")
	f.upload(a.ID, "PENDING")
	// Geography refuses with its strongest reason; unreachable is 503, never allowed.
	f.geo.allowed, f.geo.reasons = false, []string{"OUTSIDE_MARKETPLACE_AREA", "REGISTRATION_CLOSED"}
	f.Want(f.For(user, m, f.h.Submit, a.ID, ""), 422, "OUTSIDE_MARKETPLACE_AREA")
	f.geo.err = context.DeadlineExceeded
	f.Want(f.For(user, m, f.h.Submit, a.ID, ""), 503, "GEOGRAPHY_UNAVAILABLE")
	f.geo.err, f.geo.allowed = nil, true
	// A country that withdrew the format since it was chosen.
	f.Exec(`UPDATE "OperatingFormatCountry" SET "status" = 'INACTIVE' WHERE "operatingFormatId" = $1`, f.format)
	f.Want(f.For(user, m, f.h.Submit, a.ID, ""), 422, "OPERATING_FORMAT_NOT_AVAILABLE")
	f.Exec(`UPDATE "OperatingFormatCountry" SET "status" = 'ACTIVE' WHERE "operatingFormatId" = $1`, f.format)

	// Another merchant's application does not exist.
	for _, h := range []func(string) reviewtest.Reply{
		func(id string) reviewtest.Reply { return f.For(otherUser, other, f.h.Get, id, "") },
		func(id string) reviewtest.Reply { return f.For(otherUser, other, f.h.Update, id, `{}`) },
		func(id string) reviewtest.Reply { return f.For(otherUser, other, f.h.Submit, id, "") },
		func(id string) reviewtest.Reply { return f.For(otherUser, other, f.h.Withdraw, id, "") },
	} {
		f.Want(h(a.ID), 404, "NOT_FOUND")
	}
	f.Want(f.For(user, m, f.h.Submit, a.ID, ""), 200, "")
	// Outside the reviewer's country, or a market reviewer, neither.
	for _, s := range []iam.Scope{iam.CountryScope(f.Elsewhere), iam.MarketScope("area", f.Country), iam.NoScope} {
		f.Want(f.As(f.Admin(s, outletReviewer...), f.e.Claim, a.ID, ""), 404, "NOT_FOUND")
	}
	f.Want(f.For(user, m, f.h.Withdraw, a.ID, ""), 200, "")
	f.Want(f.For(user, m, f.h.Withdraw, a.ID, ""), 409, "APPLICATION_NOT_WITHDRAWABLE")
	f.Exec(`UPDATE "MerchantAccount" SET "status" = 'SUSPENDED' WHERE "id" = $1`, m)
	f.Want(create(f.body("")), 403, "ACCOUNT_INACTIVE")
}

func TestReassessmentReopensWithTwoPeople(t *testing.T) {
	f := newAppFx(t, testdb.Tx(t))
	m, user := f.Merchant(f.Country)
	in := iam.CountryScope(f.Country)
	rev := f.Admin(in, outletReviewer...)
	senior := f.Admin(in, append([]iam.PermissionKey{iam.PermMerchantsOutletApplicationsReceiveEscalation, iam.PermMerchantsOutletApplicationsApproveHighRisk}, outletReviewer...)...)
	o := f.approve(rev, f.submitted(user, m, "", "APPROVED"))
	f.Want(f.For(user, m, f.h.Create, "", `{"outletId":"`+o+`"}`), 409, "OUTLET_NOT_DECOMMISSIONED")
	f.Exec(`UPDATE "Outlet" SET "status" = 'DECOMMISSIONED', "decommissionedAt" = now(), "decommissionReason" = 'closed', "isMainOutlet" = false WHERE "id" = $1`, o)
	var a struct{ ID, Name, Kind string }
	f.Want(f.For(user, m, f.h.Create, "", `{"outletId":"`+o+`"}`), 201, "").Into(t, &a)
	if a.Name != "Westlands" || a.Kind != "REASSESSMENT" {
		t.Fatalf("not prefilled: %+v", a)
	}
	f.Want(f.For(user, m, f.h.Submit, a.ID, ""), 200, "") // the outlet's approved permit still stands
	f.upload(a.ID, "APPROVED")                            // a newer permit replaces it, at approval
	f.Want(f.As(rev, f.e.Claim, a.ID, ""), 200, "")
	f.Want(f.As(rev, f.e.Approve, a.ID, f.Reviewed(a.ID, "")), 200, "")
	if s := f.One(`SELECT "status"::text FROM "Outlet" WHERE "id" = $1`, o); s != "DECOMMISSIONED" {
		t.Fatalf("one reviewer reopened it: %s", s)
	}
	f.Want(f.As(senior, f.e.Claim, a.ID, ""), 200, "")
	f.Want(f.As(senior, f.e.Approve, a.ID, f.Reviewed(a.ID, "")), 200, "")
	if s := f.One(`SELECT concat_ws('/', "status", "clearanceStatus", "isMainOutlet", "decommissionedAt", "activatedAt") FROM "Outlet" WHERE "id" = $1`, o); s != "PENDING_ACTIVATION/CLEARED/t" {
		t.Fatalf("reopened: %s", s)
	}
	if s := f.One(`SELECT string_agg("status"::text, ',' ORDER BY "submittedAt", "status") FROM "OutletDocument" WHERE "outletId" = $1`, o); s != "APPROVED,SUPERSEDED" && s != "SUPERSEDED,APPROVED" {
		t.Fatalf("documents: %s", s)
	}
}

type outletReview struct {
	Matches []review.Match
	Review  struct {
		RiskLevel   string
		RiskReasons []string
		Submissions []struct{ RiskMatches []review.Match }
	}
}

func (f *appFx) review(a *reviewtest.Admin, id string) (out outletReview) {
	f.T.Helper()
	f.Want(f.As(a, f.e.Get, id, ""), 200, "").Into(f.T, &out)
	return out
}

// What the merchant closed or was refused does not come back as a "new" outlet
// past one reviewer, and is never refused for it either.
func TestOutletResemblingAClosedOneNeedsTwoPeople(t *testing.T) {
	f := newAppFx(t, testdb.Tx(t))
	m, user := f.Merchant(f.Country)
	in := iam.CountryScope(f.Country)
	rev := f.Admin(in, outletReviewer...)
	senior := f.Admin(in, append([]iam.PermissionKey{iam.PermMerchantsOutletApplicationsApproveHighRisk}, outletReviewer...)...)
	closed := f.approve(rev, f.submitted(user, m, "", "APPROVED"))
	f.Exec(`UPDATE "Outlet" SET "status" = 'DECOMMISSIONED', "decommissionedAt" = now(), "decommissionReason" = 'closed', "isMainOutlet" = false WHERE "id" = $1`, closed)
	rejected := f.submitted(user, m, `"name":"Karen Kitchen","addressLine1":"9 Hill Lane","latitude":-1.3,"longitude":36.7`, "APPROVED")
	f.Want(f.As(rev, f.e.Claim, rejected, ""), 200, "")
	f.Want(f.As(rev, f.e.Reject, rejected, f.Reviewed(rejected, `{"reasonCode":"OTHER","rejectionReason":"The kitchen failed the visit."}`)), 200, "")

	for _, c := range []struct{ name, body, kind, id, on string }{
		{"the same place under a new name", `"name":"Fresh Start","addressLine1":"Another Street 4","latitude":-1.201,"longitude":36.801`, matchDecommissioned, closed, "LOCATION"},
		{"the same name across town", `"name":" west-LANDS ","addressLine1":"Another Street 4","latitude":-1.4,"longitude":36.9`, matchDecommissioned, closed, "NAME"},
		{"a refused place", `"name":"Fresh Start","addressLine1":"Another Street 4","latitude":-1.3,"longitude":36.7005`, matchRejected, rejected, "LOCATION"},
		{"a refused name", `"name":"KAREN kitchen.","addressLine1":"Another Street 4","latitude":-1.4,"longitude":36.9`, matchRejected, rejected, "NAME"},
		{"a refused address", `"name":"Fresh Start","addressLine1":"9, hill lane","latitude":-1.4,"longitude":36.9`, matchRejected, rejected, "ADDRESS"},
	} {
		id := f.submitted(user, m, c.body, "APPROVED")
		d := f.review(rev, id)
		if len(d.Matches) != 1 || d.Matches[0].Kind != c.kind || d.Matches[0].ID != c.id || len(d.Matches[0].On) != 1 || d.Matches[0].On[0] != c.on {
			t.Fatalf("%s: %+v", c.name, d.Matches)
		}
		if d.Matches[0].Strong != (c.on == "LOCATION") || d.Review.RiskLevel != "HIGH" || len(d.Review.RiskReasons) != 1 || d.Review.RiskReasons[0] != c.kind ||
			len(d.Review.Submissions[0].RiskMatches) != 1 {
			t.Fatalf("%s: %+v", c.name, d.Review)
		}
		f.Want(f.As(rev, f.e.Claim, id, ""), 200, "")
		f.Want(f.As(rev, f.e.Approve, id, f.Reviewed(id, "")), 200, "")
		if n := f.Count(`SELECT count(*) FROM "OutletApplication" WHERE "id" = $1 AND "status" = 'UNDER_REVIEW' AND "outletId" IS NULL`, id); n != 1 {
			t.Fatalf("%s: one person approved it", c.name)
		}
		f.Want(f.As(rev, f.e.Claim, id, ""), 403, "RECOMMENDED_BY_YOU")
		f.Want(f.As(senior, f.e.Claim, id, ""), 200, "")
		if c.on == "NAME" && c.kind == matchDecommissioned {
			f.Want(f.As(senior, f.e.Approve, id, f.Reviewed(id, "")), 200, "") // a match is a question, not a refusal
			f.Exec(`UPDATE "Outlet" SET "name" = 'Moved' WHERE "id" = (SELECT "outletId" FROM "OutletApplication" WHERE "id" = $1)`, id)
		} else {
			f.Exec(`UPDATE "OutletApplication" SET "status" = 'WITHDRAWN', "withdrawnAt" = now() WHERE "id" = $1`, id)
		}
	}

	// Another merchant's closed outlet, or this one's far away, is no match.
	other, otherUser := f.Merchant(f.Country)
	for _, id := range []string{f.submitted(otherUser, other, "", "APPROVED"),
		f.submitted(user, m, `"name":"Fresh Start","addressLine1":"Another Street 4","latitude":-1.4,"longitude":36.9`, "APPROVED")} {
		if d := f.review(rev, id); len(d.Matches) != 0 || d.Review.RiskLevel != "STANDARD" {
			t.Fatalf("matched: %+v", d)
		}
	}
}

// The checks run again at approval: what was closed after the submission counts.
func TestOutletMatchFoundAtApproval(t *testing.T) {
	f := newAppFx(t, testdb.Tx(t))
	m, user := f.Merchant(f.Country)
	in := iam.CountryScope(f.Country)
	rev := f.Admin(in, outletReviewer...)
	open := f.approve(rev, f.submitted(user, m, "", "APPROVED"))
	id := f.submitted(user, m, `"name":"Second"`, "APPROVED")
	if d := f.review(rev, id); len(d.Matches) != 0 || d.Review.RiskLevel != "STANDARD" {
		t.Fatalf("a trading outlet is not a match: %+v", d)
	}
	f.Want(f.As(rev, f.e.Claim, id, ""), 200, "")
	f.Exec(`UPDATE "Outlet" SET "status" = 'DECOMMISSIONED', "decommissionedAt" = now(), "decommissionReason" = 'closed', "isMainOutlet" = false WHERE "id" = $1`, open)
	f.Want(f.As(rev, f.e.Approve, id, f.Reviewed(id, "")), 409, "NO_SENIOR_APPROVER")
	senior := f.Admin(in, append([]iam.PermissionKey{iam.PermMerchantsOutletApplicationsApproveHighRisk}, outletReviewer...)...)
	f.Want(f.As(rev, f.e.Approve, id, f.Reviewed(id, "")), 200, "")
	if d := f.review(rev, id); d.Review.RiskLevel != "HIGH" || len(d.Matches) != 1 {
		t.Fatalf("not raised at approval: %+v", d)
	}
	f.Want(f.As(senior, f.e.Claim, id, ""), 200, "")
	f.Want(f.As(senior, f.e.Approve, id, f.Reviewed(id, "")), 200, "")
	if n := f.Count(`SELECT count(*) FROM "ReviewDecision" WHERE "kind" = 'APPROVED' AND "riskLevel" = 'HIGH' AND "firstApproverAdminId" = $1 AND "decidedByAdminId" = $2`, rev.ID, senior.ID); n != 1 {
		t.Fatal("two-person approval not recorded")
	}
}

func TestConcurrentOutletApprovalsMakeOneOutlet(t *testing.T) {
	f := newAppFx(t, testdb.Throwaway(t))
	m, user := f.Merchant(f.Country)
	rev := f.Admin(iam.CountryScope(f.Country), outletReviewer...)
	id := f.submitted(user, m, "", "APPROVED")
	f.Want(f.As(rev, f.e.Claim, id, ""), 200, "")
	f.e.Now, f.h.Kind.Reg.Now = nil, nil // Fx.Now is not for concurrent use
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Go(func() { codes[i] = f.As(rev, f.e.Approve, id, f.Reviewed(id, "")).Status })
	}
	wg.Wait()
	ok := 0
	for _, c := range codes {
		if c == 200 {
			ok++
		}
	}
	if n := f.Count(`SELECT count(*) FROM "Outlet" WHERE "merchantId" = $1`, m); ok != 1 || n != 1 {
		t.Fatalf("%v made %d outlets", codes, n)
	}
}

func TestInspectionRequiredWhereTheCountrySaysAll(t *testing.T) {
	f := newFixture(t)
	insp := &fakeInspections{}
	f.h.Inspections = insp
	o := f.outlet("PENDING_ACTIVATION")
	f.one(`UPDATE "Country" SET "outletInspectionPolicy" = 'ALL' WHERE "id" = $1 RETURNING "id"`, f.country)
	r := f.call(iam.GlobalScope, f.h.Activate, o, "")
	if r.Status != 409 || len(r.Errors) != 1 || r.Errors[0].Message != "INSPECTION_REQUIRED" {
		t.Fatalf("%+v", r)
	}
	insp.err = context.DeadlineExceeded
	want(t, f.call(iam.GlobalScope, f.h.Activate, o, ""), 503, "CLEARANCE_UNAVAILABLE")
	insp.err, insp.ok = nil, true
	want(t, f.call(iam.GlobalScope, f.h.Activate, o, ""), 200, "")
}
