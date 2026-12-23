package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// A document's life on a live merchant: sealed on arrival, verified by who
// may, renewed without a gap, and invalidated at once.
func TestDocumentLifecycle(t *testing.T) {
	f := newCfx(t)
	licence := f.rule("MERCHANT", "SUSPEND_MERCHANT", nil)
	m := f.merchant()
	f.outlet(m.merchant, "ACTIVE")
	reviewer := f.admin(f.country, iam.PermMerchantsDocumentsView, iam.PermMerchantsDocumentsReview)
	viewer := f.admin(f.country, iam.PermMerchantsDocumentsView)
	foreign := f.admin(f.elsewhere, iam.PermMerchantsDocumentsView, iam.PermMerchantsDocumentsReview)
	docs := mer + "/account-documents"

	// The file is checked by what it is, not by what the client says.
	r := f.upload(m, docs, licence, []byte("<html>not a pdf</html>"), nil)
	if r.status != 400 && r.status != 415 && r.status != 422 {
		t.Fatalf("an HTML file: %d %s", r.status, r.raw)
	}
	if n := f.count(`SELECT count(*)::int FROM "MerchantDocument"`); n != 0 || f.files.keys("evidence/") != 0 {
		t.Fatalf("a refused file left %d rows and %d sealed files", n, f.files.keys("evidence/"))
	}

	first := pdf("first")
	r = f.want(f.upload(m, docs, licence, first, nil), 200, "")
	id, v := r.data["id"].(string), r.data["version"]
	for _, secret := range []string{"storageKey", "contentSha256", "evidence/", "contentEtag"} {
		if strings.Contains(r.raw, secret) {
			t.Fatalf("the merchant is told %s: %s", secret, r.raw)
		}
	}
	sum := sha256.Sum256(first)
	key := f.one(`SELECT "storageKey" FROM "MerchantDocument" WHERE "id"=$1 AND "contentSha256"=$2 AND "sealedAt" IS NOT NULL AND "fileSize"=$3 AND "mimeType"='application/pdf' AND "submittedByMerchantUserId"=$4`,
		id, hex.EncodeToString(sum[:]), len(first), m.id)
	if key == f.files.put || f.files.keys(f.files.put) != 0 {
		t.Fatal("the sealed file is where the client could write, or the staged one was left")
	}
	// Writing to the upload URL again changes nothing that is kept.
	f.files.store(f.files.put, pdf("swapped"))
	if string(f.files.objects[key]) != string(first) {
		t.Fatal("the sealed file changed")
	}
	// Nor does registering the same upload twice.
	if r := f.call(m, "POST", docs+"/upsert", map[string]any{"documentTypeId": licence, "uploadId": strings.Split(f.files.put, "/")[len(strings.Split(f.files.put, "/"))-1]}); r.status < 400 {
		t.Fatalf("one upload registered twice: %s", r.raw)
	}

	// Who may do what with it.
	doc := erp + "/documents/" + id
	f.want(f.call(foreign, "GET", doc+"/signed-url", nil), 404, "DOCUMENT_NOT_FOUND")
	f.want(f.call(foreign, "POST", doc+"/approve", map[string]any{"version": v}), 404, "DOCUMENT_NOT_FOUND")
	if r := f.call(viewer, "POST", doc+"/approve", map[string]any{"version": v}); r.status != 403 {
		t.Fatalf("a viewer approved: %d", r.status)
	}
	f.want(f.call(viewer, "GET", doc+"/signed-url", nil), 200, "")
	if n := f.count(`SELECT count(*)::int FROM "AuditLog" WHERE "entityId"=$1 AND "adminUserId"=$2`, id, viewer.id); n != 1 {
		t.Fatalf("opening it left %d audit rows", n)
	}
	// No record, no link.
	links := f.files.links
	f.exec(`ALTER TABLE "AuditLog" RENAME TO "AuditLogGone"`)
	if r := f.call(viewer, "GET", doc+"/signed-url", nil); r.status != 500 || f.files.links != links {
		t.Fatalf("a link without its record: %d, %d links", r.status, f.files.links-links)
	}
	f.exec(`ALTER TABLE "AuditLogGone" RENAME TO "AuditLog"`)

	if r := f.call(reviewer, "POST", doc+"/approve", map[string]any{"version": 99}); r.status != 409 {
		t.Fatalf("a stale version: %d %s", r.status, r.raw)
	}
	f.want(f.call(reviewer, "POST", doc+"/approve", map[string]any{"version": v}), 200, "")
	if n := f.count(`SELECT count(*)::int FROM "DocumentDecision" WHERE "merchantDocumentId"=$1 AND "kind"='VERIFIED' AND "contentSha256"=$2 AND "documentVersion"=1 AND "decidedByAdminId"=$3`,
		id, hex.EncodeToString(sum[:]), reviewer.id); n != 1 {
		t.Fatal("the decision does not name the version and file it was about")
	}

	// A renewal: the verified one stays in force until the new one is verified.
	inForce := func(want string) {
		t.Helper()
		if got := f.one(`SELECT string_agg("id",',') FROM "MerchantDocument" WHERE "merchantId"=$1 AND "status"='APPROVED'`, m.merchant); got != want {
			t.Fatalf("in force: %s, want %s", got, want)
		}
	}
	r = f.want(f.upload(m, docs, licence, pdf("second"), nil), 200, "")
	second := r.data["id"].(string)
	inForce(id)
	f.want(f.call(reviewer, "POST", erp+"/documents/"+second+"/reject", map[string]any{"version": r.data["version"], "rejectionReason": "The stamp cannot be read"}), 200, "")
	inForce(id)
	r = f.want(f.upload(m, docs, licence, pdf("third"), nil), 200, "")
	third := r.data["id"].(string)
	f.want(f.call(reviewer, "POST", erp+"/documents/"+third+"/approve", map[string]any{"version": r.data["version"]}), 200, "")
	inForce(third)
	if s := f.one(`SELECT "status"||'/'||"supersededBy" FROM "MerchantDocument" WHERE "id"=$1`, id); s != "SUPERSEDED/"+third {
		t.Fatalf("the old one: %s", s)
	}
	if r := f.call(reviewer, "POST", doc+"/approve", map[string]any{"version": v}); r.status != 409 {
		t.Fatalf("a superseded one was decided: %d", r.status)
	}
	hist := f.want(f.call(reviewer, "GET", erp+"/documents/"+third+"/history", nil), 200, "")
	if !strings.Contains(hist.raw, "The stamp cannot be read") {
		t.Fatalf("history: %s", hist.raw)
	}

	// Invalidated: the merchant stops at once, and its documents pages stay open.
	f.want(f.call(reviewer, "POST", erp+"/documents/"+third+"/invalidate", map[string]any{"version": r.data["version"], "rejectionReason": "The authority withdrew it"}), 200, "")
	status := func() string { return f.one(`SELECT "status"::text FROM "MerchantAccount" WHERE "id"=$1`, m.merchant) }
	if status() != "SUSPENDED" || f.count(`SELECT count(*)::int FROM "MerchantSuspension" WHERE "merchantId"=$1 AND "source"='COMPLIANCE' AND "liftedAt" IS NULL AND "createdByAdminId"=$2`, m.merchant, reviewer.id) != 1 {
		t.Fatalf("not suspended by Compliance, in the reviewer's name: %s, %s", status(), f.one(`SELECT COALESCE(json_agg(s)::text,'') FROM "MerchantSuspension" s`))
	}
	f.want(f.call(m, "GET", mer+"/members", nil), 403, "INVALID_MERCHANT_STATE")
	f.want(f.call(m, "GET", docs+"/status", nil), 200, "")
	s := f.want(f.call(m, "GET", mer+"/auth/session", nil), 200, "")
	if !strings.Contains(s.raw, `"documentsOpen":true`) {
		t.Fatalf("session: %s", s.raw)
	}

	// A platform suspension is separate: neither lifts the other.
	f.exec(`INSERT INTO "MerchantSuspension" ("merchantId","source","reason","startsAt") VALUES ($1,'PLATFORM','fraud',now())`, m.merchant)
	f.want(f.call(m, "GET", docs+"/status", nil), 403, "INVALID_MERCHANT_STATE")
	f.exec(`UPDATE "MerchantSuspension" SET "endsAt"=now() + interval '1 microsecond' * 2000 WHERE "source"='PLATFORM'`)
	time.Sleep(5 * time.Millisecond)
	f.give(m, reviewer, docs, "documents", licence, nil)
	if f.count(`SELECT count(*)::int FROM "MerchantSuspension" WHERE "merchantId"=$1 AND "source"='COMPLIANCE' AND "liftedAt" IS NULL`, m.merchant) != 0 ||
		f.count(`SELECT count(*)::int FROM "MerchantSuspension" WHERE "merchantId"=$1 AND "source"='PLATFORM' AND "liftedAt" IS NULL`, m.merchant) != 1 {
		t.Fatal("lifting Compliance's touched the platform's, or left its own")
	}
}

