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

// underReview is an application with its documents approved, held by a reviewer
// who can approve it. The act returned approves it.
func (f *cfx) underReview(docTypes ...string) (u who, app string, approve func() res) {
	f.t.Helper()
	u, app = f.apply()
	reviewer := f.admin(f.country, iam.PermMerchantsApplicationsRead, iam.PermMerchantsApplicationsClaim, iam.PermMerchantsApplicationsReview, iam.PermMerchantsApplicationsApprove)
	type doc struct{ id, version any }
	var docs []doc
	for _, d := range docTypes {
		r := f.want(f.upload(u, mer+"/documents", d, pdf(d), nil), 200, "")
		docs = append(docs, doc{r.data["id"], r.data["version"]})
	}
	f.want(f.call(u, "POST", mer+"/application/submit", nil), 200, "")
	f.want(f.call(reviewer, "POST", erp+"/applications/"+app+"/claim", nil), 200, "")
	for _, d := range docs {
		f.want(f.call(reviewer, "POST", erp+"/documents/"+d.id.(string)+"/approve", map[string]any{"version": d.version}), 200, "")
	}
	return u, app, func() res {
		sub := f.one(`SELECT s."id" FROM "ReviewSubmission" s JOIN "ReviewCase" c ON c."id"=s."caseId" WHERE c."merchantApplicationId"=$1 ORDER BY s."round" DESC LIMIT 1`, app)
		return f.call(reviewer, "POST", erp+"/applications/"+app+"/approve", map[string]any{"submissionId": sub})
	}
}

func (f *cfx) merchantOf(app string) (id, status string) {
	return f.one(`SELECT "id" FROM "MerchantAccount" WHERE "applicationId"=$1`, app), f.one(`SELECT "status"::text FROM "MerchantAccount" WHERE "applicationId"=$1`, app)
}

// A requirement that came in after the submission gets its grace from the
// approval: approving never suspends the merchant over it.
func TestApprovalGivesNewRequirementsTheirGrace(t *testing.T) {
	f := newCfx(t)
	licence := f.rule("MERCHANT", "SUSPEND_MERCHANT", nil)
	_, app, approve := f.underReview(licence)
	permit := f.rule("MERCHANT", "SUSPEND_MERCHANT", map[string]any{"gracePeriodDays": 7})
	f.want(approve(), 200, "")
	id, status := f.merchantOf(app)
	if status != "ACTIVE" {
		t.Fatalf("approved and %s", status)
	}
	for days, want := range map[int]bool{6: false, 8: true} {
		s, err := f.m.compliance.MerchantState(context.Background(), f.db, id, time.Now().UTC().AddDate(0, 0, days))
		if err != nil {
			t.Fatal(err)
		}
		if s.Gates() != want {
			t.Errorf("day %d: enforced %v, want %v", days, s.Gates(), want)
		}
		if days == 6 && (len(s.Items) != 2 || !strings.Contains(s.Items[0].Requirement.DocumentTypeID+s.Items[1].Requirement.DocumentTypeID, permit)) {
			t.Error("the new requirement is not an obligation")
		}
	}
}

// The law gives no grace. Then the approval is what waits, and says why.
func TestApprovalOverANewLegalRequirementIsRefused(t *testing.T) {
	f := newCfx(t)
	licence := f.rule("MERCHANT", "SUSPEND_MERCHANT", nil)
	_, app, approve := f.underReview(licence)
	f.rule("MERCHANT", "SUSPEND_MERCHANT", map[string]any{"legallyMandatory": true})
	f.want(approve(), 409, "REQUIREMENTS_CHANGED")
	if n := f.count(`SELECT count(*)::int FROM "MerchantAccount" WHERE "applicationId"=$1`, app); n != 0 {
		t.Fatal("a refused approval left a merchant")
	}
}

