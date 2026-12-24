package app

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// apply starts a merchant application with its details filled in.
func (f *cfx) apply() (who, string) {
	f.t.Helper()
	u := f.user()
	a := f.want(f.call(u, "POST", mer+"/application", map[string]any{"countryId": f.country, "merchantTypeId": f.mtype}), 201, "")
	n := "7" + strings.Repeat("0", 3) + string(rune('0'+f.seq()%10))
	f.want(f.call(u, "PATCH", mer+"/application", map[string]any{"legalBusinessName": "ZZ Foods " + n, "registrationNumber": "REG-" + n, "taxId": "TAX-" + n,
		"businessEmail": "foods-" + n + "@example.test", "businessPhone": "+2547000" + n, "ownerFirstName": "A", "ownerLastName": "B", "businessAddress": "1 Road"}), 200, "")
	return u, a.data["id"].(string)
}

// An application is judged by what was asked for when it was sent, whatever
// the rules say afterwards, until an admin re-evaluates it and says why.
func TestApplicationRequirementsAreFrozen(t *testing.T) {
	f := newCfx(t)
	licence := f.rule("MERCHANT", "RESTRICT_ORDERS", nil)
	note := f.rule("MERCHANT", "WARN", map[string]any{"isRequired": false})
	u, app := f.apply()
	reviewer := f.admin(f.country, iam.PermMerchantsApplicationsRead, iam.PermMerchantsApplicationsClaim, iam.PermMerchantsApplicationsReview, iam.PermMerchantsApplicationsApprove)
	other := f.admin(f.country, iam.PermMerchantsApplicationsRead, iam.PermMerchantsApplicationsReview, iam.PermMerchantsDocumentsReview)
	senior := f.admin(f.country, iam.PermMerchantsApplicationsRead, iam.PermMerchantsApplicationsReevaluateRequirements)
	docs := mer + "/documents"

	f.want(f.call(u, "POST", mer+"/application/submit", nil), 400, "MISSING_REQUIRED_DOCUMENTS")
	r := f.want(f.upload(u, docs, licence, pdf("draft"), nil), 200, "")
	// Nobody has seen a draft's document: replacing it leaves nothing behind.
	r2 := f.want(f.upload(u, docs, licence, pdf("draft 2"), nil), 200, "")
	if f.count(`SELECT count(*)::int FROM "MerchantDocument"`) != 1 || f.files.keys("evidence/") != 1 || r.data["id"] == r2.data["id"] {
		t.Fatal("a draft's replaced document was kept")
	}
	doc := r2.data["id"].(string)
	f.want(f.call(u, "POST", mer+"/application/submit", nil), 200, "")
	set := f.one(`SELECT s."requirementSetId" FROM "ReviewSubmission" s JOIN "ReviewCase" c ON c."id"=s."caseId" WHERE c."merchantApplicationId"=$1`, app)
	if n := f.count(`SELECT jsonb_array_length("requirements") FROM "ApplicationRequirementSet" WHERE "id"=$1 AND "merchantApplicationId"=$2 AND "reason"='SUBMISSION'`, set, app); n != 2 {
		t.Fatalf("the set holds %d requirements: optional ones and those with no document belong in it", n)
	}
	if r := f.call(u, "POST", docs+"/presign", map[string]any{"documentTypeId": note, "fileType": "application/pdf", "fileSize": 1000}); r.status < 400 {
		t.Fatal("a submitted application took a document")
	}

	// The rules change under it. It does not notice.
	permit := f.rule("MERCHANT", "RESTRICT_ORDERS", nil)
	asked := func() string {
		return f.want(f.call(reviewer, "GET", erp+"/applications/"+app, nil), 200, "").raw
	}
	if strings.Contains(asked(), permit) {
		t.Fatal("a new rule reached a submitted application")
	}

	// Its documents are decided by whoever is reviewing it.
	decide := func(w who) res {
		return f.call(w, "POST", erp+"/documents/"+doc+"/approve", map[string]any{"version": r2.data["version"]})
	}
	if r := decide(reviewer); r.status < 400 {
		t.Fatal("decided before the review began")
	}
	f.want(f.call(reviewer, "POST", erp+"/applications/"+app+"/claim", nil), 200, "")
	if r := decide(other); r.status != 403 {
		t.Fatalf("another reviewer decided it: %d %s", r.status, r.raw)
	}
	f.want(decide(reviewer), 200, "")
	if f.count(`SELECT count(*)::int FROM "DocumentDecision" WHERE "merchantDocumentId"=$1 AND "reviewSubmissionId" IS NOT NULL`, doc) != 1 {
		t.Fatal("the decision does not name the submission")
	}

	// Re-evaluation: its own permission, a reason, a new set beside the old.
	re := erp + "/applications/" + app + "/reevaluate-requirements"
	if r := f.call(reviewer, "POST", re, map[string]any{"justification": "The law changed last week"}); r.status != 403 {
		t.Fatalf("re-evaluated without the permission: %d", r.status)
	}
	f.want(f.call(senior, "POST", re, map[string]any{"justification": "short"}), 400, "VALIDATION_ERROR")
	f.want(f.call(senior, "POST", re, map[string]any{"justification": "The law changed last week"}), 200, "")
	if n := f.count(`SELECT count(*)::int FROM "ApplicationRequirementSet" WHERE "merchantApplicationId"=$1`, app); n != 2 {
		t.Fatalf("%d sets", n)
	}
	if n := f.count(`SELECT count(*)::int FROM "AuditLog" WHERE "entityId"=$1 AND "adminUserId"=$2 AND "metadata"->>'justification' LIKE 'The law%'`, app, senior.id); n != 1 {
		t.Fatal("the re-evaluation is not audited with who and why")
	}
	if !strings.Contains(asked(), permit) || f.one(`SELECT "status"::text FROM "MerchantApplication" WHERE "id"=$1`, app) != "UNDER_REVIEW" {
		t.Fatal("after re-evaluation the application is not asked for the new document, or it moved")
	}
	sub := func() string {
		return f.one(`SELECT s."id" FROM "ReviewSubmission" s JOIN "ReviewCase" c ON c."id"=s."caseId" WHERE c."merchantApplicationId"=$1 ORDER BY s."round" DESC LIMIT 1`, app)
	}
	f.want(f.call(reviewer, "POST", erp+"/applications/"+app+"/approve", map[string]any{"submissionId": sub()}), 400, "DOCUMENTS_NOT_APPROVED")

	// Sent back for it, sent again: the same set, and the seen document stays.
	f.want(f.call(reviewer, "POST", erp+"/applications/"+app+"/needs-revision", map[string]any{"submissionId": sub(), "reasonCode": "OTHER", "revisionNotes": "Please add the new permit",
		"items": []any{map[string]any{"target": "DOCUMENT", "documentTypeId": permit, "message": "Please add it"}}}), 200, "")
	p := f.want(f.upload(u, docs, permit, pdf("permit"), nil), 200, "")
	f.want(f.call(u, "POST", mer+"/application/submit", nil), 200, "")
	if n := f.count(`SELECT count(*)::int FROM "ApplicationRequirementSet" WHERE "merchantApplicationId"=$1`, app); n != 2 {
		t.Fatalf("a resubmission wrote set %d", n)
	}
	if f.one(`SELECT "status"::text FROM "MerchantApplication" WHERE "id"=$1`, app) == "SUBMITTED" {
		f.want(f.call(reviewer, "POST", erp+"/applications/"+app+"/review", nil), 200, "")
	}
	f.want(f.call(reviewer, "POST", erp+"/documents/"+p.data["id"].(string)+"/approve", map[string]any{"version": p.data["version"]}), 200, "")
	f.want(f.call(reviewer, "POST", erp+"/applications/"+app+"/approve", map[string]any{"submissionId": sub()}), 200, "")
	if n := f.count(`SELECT count(*)::int FROM "MerchantDocument" d JOIN "MerchantAccount" m ON m."id"=d."merchantId" WHERE m."applicationId"=$1 AND d."status"='APPROVED'`, app); n != 2 {
		t.Fatalf("the merchant got %d documents", n)
	}
	if n := f.count(`SELECT count(*)::int FROM "MerchantComplianceWaiver"`); n != 0 {
		t.Fatal("an approval wrote a waiver")
	}
}