func TestPlatformSuspensionOutlivesCompliance(t *testing.T) {
	f := newCfx(t)
	permit := f.rule("OUTLET", "SUSPEND_OUTLET", nil)
	m := f.merchant()
	o := f.outlet(m.merchant, "ACTIVE")
	reviewer := f.admin(f.country, iam.PermMerchantsDocumentsReview)
	suspender := f.admin(f.country, iam.PermMerchantsOutletsModerate, iam.PermMerchantsOutletsRead)
	status := func() string { return f.one(`SELECT "status"::text FROM "Outlet" WHERE "id"=$1`, o) }

	f.settle(o, time.Now().UTC())
	if status() != "SUSPENDED" {
		t.Fatal("a missing SUSPEND_OUTLET document did not suspend the outlet")
	}
	f.want(f.call(suspender, "POST", erp+"/outlets/"+o+"/reinstate", map[string]any{"reason": "please"}), 409, "COMPLIANCE_SUSPENSION_OPEN")
	f.exec(`INSERT INTO "OutletSuspension" ("outletId","merchantId","source","reason","startsAt") VALUES ($1,$2,'PLATFORM','hygiene',now())`, o, m.merchant)
	f.give(m, reviewer, mer+"/outlets/"+o+"/documents", "outlet-documents", permit, nil)
	if status() != "SUSPENDED" {
		t.Fatal("clearing the documents lifted the platform's suspension")
	}
	f.want(f.call(suspender, "POST", erp+"/outlets/"+o+"/reinstate", map[string]any{"reason": "clean now"}), 200, "")
	if status() != "ACTIVE" {
		t.Fatalf("status %s", status())
	}
	// Twice more changes nothing.
	n := f.count(`SELECT count(*)::int FROM "AuditLog"`)
	f.settle(o, time.Now().UTC())
	f.settle(o, time.Now().UTC())
	if got := f.count(`SELECT count(*)::int FROM "AuditLog"`); got != n {
		t.Fatalf("settling an unchanged outlet wrote %d audit rows", got-n)
	}
}