// A document type put back to use asks anew: its own grace, from then.
func TestAReactivatedTypeStartsANewClock(t *testing.T) {
	f := newCfx(t)
	permit := f.rule("OUTLET", "RESTRICT_ORDERS", map[string]any{"gracePeriodDays": 5})
	m := f.merchant()
	o := f.outlet(m.merchant, "ACTIVE")
	f.exec(`UPDATE "Outlet" SET "createdAt"='2024-01-01' WHERE "id"=$1`, o)
	now := time.Now().UTC()
	if got := f.settle(o, now); got != "PENDING_DOCUMENTS" {
		t.Fatalf("missing for years: %s", got)
	}
	admin := f.admin(f.country, iam.PermSettingsDocumentsRead, iam.PermSettingsDocumentsWrite)
	path := "/api/admin/v1/document-types/" + permit
	f.want(f.call(admin, "PATCH", path+"/deactivate", map[string]any{"reason": "Under discussion"}), 200, "")
	// It can stop this merchant again, so it takes what adding it would.
	f.want(f.call(admin, "PATCH", path+"/activate", nil), 400, "JUSTIFICATION_REQUIRED")
	why := "The county confirmed the permit is still asked for"
	f.want(f.call(admin, "PATCH", path+"/activate", map[string]any{"reason": why}), 409, "IMPACT_NOT_ACKNOWLEDGED")
	seen := f.want(f.call(admin, "PATCH", path+"/activate?preview=true", nil), 200, "")
	if seen.data["outlets"].(float64) != 1 || seen.data["tightens"] != true || f.one(`SELECT "status"::text FROM "DocumentTypeConfig" WHERE "id"=$1`, permit) != "INACTIVE" {
		t.Fatalf("preview: %v", seen.data)
	}
	f.want(f.call(admin, "PATCH", path+"/activate", map[string]any{"reason": why, "acknowledgedImpact": map[string]any{"merchants": 1, "outlets": 1}}), 200, "")
	// Two weeks' notice, then its own grace of five days.
	for days, want := range map[int]string{1: "CLEARED", 13: "CLEARED", 18: "CLEARED", 21: "PENDING_DOCUMENTS"} {
		s, err := f.m.compliance.OutletState(context.Background(), f.db, o, now.AddDate(0, 0, days))
		if err != nil || s.Clearance() != want {
			t.Errorf("day %d: %s, want %s (%v)", days, s.Clearance(), want, err)
		}
	}
}

// Documents taken over without the date their requirement asks for: an issue
// for each, and only the consequence that was configured.
func TestLegacyDocumentsWithoutTheirExpiry(t *testing.T) {
	f := newCfx(t)
	warn := f.rule("OUTLET", "WARN", map[string]any{"requiresExpiry": true, "severity": "LOW"})
	stop := f.rule("OUTLET", "RESTRICT_ORDERS", map[string]any{"requiresExpiry": true, "gracePeriodDays": 5})
	m := f.merchant()
	o := f.outlet(m.merchant, "ACTIVE")
	f.exec(`UPDATE "Outlet" SET "createdAt"='2024-01-01' WHERE "id"=$1`, o)
	for _, d := range []string{warn, stop} {
		f.exec(`INSERT INTO "OutletDocument" ("outletId","documentTypeId","storageKey","documentName","status") VALUES ($1,$2,'old/x.pdf','x.pdf','APPROVED')`, o, d)
	}
	if got := f.settle(o, time.Now().UTC().Add(time.Minute)); got != "CLEARED" {
		t.Fatalf("stopped before the grace: %s", got)
	}
	if n := f.count(`SELECT count(*)::int FROM "MerchantComplianceCase" WHERE "outletId"=$1 AND "issueType"='MISSING' AND "status"='OPEN'`, o); n != 2 {
		t.Fatalf("%d issues for two documents without their date", n)
	}
	if got := f.settle(o, time.Now().UTC().AddDate(0, 0, 6)); got != "PENDING_DOCUMENTS" {
		t.Fatalf("after the grace: %s", got)
	}

	// A new one is not approved without it either.
	f.exec(`UPDATE "OutletDocument" SET "status"='WITHDRAWN' WHERE "documentTypeId"=$1`, stop)
	id := f.one(`INSERT INTO "OutletDocument" ("outletId","documentTypeId","storageKey","documentName","status") VALUES ($1,$2,'old/y.pdf','y.pdf','PENDING') RETURNING "id"`, o, stop)
	reviewer := f.admin(f.country, iam.PermMerchantsDocumentsReview)
	v := f.count(`SELECT "version" FROM "OutletDocument" WHERE "id"=$1`, id)
	f.want(f.call(reviewer, "POST", erp+"/outlet-documents/"+id+"/approve", map[string]any{"version": v}), 409, "EXPIRY_MISSING")
}