// Cases: one per subject and document, taken by one admin; a waiver holds the
// consequence off, never what the law requires, and approves nothing.
func TestCasesAndWaivers(t *testing.T) {
	f := newCfx(t)
	permit := f.rule("OUTLET", "SUSPEND_OUTLET", nil)
	law := f.rule("OUTLET", "RESTRICT_ORDERS", map[string]any{"legallyMandatory": true})
	m := f.merchant()
	o := f.outlet(m.merchant, "ACTIVE")
	keys := []iam.PermissionKey{iam.PermMerchantsComplianceRead, iam.PermMerchantsComplianceClaim, iam.PermMerchantsComplianceManage, iam.PermMerchantsComplianceReassign, iam.PermMerchantsDocumentsReview}
	ann, ben := f.admin(f.country, keys...), f.admin(f.country, keys...)
	foreign := f.admin(f.elsewhere, keys...)
	reviewer := f.admin(f.country, iam.PermMerchantsDocumentsReview)
	c := erp + "/compliance"
	now := time.Now().UTC()
	for range 3 {
		f.settle(o, now)
	}
	id := func(typ string) string {
		return f.one(`SELECT "id" FROM "MerchantComplianceCase" WHERE "documentTypeId"=$1 AND "outletId"=$2 AND "status"<>'RESOLVED'`, typ, o)
	}
	permitCase, lawCase := id(permit), id(law)
	if n := f.count(`SELECT count(*)::int FROM "MerchantComplianceCase"`); n != 2 {
		t.Fatalf("%d cases for two documents", n)
	}

	over := f.want(f.call(ann, "GET", c+"/overview", nil), 200, "")
	if !strings.Contains(over.raw, permitCase) {
		t.Fatalf("overview: %s", over.raw)
	}
	if r := f.want(f.call(foreign, "GET", c+"/overview", nil), 200, ""); strings.Contains(r.raw, permitCase) {
		t.Fatal("another country sees the case")
	}
	if r := f.call(foreign, "GET", c+"/merchant/"+m.merchant, nil); r.status != 404 {
		t.Fatalf("another country opened the merchant: %d", r.status)
	}
	f.want(f.call(foreign, "POST", c+"/cases/claim", map[string]any{"caseId": permitCase}), 404, "NOT_FOUND")

	f.want(f.call(ann, "POST", c+"/cases/claim", map[string]any{"caseId": permitCase}), 200, "")
	if r := f.call(ben, "POST", c+"/cases/claim", map[string]any{"caseId": permitCase}); r.status != 409 {
		t.Fatalf("claimed twice: %d %s", r.status, r.raw)
	}
	waive := func(w who, id string, until time.Time) res {
		return f.call(w, "POST", c+"/waivers", map[string]any{"caseId": id, "reason": "The office is closed this week", "expiresAt": until.Format(time.RFC3339)})
	}
	if r := waive(ben, permitCase, now.AddDate(0, 0, 7)); r.status != 403 {
		t.Fatalf("waived by who does not hold it: %d %s", r.status, r.raw)
	}
	f.want(f.call(ann, "POST", c+"/cases/claim", map[string]any{"caseId": lawCase}), 200, "")
	if r := waive(ann, lawCase, now.AddDate(0, 0, 7)); r.status != 409 && r.status != 422 && r.status != 400 {
		t.Fatalf("what the law requires was waived: %d %s", r.status, r.raw)
	}
	f.want(waive(ann, permitCase, now.AddDate(0, 0, 7)), 200, "")
	if s := f.one(`SELECT "status"::text FROM "Outlet" WHERE "id"=$1`, o); s != "ACTIVE" {
		t.Fatalf("waived, and still %s", s)
	}
	// Whoever took the case sees it through.
	d := f.want(f.upload(m, mer+"/outlets/"+o+"/documents", law, pdf("law"), nil), 200, "")
	approve := func(w who) res {
		return f.call(w, "POST", erp+"/outlet-documents/"+d.data["id"].(string)+"/approve", map[string]any{"version": d.data["version"]})
	}
	f.want(approve(reviewer), 403, "NOT_ASSIGNED_REVIEWER")
	f.want(approve(ann), 200, "")
	st, err := f.m.compliance.OutletState(context.Background(), f.db, o, now.Add(time.Hour))
	if err != nil || st.Clearance() != "CLEARED" {
		t.Fatalf("waived and lawful: %v %v", st.Clearance(), err)
	}
	for _, i := range st.Items {
		if i.Requirement.DocumentTypeID == permit && (i.Standing != "MISSING" || i.Issue != "MISSING" || !i.Waived) {
			t.Fatalf("a waiver hid the issue: %+v", i)
		}
	}
	if st, _ = f.m.compliance.OutletState(context.Background(), f.db, o, now.AddDate(0, 0, 8)); st.Clearance() != "PENDING_DOCUMENTS" {
		t.Fatal("the waiver outlived its end")
	}
	w := f.one(`SELECT "id" FROM "MerchantComplianceWaiver"`)
	f.want(f.call(ann, "POST", c+"/waivers/"+w+"/revoke", map[string]any{"reason": "It reopened"}), 200, "")
	if s := f.one(`SELECT "status"::text FROM "Outlet" WHERE "id"=$1`, o); s != "SUSPENDED" {
		t.Fatalf("revoked, and %s", s)
	}
	// The document closes the case.
	f.exec(`UPDATE "MerchantComplianceCase" SET "status"='OPEN', "assignedReviewerId"=NULL WHERE "status"='CLAIMED'`)
	f.give(m, reviewer, mer+"/outlets/"+o+"/documents", "outlet-documents", permit, nil)
	if n := f.count(`SELECT count(*)::int FROM "MerchantComplianceCase" WHERE "status"<>'RESOLVED'`); n != 0 {
		t.Fatalf("%d cases left open", n)
	}
	csv := f.call(ann, "GET", c+"/export", nil)
	if csv.status != 200 {
		t.Fatalf("export: %d %s", csv.status, csv.raw)
	}
}