// Many at once leave one document waiting and one in force.
func TestConcurrentUploadsAndDecisions(t *testing.T) {
	f := newCfx(t)
	permit := f.rule("OUTLET", "RESTRICT_ORDERS", nil)
	m := f.merchant()
	o := f.outlet(m.merchant, "ACTIVE")
	base := mer + "/outlets/" + o + "/documents"
	var uploads []string
	for range 6 {
		p := f.want(f.call(m, "POST", base+"/presign", map[string]any{"documentTypeId": permit, "fileType": "application/pdf", "fileSize": 1000}), 200, "")
		f.files.store(f.files.put, pdf(f.files.put))
		uploads = append(uploads, p.data["uploadId"].(string))
	}
	par := func(n int, fn func(i int) res) []res {
		out := make([]res, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() { defer wg.Done(); out[i] = fn(i) }()
		}
		wg.Wait()
		return out
	}
	for _, r := range par(len(uploads), func(i int) res {
		return f.call(m, "POST", base+"/upsert", map[string]any{"documentTypeId": permit, "uploadId": uploads[i]})
	}) {
		if r.status != 200 && r.status != 409 {
			t.Errorf("upload: %d %s", r.status, r.raw)
		}
	}
	if n := f.count(`SELECT count(*)::int FROM "OutletDocument" WHERE "outletId"=$1 AND "supersededAt" IS NULL`, o); n != 1 {
		t.Fatalf("%d documents are waiting", n)
	}
	id := f.one(`SELECT "id" FROM "OutletDocument" WHERE "outletId"=$1 AND "supersededAt" IS NULL`, o)
	v := f.count(`SELECT "version" FROM "OutletDocument" WHERE "id"=$1`, id)
	reviewers := []who{f.admin(f.country, iam.PermMerchantsDocumentsReview), f.admin(f.country, iam.PermMerchantsDocumentsReview)}
	ok := 0
	for _, r := range par(6, func(i int) res {
		return f.call(reviewers[i%2], "POST", erp+"/outlet-documents/"+id+"/approve", map[string]any{"version": v})
	}) {
		if r.status == 200 {
			ok++
		} else if r.status != 409 && r.status != 400 {
			t.Errorf("decision: %d %s", r.status, r.raw)
		}
	}
	if ok != 1 || f.count(`SELECT count(*)::int FROM "DocumentDecision"`) != 1 {
		t.Fatalf("%d approvals succeeded", ok)
	}
	// One merchant and its outlet settled at once do not wait for each other.
	at := time.Now().UTC()
	par(8, func(i int) res {
		if i%2 == 0 {
			_, err := f.m.compliance.RecomputeOutletClearance(context.Background(), o, at.Add(time.Duration(i)*time.Second))
			if err != nil {
				t.Error(err)
			}
			return res{}
		}
		f.exec(`UPDATE "Outlet" SET "updatedAt"=now() WHERE "id"=$1`, o)
		return res{}
	})
}