// Hashes, reviewers and internal notes are for who reads documents. Reviewing
// an application shows its documents and not that.
func TestWhoSeesDocumentHistory(t *testing.T) {
	f := newCfx(t)
	licence := f.rule("MERCHANT", "WARN", nil)
	u, _ := f.apply()
	r := f.want(f.upload(u, mer+"/documents", licence, pdf("licence"), nil), 200, "")
	f.want(f.call(u, "POST", mer+"/application/submit", nil), 200, "")
	doc := erp + "/documents/" + r.data["id"].(string)
	inReview := f.admin(f.country, iam.PermMerchantsApplicationsRead, iam.PermMerchantsApplicationsReview)
	f.want(f.call(inReview, "GET", doc+"/signed-url", nil), 200, "")
	if r := f.call(inReview, "GET", doc+"/history", nil); r.status != 403 || strings.Contains(r.raw, "contentSha256") {
		t.Fatalf("an application reviewer read the history: %d %s", r.status, r.raw)
	}
	for _, key := range []iam.PermissionKey{iam.PermMerchantsDocumentsView, iam.PermMerchantsDocumentsReview} {
		// The application's own permission is what makes its document visible.
		f.want(f.call(f.admin(f.country, key, iam.PermMerchantsApplicationsRead), "GET", doc+"/history", nil), 200, "")
		f.want(f.call(f.admin(f.elsewhere, key, iam.PermMerchantsApplicationsRead), "GET", doc+"/history", nil), 404, "DOCUMENT_NOT_FOUND")
	}

	// A merchant's members read their own versions, with nothing internal.
	m := f.merchant()
	reviewer := f.admin(f.country, iam.PermMerchantsDocumentsReview)
	f.give(m, reviewer, mer+"/account-documents", "documents", licence, nil)
	mine := f.want(f.call(m, "GET", mer+"/account-documents/types/"+licence+"/versions", nil), 200, "")
	for _, secret := range []string{"contentSha256", "internalNote", "Ada", reviewer.id} {
		if strings.Contains(mine.raw, secret) {
			t.Errorf("the merchant is told %q", secret)
		}
	}
	if other := f.call(f.merchant(), "GET", mer+"/account-documents/types/"+licence+"/versions", nil); strings.Contains(other.raw, "licence.pdf") {
		t.Error("another merchant read them")
	}
}

// Taking a legal requirement away: its own permission, a justification, the
// numbers acknowledged, and a day's notice.
func TestLooseningTheLaw(t *testing.T) {
	f := newCfx(t)
	law := f.rule("OUTLET", "SUSPEND_OUTLET", map[string]any{"legallyMandatory": true})
	m := f.merchant()
	f.outlet(m.merchant, "ACTIVE")
	f.outlet(m.merchant, "ACTIVE")
	writer := f.admin(f.country, iam.PermSettingsDocumentsRead, iam.PermSettingsDocumentsWrite)
	policy := f.admin(f.country, iam.PermSettingsDocumentsRead, iam.PermSettingsDocumentsWrite, iam.PermSettingsDocumentsLegalPolicy)
	path := "/api/admin/v1/document-types/" + law
	rule := path + "/requirements/" + f.one(`SELECT "ruleId" FROM "DocumentRequirement" WHERE "documentTypeId"=$1`, law)
	why := "The county repealed the by-law on 1 December"

	for _, w := range []who{writer, policy} {
		f.want(f.call(w, "PATCH", path+"/deactivate", map[string]any{"reason": why}), 409, "LEGAL_REQUIREMENT_IN_FORCE")
	}
	f.want(f.call(policy, "PATCH", path+"/scope", map[string]any{"scope": "MERCHANT"}), 409, "LEGAL_REQUIREMENT_IN_FORCE")
	impact := f.want(f.call(writer, "POST", rule+"/end?preview=true", map[string]any{"version": 1}), 200, "")
	if impact.data["merchants"].(float64) != 1 || impact.data["outlets"].(float64) != 2 || impact.data["loosensLaw"] != true || impact.data["legalPolicy"] != true {
		t.Fatalf("impact: %v", impact.data)
	}
	seen := map[string]any{"merchants": 1, "outlets": 2}
	end := func(w who, reason string, seen any) res {
		return f.call(w, "POST", rule+"/end", map[string]any{"reason": reason, "version": 1, "acknowledgedImpact": seen})
	}
	f.want(end(writer, why, seen), 403, "LEGAL_POLICY_PERMISSION_REQUIRED")
	f.want(end(policy, "repealed", seen), 400, "JUSTIFICATION_REQUIRED")
	f.want(end(policy, why, nil), 409, "IMPACT_NOT_ACKNOWLEDGED")
	f.want(end(policy, why, map[string]any{"merchants": 1, "outlets": 1}), 409, "IMPACT_NOT_ACKNOWLEDGED")
	// An edit is no way around it.
	soft := map[string]any{"isRequired": false, "severity": "CRITICAL", "enforcementAction": "SUSPEND_OUTLET", "requiresExpiry": false, "changeReason": why, "version": 1}
	f.want(f.call(writer, "PUT", rule, soft), 403, "LEGAL_POLICY_PERMISSION_REQUIRED")
	soft["acknowledgedImpact"], soft["effectiveFrom"] = seen, time.Now().UTC().Add(time.Hour)
	f.want(f.call(policy, "PUT", rule, soft), 400, "LEGAL_NOTICE_REQUIRED")
	if n := f.count(`SELECT count(*)::int FROM "DocumentRequirement" WHERE "documentTypeId"=$1 AND "effectiveTo" IS NULL`, law); n != 1 {
		t.Fatal("a refused change left its mark")
	}

	f.want(end(policy, why, seen), 200, "")
	if n := f.count(`SELECT count(*)::int FROM "DocumentRequirement" WHERE "documentTypeId"=$1 AND "effectiveTo" > now() + interval '23 hours'`, law); n != 1 {
		t.Fatal("ended without notice")
	}
	if n := f.count(`SELECT count(*)::int FROM "AuditLog" WHERE "adminUserId"=$1 AND "action"='document_requirement.ended' AND "metadata"->>'reason'=$2 AND "metadata"->'impact'->>'outlets'='2'`, policy.id, why); n != 1 {
		t.Fatal("not on record with its justification and impact")
	}
	// Until then it stands, and adding it back leaves no gap.
	f.want(f.call(policy, "PATCH", path+"/deactivate", map[string]any{"reason": why}), 409, "LEGAL_REQUIREMENT_IN_FORCE")
	f.want(f.call(writer, "POST", path+"/requirements", map[string]any{"legallyMandatory": true, "requiresExpiry": false, "enforcementAction": "SUSPEND_OUTLET", "severity": "CRITICAL"}), 200, "")
	if n := f.count(`SELECT count(*)::int FROM "DocumentRequirement" a JOIN "DocumentRequirement" b ON a."effectiveTo"=b."effectiveFrom" WHERE a."documentTypeId"=$1 AND b."documentTypeId"=$1`, law); n != 1 {
		t.Fatal("a gap between the two")
	}
}

