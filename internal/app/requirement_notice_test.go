package app

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

type told struct{ merchant, outlet, title, message string }

// changes are the notices of coming requirements, oldest first.
func (f *cfx) changes() (out []told) {
	f.t.Helper()
	rows, err := f.db.Query(context.Background(), `SELECT "merchantId", COALESCE("metadata"->>'outletId',''), "title", "message" FROM "MerchantNotification"
		WHERE "type"='COMPLIANCE_REQUIREMENT_CHANGED' ORDER BY "createdAt", "id"`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var n told
		if err := rows.Scan(&n.merchant, &n.outlet, &n.title, &n.message); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

// job is the scheduled settlement of every merchant and outlet, a few times.
func (f *cfx) job() {
	for range 3 {
		ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
		f.m.compliance.RunJobs(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)))
		cancel()
	}
}

// Whoever a scheduled requirement will act on is told what changes, for which
// outlet and from when: once, however often and by however many settlements at
// a time. Nobody else is, and it moves neither the day nor what happens then.
func TestAScheduledRequirementIsAnnounced(t *testing.T) {
	f := newCfx(t)
	r, os := ruled(f, "WARN", nil)
	mine := f.one(`SELECT "merchantId" FROM "Outlet" WHERE "id"=$1`, os[0])
	other := f.merchant()
	theirs := f.outlet(other.merchant, "ACTIVE")
	closed := f.outlet(other.merchant, "ACTIVE")
	f.exec(`UPDATE "Outlet" SET "status"='DECOMMISSIONED', "decommissionedAt"=now(), "decommissionReason"='Closed' WHERE "id"=$1`, closed)
	banned := f.merchant()
	f.outlet(banned.merchant, "ACTIVE")
	f.exec(`UPDATE "MerchantAccount" SET "status"='BANNED', "bannedAt"=now(), "banReason"='Fraud' WHERE "id"=$1`, banned.merchant)
	abroad := f.merchant()
	f.outlet(abroad.merchant, "ACTIVE")
	f.exec(`UPDATE "MerchantAccount" SET "countryId"=$2 WHERE "id"=$1`, abroad.merchant, f.elsewhere)
	uptown := f.outlet(other.merchant, "ACTIVE")
	f.exec(`UPDATE "Outlet" SET "cityId"=$2 WHERE "id"=$1`, uptown, f.city2)
	f.job()
	if got := f.changes(); len(got) != 0 {
		t.Fatalf("told of nothing: %v", got)
	}

	// For one city only, and with two weeks' notice.
	add := map[string]any{"cityId": f.city, "acknowledgedImpact": map[string]any{"merchants": 2, "outlets": 3}}
	f.want(r.send(r.writer, "POST", r.path, 0, add), 200, "")
	rules := `SELECT md5(string_agg(x::text, '|' ORDER BY x."id")) FROM "DocumentRequirement" x`
	decided := f.one(rules)
	var wg sync.WaitGroup
	for range 4 {
		for _, o := range []string{os[0], os[1], theirs, uptown, closed} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := f.m.compliance.RecomputeOutletClearance(context.Background(), o, time.Now().UTC()); err != nil {
					t.Error(err)
				}
			}()
		}
	}
	wg.Wait()
	f.job()

	want := map[string]string{os[0]: mine, os[1]: mine, theirs: other.merchant}
	got := f.changes()
	if len(got) != len(want) {
		t.Fatalf("%d notices, want one for each of 3 outlets: %v", len(got), got)
	}
	date := f.one(`SELECT to_char(("effectiveFrom" AT TIME ZONE 'UTC') AT TIME ZONE 'Africa/Nairobi', 'FMDD FMMonth YYYY "at" HH24:MI') FROM "DocumentRequirement" WHERE "cityId"=$1`, f.city)
	doc := f.one(`SELECT "name" FROM "DocumentTypeConfig" WHERE "id"=$1`, r.docType)
	for _, n := range got {
		name := f.one(`SELECT "name" FROM "Outlet" WHERE "id"=$1`, n.outlet)
		if want[n.outlet] != n.merchant || n.title != doc+": stricter rules from "+date ||
			n.message != "The rules on "+doc+" for "+name+" get stricter from "+date+". Upload it now, so that we can review it in time. If it is not in order by "+date+", the outlet is suspended." {
			t.Errorf("%+v", n)
		}
		delete(want, n.outlet)
	}
	if n := f.count(`SELECT count(*)::int FROM "OutboxMessage" o JOIN "MerchantNotification" n ON n."id"=o."payload"->>'notificationId' WHERE n."type"='COMPLIANCE_REQUIREMENT_CHANGED' AND o."key"=n."merchantId"`); n != 3 {
		t.Errorf("%d emails queued for 3 notices", n)
	}
	if f.one(rules) != decided {
		t.Error("announcing it changed the requirement")
	}
	enforced := func() bool { return !f.gates(os[0], 13) && f.gates(os[0], 15) && !f.gates(uptown, 15) }
	if !enforced() {
		t.Error("not enforced on its day, for its city")
	}
	f.exec(`DELETE FROM "MerchantNotification"`)
	if !enforced() {
		t.Error("whether it is enforced depends on who was told")
	}
}