// The file that is sealed is the file that was checked: swapped between the
// two, nothing is kept.
func TestASwappedFileIsRefused(t *testing.T) {
	f := newCfx(t)
	licence := f.rule("MERCHANT", "WARN", nil)
	m := f.merchant()
	f.files.onCopy = func(from string) { f.files.objects[from] = pdf("swapped after the check") }
	r := f.upload(m, mer+"/account-documents", licence, pdf("checked"), nil)
	if r.status != 409 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	if n := f.count(`SELECT count(*)::int FROM "MerchantDocument"`); n != 0 || f.files.keys("evidence/") != 0 {
		t.Fatal("the swapped file was kept")
	}
}

// Expiry, grace and the protection of a replacement, on the outlet's clock.
func TestExpiryAndGrace(t *testing.T) {
	f := newCfx(t)
	permit := f.rule("OUTLET", "SUSPEND_OUTLET", map[string]any{"requiresExpiry": true, "gracePeriodDays": 5})
	law := f.rule("OUTLET", "RESTRICT_ORDERS", map[string]any{"requiresExpiry": true, "legallyMandatory": true})
	m := f.merchant()
	o := f.outlet(m.merchant, "ACTIVE")
	reviewer := f.admin(f.country, iam.PermMerchantsDocumentsReview)
	base := mer + "/outlets/" + o + "/documents"
	now := time.Now().UTC()
	nairobi, _ := time.LoadLocation("Africa/Nairobi")
	day := func(n int) string { return now.In(nairobi).AddDate(0, 0, n).Format(time.DateOnly) }
	// noon of the local day n days from now
	noon := func(n int) time.Time {
		y, mo, d := now.In(nairobi).AddDate(0, 0, n).Date()
		return time.Date(y, mo, d, 12, 0, 0, 0, nairobi).UTC()
	}
	f.want(f.upload(m, base, permit, pdf("no date"), nil), 400, "EXPIRY_REQUIRED")
	f.want(f.upload(m, base, permit, pdf("over"), map[string]any{"expiryDate": day(-1)}), 400, "DOCUMENT_EXPIRED")
	f.give(m, reviewer, base, "outlet-documents", permit, map[string]any{"expiryDate": day(10)})
	f.give(m, reviewer, base, "outlet-documents", law, map[string]any{"expiryDate": day(40)})
	status := func() string { return f.one(`SELECT "status"::text FROM "Outlet" WHERE "id"=$1`, o) }
	at := func(n int, clearance, st string) {
		t.Helper()
		if got := f.settle(o, noon(n)); got != clearance || status() != st {
			t.Fatalf("day %d: %s/%s, want %s/%s", n, got, status(), clearance, st)
		}
	}
	at(0, "CLEARED", "ACTIVE")
	at(10, "CLEARED", "ACTIVE") // its last day counts
	// Reminders: each once, and only the nearest of those due.
	if n := f.count(`SELECT count(*)::int FROM "MerchantNotification" WHERE "merchantId"=$1 AND "metadata"->>'documentTypeId'=$2 AND "metadata" ? 'daysOut'`, m.merchant, permit); n > 2 {
		t.Fatalf("%d reminders for two visits", n)
	}
	at(11, "CLEARED", "ACTIVE") // expired, in grace: it trades
	if f.one(`SELECT "status"::text FROM "OutletDocument" WHERE "documentTypeId"=$1`, permit) != "EXPIRED" {
		t.Fatal("not marked expired")
	}
	at(15, "CLEARED", "ACTIVE") // the last day of grace
	at(16, "PENDING_DOCUMENTS", "SUSPENDED")
	n := f.count(`SELECT count(*)::int FROM "MerchantComplianceCase" WHERE "outletId"=$1 AND "documentTypeId"=$2 AND "status"<>'RESOLVED'`, o, permit)
	if n != 1 {
		t.Fatalf("%d open cases", n)
	}
	// What the law asks for has no grace.
	f.exec(`UPDATE "OutletDocument" SET "expiryDate"=$2::text::timestamp, "status"='APPROVED' WHERE "documentTypeId"=$1`, permit, day(200))
	at(40, "CLEARED", "ACTIVE")
	at(41, "PENDING_DOCUMENTS", "ACTIVE") // RESTRICT_ORDERS closes it; it is not suspended
}