func jpeg(s string) []byte {
	return append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 16, 'J', 'F', 'I', 'F', 0}, s...)
}

func TestInspections(t *testing.T) {
	f := newCfx(t)
	f.exec(`UPDATE "Country" SET "outletInspectionPolicy"='ALL' WHERE "id"=$1`, f.country)
	m := f.merchant()
	o := f.outlet(m.merchant, "PENDING_ACTIVATION")
	keys := []iam.PermissionKey{iam.PermMerchantsOutletsRead, iam.PermMerchantsOutletsInspect}
	ann, ben := f.admin(f.country, keys...), f.admin(f.country, keys...)
	foreign := f.admin(f.elsewhere, append(keys, iam.PermMerchantsInspectionsWaive)...)
	waiver := f.admin(f.country, append(keys, iam.PermMerchantsInspectionsWaive)...)
	of, all := erp+"/outlets/"+o+"/inspections", erp+"/outlet-inspections"
	valid := func() bool {
		v, err := f.m.compliance.OutletClearance(context.Background(), f.db, o, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		return v.Inspection.Valid
	}

	// Merchant's readiness is told the same, and why.
	blocker := func(want string) {
		t.Helper()
		got, err := outletCompliance{f.m.compliance}.Clearance(context.Background(), f.db, o, time.Now().UTC())
		why := ""
		if got.Inspection.Blocker != nil {
			why = *got.Inspection.Blocker
		}
		if err != nil || why != want || got.Inspection.Valid != (want == "") {
			t.Fatalf("Merchant is told %+v (%v), want %q", got.Inspection, err, want)
		}
	}
	blocker("INSPECTION_REQUIRED")
	if r := f.call(ann, "POST", of, map[string]any{"inspectorAdminId": foreign.id}); r.status < 400 {
		t.Fatal("an inspector from another country was given the visit")
	}
	if r := f.call(foreign, "POST", of, map[string]any{}); r.status != 404 {
		t.Fatalf("scheduled from another country: %d", r.status)
	}
	r := f.want(f.call(ann, "POST", of, map[string]any{"inspectorAdminId": ann.id, "notes": "internal: ask about the freezer", "scheduledFor": time.Now().AddDate(0, 1, 0).Format("2006-01-02")}), 201, "")
	i := all + "/" + r.data["id"].(string)
	f.want(f.call(ben, "POST", of, map[string]any{}), 409, "INSPECTION_ACTIVE")
	blocker("INSPECTION_SCHEDULED")
	if r := f.call(ann, "POST", i+"/record", map[string]any{"outcome": "PASS"}); r.status != 409 && r.status != 400 {
		t.Fatalf("recorded before it began: %d %s", r.status, r.raw)
	}
	if r := f.call(ben, "POST", i+"/start", nil); r.status < 400 {
		t.Fatal("somebody else's visit was started")
	}
	f.want(f.call(ann, "POST", i+"/start", nil), 200, "")
	// Another inspector's visit is not anyone's to call off.
	f.want(f.call(ben, "POST", i+"/cancel", map[string]any{"reason": "I would rather do it"}), 403, "NOT_THE_INSPECTOR")
	f.want(f.call(waiver, "POST", i+"/cancel", map[string]any{"reason": "moved"}), 400, "REASON_REQUIRED")
	photo := func(status int, code string) {
		t.Helper()
		p := f.call(ann, "POST", i+"/photos/presign", map[string]any{"fileType": "image/jpeg", "fileSize": 1000})
		if p.status != 200 {
			f.want(p, status, code)
			return
		}
		f.files.store(f.files.put, jpeg("kitchen"))
		f.want(f.call(ann, "POST", i+"/photos", map[string]any{"uploadId": p.data["uploadId"]}), status, code)
	}
	photo(201, "")
	got := f.want(f.call(ann, "GET", i, nil), 200, "")
	if strings.Contains(got.raw, "storageKey") {
		t.Fatal("the ERP is given storage keys")
	}
	f.want(f.call(ann, "POST", i+"/record", map[string]any{"outcome": "FAIL", "failureReasons": []string{"No cold store"}, "notes": "internal: come back soon"}), 200, "")
	if f.count(`SELECT count(*)::int FROM "InspectionEvidence" WHERE "contentSha256" IS NOT NULL AND "sealedAt" IS NOT NULL AND "uploadedByAdminId"=$1`, ann.id) != 1 || valid() {
		t.Fatal("the photo is not sealed evidence, or a failed inspection is valid")
	}
	if r := f.call(ann, "POST", i+"/photos/presign", map[string]any{"fileType": "image/jpeg", "fileSize": 1000}); r.status < 400 {
		t.Fatal("evidence was added after the outcome")
	}
	if r := f.call(ann, "POST", i+"/record", map[string]any{"outcome": "PASS"}); r.status < 400 {
		t.Fatal("the outcome was changed")
	}

	blocker("INSPECTION_FAILED")

	// A follow-up knows what it follows. A visit booked is not an outcome.
	r = f.want(f.call(ann, "POST", of, map[string]any{}), 201, "")
	if n := f.count(`SELECT count(*)::int FROM "OutletInspection" WHERE "id"=$1 AND "previousInspectionId" IS NOT NULL`, r.data["id"]); n != 1 {
		t.Fatal("the follow-up is not linked")
	}
	if r := f.call(ann, "POST", of+"/waive", map[string]any{"reason": "It is a kiosk in a mall"}); r.status != 403 {
		t.Fatalf("waived without the permission: %d", r.status)
	}
	f.want(f.call(waiver, "POST", of+"/waive", map[string]any{"reason": "It is a kiosk in a mall"}), 200, "")
	if !valid() || f.count(`SELECT count(*)::int FROM "OutletInspection" WHERE "status" IN ('SCHEDULED','IN_PROGRESS')`) != 0 {
		t.Fatal("waived: not valid, or a visit is still booked")
	}
	// The last outcome is the first one listed, also when an earlier visit was
	// planned for a later day. The visit the waiver called off is not an outcome.
	for _, x := range f.want(f.call(m, "GET", mer+"/outlets/"+o+"/inspections", nil), 200, "").data["inspections"].([]any) {
		if st := x.(map[string]any)["status"]; st == "FAILED" {
			t.Fatal("the merchant is shown the earlier failure as the latest outcome")
		} else if st == "WAIVED" {
			break
		}
	}
	f.want(f.call(ann, "POST", of, map[string]any{}), 201, "")
	if !valid() {
		t.Fatal("booking a visit undid the last outcome")
	}
	blocker("")
	f.exec(`UPDATE "OutletInspection" SET "status"='CANCELLED' WHERE "status"='SCHEDULED'`)
	f.exec(`UPDATE "OutletInspection" SET "validUntil"=CURRENT_TIMESTAMP - interval '1 day' WHERE "status"='WAIVED'`)
	blocker("INSPECTION_EXPIRED")

	// The merchant sees outcomes, not who, what was noted, or why it was waived.
	mine := f.want(f.call(m, "GET", mer+"/outlets/"+o+"/inspections", nil), 200, "")
	for _, secret := range []string{"internal:", "Ada", ann.id, "kiosk", "nspector"} {
		if strings.Contains(mine.raw, secret) {
			t.Fatalf("the merchant is told %q: %s", secret, mine.raw)
		}
	}
	if !strings.Contains(mine.raw, "No cold store") {
		t.Fatalf("the merchant is not told what to fix: %s", mine.raw)
	}
	other := f.merchant()
	if r := f.call(other, "GET", mer+"/outlets/"+o+"/inspections", nil); r.status != 404 {
		t.Fatalf("another merchant: %d", r.status)
	}
}

// Configuration: versions, never edits; the law's rule cannot be loosened; a
// city is a place, not a scope.
func TestRequirementConfiguration(t *testing.T) {
	f := newCfx(t)
	admin := f.admin(f.country, iam.PermSettingsDocumentsRead, iam.PermSettingsDocumentsWrite)
	foreign := f.admin(f.elsewhere, iam.PermSettingsDocumentsRead, iam.PermSettingsDocumentsWrite)
	dt := "/api/admin/v1/document-types"
	terms := func(more map[string]any) map[string]any {
		b := map[string]any{"isRequired": true, "severity": "CRITICAL", "enforcementAction": "RESTRICT_ORDERS", "requiresExpiry": true}
		for k, v := range more {
			b[k] = v
		}
		return b
	}
	create := func(w who, scope string, rule map[string]any) res {
		return f.call(w, "POST", dt, map[string]any{"name": "Health permit " + scope, "countryId": f.country, "scope": scope, "requirement": rule})
	}
	if r := create(admin, "CITY", terms(nil)); r.status < 400 {
		t.Fatal("a CITY document type was created")
	}
	if r := create(foreign, "OUTLET", terms(nil)); r.status < 400 {
		t.Fatal("configured from another country")
	}
	if r := create(admin, "MERCHANT", terms(map[string]any{"cityId": f.city})); r.status < 400 {
		t.Fatal("a merchant requirement was made for one city")
	}
	// A payout proof is catalogued here; when it is asked for is Finance's.
	f.want(create(admin, "PAYOUT_ACCOUNT", terms(nil)), 400, "INVALID_SCOPE")
	proof := f.want(create(admin, "PAYOUT_ACCOUNT", nil), 201, "").data["id"].(string)
	usedBy := func(id string, want float64) {
		t.Helper()
		if n := f.want(f.call(admin, "GET", dt+"/"+id, nil), 200, "").data["documentCount"]; n != want {
			t.Fatalf("%v documents, want %v", n, want)
		}
	}
	usedBy(proof, 0)
	// Finance keeps the proofs and says there is one: the type is in use. Its old
	// row among the merchants' documents is the same proof, and is not counted.
	account := f.payout(f.merchant().merchant, "PENDING", "")
	kept := f.one(`INSERT INTO "PayoutAccountProof" ("payoutAccountId","documentTypeId","storageKey") VALUES ($1,$2,'zz/proof') RETURNING "id"`, account, proof)
	f.exec(`INSERT INTO "MerchantDocument" ("id","payoutAccountId","documentTypeId","storageKey") VALUES ($1,$2,$3,'zz/proof')`, kept, account, proof)
	usedBy(proof, 1)
	// The list counts the same documents.
	listed := map[string]any{}
	for _, d := range f.want(f.call(admin, "GET", dt+"?countryId="+f.country, nil), 200, "").data["documentTypes"].([]any) {
		listed[d.(map[string]any)["id"].(string)] = d.(map[string]any)["documentCount"]
	}
	if listed[proof] != 1.0 {
		t.Fatalf("the list says %v documents, want 1", listed[proof])
	}
	f.want(f.call(admin, "PATCH", dt+"/"+proof+"/scope", map[string]any{"scope": "MERCHANT", "reason": "It is asked of merchants"}), 409, "SCOPE_CHANGE_BLOCKED")
	r := f.want(create(admin, "OUTLET", terms(map[string]any{"legallyMandatory": true})), 201, "")
	id := r.data["id"].(string)
	rule := r.data["requirements"].([]any)[0].(map[string]any)
	if rule["gracePeriodDays"].(float64) != 0 {
		t.Fatal("the law's requirement has a grace period by default")
	}
	// A city's own rule may refine it, and may not make it optional.
	f.want(f.call(admin, "POST", dt+"/"+id+"/requirements", terms(map[string]any{"cityId": f.city, "isRequired": false, "expiryWarningDays": 60})), 200, "")
	pre := f.want(f.call(admin, "GET", dt+"/requirements?scope=OUTLET&countryId="+f.country+"&cityId="+f.city+"&merchantTypeId="+f.mtype, nil), 200, "")
	got := pre.list[0].(map[string]any)
	if got["isRequired"] != true || got["legallyMandatory"] != true || got["expiryWarningDays"].(float64) != 60 {
		t.Fatalf("in the city: %v", got)
	}
	// An edit is a new version, and a stale one is refused.
	edit := terms(map[string]any{"legallyMandatory": true, "gracePeriodDays": 3, "changeReason": "The council warns earlier now", "version": rule["version"]})
	path := dt + "/" + id + "/requirements/" + rule["ruleId"].(string)
	f.want(f.call(admin, "PUT", path, edit), 400, "VALIDATION_ERROR") // the law's grace is zero, whoever asks
	delete(edit, "gracePeriodDays")
	edit["expiryWarningDays"] = 45
	f.want(f.call(admin, "PUT", path, edit), 200, "")
	if r := f.call(admin, "PUT", path, edit); r.status != 409 {
		t.Fatalf("a stale edit: %d %s", r.status, r.raw)
	}
	if n := f.count(`SELECT count(*)::int FROM "DocumentRequirement" WHERE "ruleId"=$1`, rule["ruleId"]); n != 2 {
		t.Fatalf("%d versions", n)
	}
	if n := f.count(`SELECT count(*)::int FROM "DocumentRequirement" WHERE "ruleId"=$1 AND "version"=1 AND "gracePeriodDays"=0`, rule["ruleId"]); n != 1 {
		t.Fatal("history was rewritten")
	}
	if n := f.count(`SELECT count(*)::int FROM "AuditLog" WHERE "adminUserId"=$1`, admin.id); n < 3 {
		t.Fatalf("%d audit rows for three changes", n)
	}
}

// Finance cannot count its proofs. A save that does not depend on them is made
// and answered as made, once, with the count unknown rather than 0; a change of
// scope, which does, is refused and leaves nothing behind.
func TestDocumentTypeSavesWhenFinanceCannotAnswer(t *testing.T) {
	f := newCfx(t)
	admin := f.admin(f.country, iam.PermSettingsDocumentsRead, iam.PermSettingsDocumentsWrite)
	dt := "/api/admin/v1/document-types"
	id := f.want(f.call(admin, "POST", dt, map[string]any{"name": "ZZ Permit", "countryId": f.country, "scope": "OUTLET"}), 201, "").data["id"].(string)
	unknown := func(what string, d map[string]any) {
		t.Helper()
		if n, told := d["documentCount"]; !told || n != nil {
			t.Fatalf("%s: documentCount is %v (told: %v), want null", what, n, told)
		}
	}
	f.exec(`ALTER TABLE "PayoutAccountProof" RENAME TO zz_away`)

	r := f.want(f.call(admin, "POST", dt, map[string]any{"name": "ZZ Licence", "countryId": f.country, "scope": "OUTLET"}), 201, "")
	unknown("created", r.data)
	if n := f.count(`SELECT count(*)::int FROM "DocumentTypeConfig" WHERE "name" = 'ZZ Licence' AND "id" = $1`, r.data["id"]); n != 1 {
		t.Fatalf("%d types created", n)
	}
	r = f.want(f.call(admin, "PATCH", dt+"/"+id, map[string]any{"name": "ZZ Permit 2"}), 200, "")
	unknown("renamed", r.data)
	if r.data["name"] != "ZZ Permit 2" || f.one(`SELECT "name" FROM "DocumentTypeConfig" WHERE "id" = $1`, id) != "ZZ Permit 2" {
		t.Fatalf("not renamed: %s", r.raw)
	}
	r = f.want(f.call(admin, "POST", dt+"/"+id+"/requirements", map[string]any{"isRequired": true, "severity": "LOW", "enforcementAction": "WARN"}), 200, "")
	unknown("requirement added", r.data)
	unknown("read", f.want(f.call(admin, "GET", dt+"/"+id, nil), 200, "").data)
	for _, d := range f.want(f.call(admin, "GET", dt+"?countryId="+f.country, nil), 200, "").data["documentTypes"].([]any) {
		unknown("listed", d.(map[string]any))
	}

	state := func() string {
		return f.one(`SELECT (SELECT "scope"::text||"updatedAt" FROM "DocumentTypeConfig" WHERE "id" = $1)||(SELECT count(*) FROM "AuditLog")||
			(SELECT count(*) FROM "DocumentRequirement" WHERE "documentTypeId" = $1 AND "effectiveTo" IS NULL)`, id)
	}
	before := state()
	if r := f.call(admin, "PATCH", dt+"/"+id+"/scope", map[string]any{"scope": "MERCHANT"}); r.status != 500 || state() != before {
		t.Fatalf("scope change without a count: %d %s; %s, was %s", r.status, r.raw, state(), before)
	}
	f.exec(`ALTER TABLE zz_away RENAME TO "PayoutAccountProof"`)
	if r := f.want(f.call(admin, "PATCH", dt+"/"+id+"/scope", map[string]any{"scope": "MERCHANT"}), 200, ""); r.data["scope"] != "MERCHANT" || r.data["documentCount"] != 0.0 {
		t.Fatalf("then: %s", r.raw)
	}

	// Even a type that cannot be read back at all was saved.
	f.exec(`ALTER TABLE "OutletDocument" RENAME TO zz_away`)
	r = f.want(f.call(admin, "PATCH", dt+"/"+id, map[string]any{"name": "ZZ Permit 3"}), 200, "")
	if r.data != nil || f.one(`SELECT "name" FROM "DocumentTypeConfig" WHERE "id" = $1`, id) != "ZZ Permit 3" {
		t.Fatalf("not read back: %s", r.raw)
	}
	if r := f.call(admin, "GET", dt+"/"+id, nil); r.status != 500 {
		t.Fatalf("a read that failed: %d", r.status)
	}
}

// The backfill gives every application under way its set once, and hashes old
// files once, saying their integrity is known from now.
func TestComplianceBackfill(t *testing.T) {
	f := newCfx(t)
	f.rule("MERCHANT", "WARN", nil)
	u := f.user()
	app := f.one(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status","legalBusinessName") VALUES ($1,$2,$3,'UNDER_REVIEW','ZZ Old') RETURNING "id"`, f.country, f.mtype, u.id)
	f.exec(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status") VALUES ($1,$2,$3,'DRAFT')`, f.country, f.mtype, f.user().id)
	typ := f.one(`SELECT "id" FROM "DocumentTypeConfig"`)
	f.files.store("old/a.pdf", pdf("old"))
	for i, k := range []string{"old/a.pdf", "old/gone.pdf"} {
		f.exec(`INSERT INTO "MerchantDocument" ("merchantId","documentTypeId","storageKey","documentName","status") VALUES ($1,$2,$3,'a.pdf',$4::text::"DocumentStatus")`, f.merchant().merchant, typ, k, []string{"APPROVED", "PENDING"}[i])
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rep, err := f.m.compliance.Backfill(context.Background(), log)
	if err != nil || rep.Snapshots != 1 || rep.Hashed != 1 || rep.Unreadable != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	if f.one(`SELECT "reason"::text FROM "ApplicationRequirementSet" WHERE "merchantApplicationId"=$1`, app) != "BACKFILL" ||
		f.count(`SELECT count(*)::int FROM "MerchantDocument" WHERE "contentSha256" IS NOT NULL AND "hashedAt" IS NOT NULL AND "sealedAt" IS NULL`) != 1 {
		t.Fatal("not recorded as a backfill")
	}
	if rep, err = f.m.compliance.Backfill(context.Background(), log); err != nil || rep.Snapshots != 0 || rep.SnapshotsKept != 1 || rep.Hashed != 0 {
		t.Fatalf("again: %+v %v", rep, err)
	}
}

// Every scheduled piece of work, twice: the second run finds nothing to do.
func TestComplianceJobsAreIdempotent(t *testing.T) {
	f := newCfx(t)
	f.rule("OUTLET", "SUSPEND_OUTLET", nil)
	f.rule("MERCHANT", "WARN", nil)
	m := f.merchant()
	f.outlet(m.merchant, "ACTIVE")
	f.outlet(m.merchant, "PENDING_ACTIVATION")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.m.compliance.RunJobs(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
	settled := func() int {
		return f.count(`SELECT count(*)::int FROM "MerchantComplianceCase"`)
	}
	for deadline := time.Now().Add(20 * time.Second); settled() < 3 && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	cancel()
	<-done
	if n := settled(); n != 3 {
		t.Fatalf("%d cases, want one per missing document and subject", n)
	}
	audits := f.count(`SELECT count(*)::int FROM "AuditLog"`)
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	f.m.compliance.RunJobs(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if n := f.count(`SELECT count(*)::int FROM "AuditLog"`); n != audits {
		t.Fatalf("a second run wrote %d audit rows", n-audits)
	}
}