// What was announced stays true: a new day replaces it, a change that is called
// off is said to be, and who joins meanwhile is told as well.
func TestAnnouncementsFollowTheSchedule(t *testing.T) {
	f := newCfx(t)
	r, os := ruled(f, "WARN", nil)
	settle := func(want int) told {
		t.Helper()
		for range 2 {
			f.settle(os[0], time.Now().UTC())
		}
		got := f.changes()
		if len(got) != want {
			t.Fatalf("%d notices, want %d: %v", len(got), want, got)
		}
		return got[len(got)-1]
	}
	f.want(r.put(r.writer, 1, nil), 200, "")
	settle(1)
	later := time.Now().UTC().AddDate(0, 0, 40)
	f.want(r.put(r.writer, 2, map[string]any{"effectiveFrom": later}), 200, "")
	nairobi := time.FixedZone("EAT", 3*3600)
	if n := settle(2); !strings.Contains(n.title, later.In(nairobi).Format("2 January 2006 at 15:04")) || !strings.HasSuffix(n.message, " This replaces what we told you before.") {
		t.Errorf("put off: %+v", n)
	}
	// Other words for the same demand on the same day are no news.
	from := f.one(`SELECT to_char("effectiveFrom",'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') FROM "DocumentRequirement" WHERE "documentTypeId"=$1 AND "effectiveTo" IS NULL`, r.docType)
	f.want(r.put(r.writer, 3, map[string]any{"effectiveFrom": from, "severity": "MEDIUM"}), 200, "")
	settle(2)
	f.want(r.send(r.writer, "POST", r.path+"/"+r.id+"/end", 4, nil), 200, "")
	if n := settle(3); !strings.Contains(n.title, ": no change on ") || !strings.Contains(n.message, "no longer applies") {
		t.Errorf("called off: %+v", n)
	}

	// And for a merchant whose application is approved during the notice.
	licence := f.rule("MERCHANT", "SUSPEND_MERCHANT", nil)
	next := f.rule("MERCHANT", "SUSPEND_MERCHANT", map[string]any{"effectiveFrom": time.Now().UTC().AddDate(0, 0, 9).Format("2006-01-02T15:04:05.000")})
	_, app, approve := f.underReview(licence)
	f.want(approve(), 200, "")
	m, _ := f.merchantOf(app)
	got := f.changes()
	if n := got[len(got)-1]; len(got) != 4 || n.merchant != m || n.outlet != "" || !strings.HasSuffix(n.message, "your account is suspended.") ||
		!strings.HasPrefix(n.title, f.one(`SELECT "name" FROM "DocumentTypeConfig" WHERE "id"=$1`, next)+" is required from ") {
		t.Errorf("who joined: %+v", got)
	}
}

// Being told is of use only if something can be done: a document asked for from
// a later day is taken now, and holds on that day. The law's 24 hours included.
func TestADocumentIsTakenBeforeItIsAskedFor(t *testing.T) {
	f := newCfx(t)
	m := f.merchant()
	o, idle := f.outlet(m.merchant, "ACTIVE"), f.outlet(m.merchant, "ACTIVE")
	policy := f.admin(f.country, iam.PermSettingsDocumentsRead, iam.PermSettingsDocumentsWrite, iam.PermSettingsDocumentsLegalPolicy)
	reviewer := f.admin(f.country, iam.PermMerchantsDocumentsView, iam.PermMerchantsDocumentsReview)
	created := f.want(f.call(policy, "POST", "/api/admin/v1/document-types", map[string]any{"name": "Fire certificate", "countryId": f.country, "scope": "OUTLET",
		"requirement": map[string]any{"enforcementAction": "SUSPEND_OUTLET", "legallyMandatory": true, "severity": "CRITICAL", "requiresExpiry": true,
			"changeReason": "The Fire Act comes into force tomorrow", "acknowledgedImpact": map[string]any{"merchants": 1, "outlets": 2}}}), 201, "")
	typ := created.data["id"].(string)
	for _, x := range []string{o, idle} {
		if s := f.settle(x, time.Now().UTC()); s != "CLEARED" {
			t.Fatalf("stopped a day early: %s", s)
		}
	}
	got := f.changes()
	if len(got) != 2 || !strings.Contains(got[0].message, "It is then required by law. The document needs an expiry date. Upload it now") || !strings.Contains(got[0].message, "If it is not approved by ") {
		t.Fatalf("told: %v", got)
	}

	base := mer + "/outlets/" + o + "/documents"
	row := func() map[string]any {
		t.Helper()
		rows := f.want(f.call(m, "GET", base+"/status", nil), 200, "").list
		if len(rows) != 1 {
			t.Fatalf("%d rows", len(rows))
		}
		return rows[0].(map[string]any)
	}
	now := row()
	next, _ := now["upcomingChange"].(map[string]any)
	if now["actionStatus"] != "NOT_UPLOADED" || now["isRequired"] != false || now["blocking"] != false || now["deadline"] != nil ||
		next["legallyMandatory"] != true || next["requiresExpiry"] != true || next["met"] != false || next["deadline"] != next["effectiveFrom"] {
		t.Fatalf("shown: %v", now)
	}
	f.want(f.upload(m, base, typ, pdf("undated"), nil), 400, "EXPIRY_REQUIRED")
	f.want(f.call(m, "POST", base+"/presign", map[string]any{"documentTypeId": f.rule("MERCHANT", "WARN", nil), "fileType": "application/pdf", "fileSize": 9}), 400, "DOCUMENT_TYPE_INVALID")
	f.give(m, reviewer, base, "outlet-documents", typ, map[string]any{"expiryDate": time.Now().UTC().AddDate(1, 0, 0).Format(time.DateOnly)})
	if now = row(); now["actionStatus"] != "APPROVED" || now["upcomingChange"].(map[string]any)["met"] != true {
		t.Fatalf("shown after approval: %v", now)
	}
	if n := len(f.changes()); n != 2 {
		t.Fatalf("%d notices after the upload", n)
	}
	if f.gates(o, 2) || !f.gates(idle, 2) {
		t.Fatal("on the day only the outlet without it should be stopped")
	}
	if i := slices.IndexFunc(f.changes(), func(n told) bool { return n.outlet == o }); i < 0 {
		t.Fatal("no notice for the outlet")
	}
}