func TestReplacementSentInTimeIsProtected(t *testing.T) {
	f := newCfx(t)
	permit := f.rule("OUTLET", "RESTRICT_ORDERS", map[string]any{"requiresExpiry": true})
	law := f.rule("OUTLET", "RESTRICT_ORDERS", map[string]any{"requiresExpiry": true, "legallyMandatory": true})
	m := f.merchant()
	o := f.outlet(m.merchant, "ACTIVE")
	reviewer := f.admin(f.country, iam.PermMerchantsDocumentsReview)
	base := mer + "/outlets/" + o + "/documents"
	now := time.Now().UTC()
	exp := func(n int) map[string]any {
		return map[string]any{"expiryDate": now.AddDate(0, 0, n).Format(time.DateOnly)}
	}
	f.give(m, reviewer, base, "outlet-documents", permit, exp(3))
	f.give(m, reviewer, base, "outlet-documents", law, exp(300))
	f.want(f.upload(m, base, permit, pdf("renewal"), exp(400)), 200, "")
	for _, c := range []struct {
		days int
		want string
	}{{5, "CLEARED"}, {31, "CLEARED"}, {36, "PENDING_DOCUMENTS"}} {
		s, err := f.m.compliance.OutletState(context.Background(), f.db, o, now.AddDate(0, 0, c.days))
		if err != nil {
			t.Fatal(err)
		}
		if s.Clearance() != c.want {
			t.Errorf("day %d: %s, want %s", c.days, s.Clearance(), c.want)
		}
	}
	// Sending it again does not move the end.
	f.want(f.upload(m, base, permit, pdf("renewal again"), exp(400)), 200, "")
	s, err := f.m.compliance.OutletState(context.Background(), f.db, o, now.AddDate(0, 0, 36))
	if err != nil || s.Clearance() != "PENDING_DOCUMENTS" {
		t.Fatalf("protected again: %v %v", s.Clearance(), err)
	}
	// Never for what the law asks for.
	f.want(f.upload(m, base, law, pdf("law renewal"), exp(400)), 200, "")
	f.exec(`UPDATE "OutletDocument" SET "expiryDate"=$2::text::timestamp WHERE "documentTypeId"=$1 AND "status"='APPROVED'`, permit, now.AddDate(3, 0, 0).Format(time.DateOnly))
	if s, err = f.m.compliance.OutletState(context.Background(), f.db, o, now.AddDate(0, 0, 303)); err != nil || s.Clearance() != "PENDING_DOCUMENTS" {
		t.Fatalf("a legally required document was protected: %v", err)
	}
}