// A complete submission sent in time is protected, escalated once before the
// protection ends, and enforced when it does.
func TestReviewDelayIsOursUpToAPoint(t *testing.T) {
	f := newCfx(t)
	permit := f.rule("OUTLET", "SUSPEND_OUTLET", map[string]any{"gracePeriodDays": 5})
	m := f.merchant()
	o := f.outlet(m.merchant, "ACTIVE")
	reviewer := f.admin(f.country, iam.PermMerchantsDocumentsReview)
	base, now := mer+"/outlets/"+o+"/documents", time.Now().UTC()
	r := f.want(f.upload(m, base, permit, pdf("permit"), nil), 200, "")
	at := func(days int, want string) {
		t.Helper()
		if got := f.settle(o, now.AddDate(0, 0, days)); got != want {
			t.Fatalf("day %d: %s, want %s", days, got, want)
		}
	}
	escalated := func() int {
		return f.count(`SELECT count(*)::int FROM "MerchantComplianceCase" WHERE "outletId"=$1 AND "status"='ESCALATED'`, o)
	}
	at(10, "CLEARED")
	if q := f.want(f.call(reviewer, "GET", erp+"/documents?countryId="+f.country, nil), 200, ""); !strings.Contains(q.raw, r.data["id"].(string)) {
		t.Fatal("not in the review queue")
	}
	if escalated() != 0 {
		t.Fatal("escalated too early")
	}
	at(30, "CLEARED")
	at(31, "CLEARED")
	if n := f.count(`SELECT count(*)::int FROM "AdminNotification" WHERE "adminUserId"=$1 AND "title" LIKE 'Review due%'`, reviewer.id); escalated() != 1 || n != 1 {
		t.Fatalf("%d escalated cases, %d notices, want one of each", escalated(), n)
	}
	at(36, "PENDING_DOCUMENTS")
	if f.one(`SELECT "status"::text FROM "Outlet" WHERE "id"=$1`, o) != "SUSPENDED" {
		t.Fatal("not enforced after the maximum")
	}
	f.want(f.call(reviewer, "POST", erp+"/outlet-documents/"+r.data["id"].(string)+"/approve", map[string]any{"version": r.data["version"]}), 200, "")
	if escalated() != 0 {
		t.Fatal("the case outlived the approval")
	}
}

// Without storage the backfill says how much is left.
func TestBackfillWithoutStorage(t *testing.T) {
	f := newCfx(t)
	typ := f.rule("MERCHANT", "WARN", nil)
	f.exec(`INSERT INTO "MerchantDocument" ("merchantId","documentTypeId","storageKey","documentName","status") VALUES ($1,$2,'old/a.pdf','a.pdf','APPROVED')`, f.merchant().merchant, typ)
	f.m.compliance.UseObjectStore(nil)
	rep, err := f.m.compliance.Backfill(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil || !rep.FilesSkipped || rep.Skipped != 1 || rep.Err() == nil {
		t.Fatalf("%+v %v", rep, err)
	}
}