// A merchant's own requirement stops every one of its outlets, and nobody
// else's: not even another merchant of the same legal entity.
func TestMerchantLevelRequirementReachesItsOutletsOnly(t *testing.T) {
	f := newCfx(t)
	f.rule("MERCHANT", "RESTRICT_ORDERS", nil)
	a, b := f.merchant(), f.merchant()
	oa, ob := f.outlet(a.merchant, "ACTIVE"), f.outlet(b.merchant, "ACTIVE")
	reviewer := f.admin(f.country, iam.PermMerchantsDocumentsReview)
	typ := f.one(`SELECT "id" FROM "DocumentTypeConfig"`)
	f.give(b, reviewer, mer+"/account-documents", "documents", typ, nil)
	now := time.Now().UTC()
	if s := f.settle(oa, now); s != compliance.PendingDocuments {
		t.Fatalf("a's outlet: %s", s)
	}
	if s := f.settle(ob, now); s != compliance.Cleared {
		t.Fatalf("b's outlet: %s", s)
	}
	if f.one(`SELECT "status"::text FROM "MerchantAccount" WHERE "id"=$1`, a.merchant) != "ACTIVE" {
		t.Fatal("RESTRICT_ORDERS suspended the merchant")
	}
}

// A member of some outlets sees the inspections of those only: another outlet
// does not exist for them. Documents are the merchant admins' alone.
func TestRestrictedMemberReachesOnlyItsOutlets(t *testing.T) {
	f := newCfx(t)
	f.rule("OUTLET", "SUSPEND_OUTLET", nil)
	m := f.merchant()
	mine, other := f.outlet(m.merchant, "ACTIVE"), f.outlet(m.merchant, "ACTIVE")
	manager := f.user()
	member := f.one(`INSERT INTO "MerchantMember" ("merchantId","merchantUserId","role","status","outletScope","joinedAt") VALUES ($1,$2,'OUTLET_MANAGER','ACTIVE','RESTRICTED',now()) RETURNING "id"`, m.merchant, manager.id)
	f.exec(`INSERT INTO "MerchantMemberOutlet" ("memberId","merchantId","outletId") VALUES ($1,$2,$3)`, member, m.merchant, mine)
	f.want(f.call(manager, "GET", mer+"/outlets/"+other+"/inspections", nil), 404, "NOT_FOUND")
	f.want(f.call(manager, "GET", mer+"/outlets/"+mine+"/inspections", nil), 200, "")
	f.want(f.call(manager, "GET", mer+"/outlets/"+mine+"/documents/status", nil), 403, "MERCHANT_PERMISSION_DENIED")
	f.want(f.call(manager, "POST", mer+"/outlets/"+mine+"/documents/presign", map[string]any{"documentTypeId": "x", "fileType": "application/pdf", "fileSize": 1000}), 403, "MERCHANT_PERMISSION_DENIED")
	f.want(f.call(m, "GET", mer+"/outlets/"+f.outlet(f.merchant().merchant, "ACTIVE")+"/documents/status", nil), 404, "NOT_FOUND")
}
