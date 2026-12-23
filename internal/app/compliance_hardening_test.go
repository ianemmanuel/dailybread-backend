package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// refusedBy is the SQLSTATE and constraint a direct statement was refused with.
func (f *cfx) refusedBy(sql string, args ...any) (code, constraint string) {
	f.t.Helper()
	_, err := f.db.Exec(context.Background(), sql, args...)
	var pg *pgconn.PgError
	if err == nil {
		return "", ""
	}
	if !errors.As(err, &pg) {
		f.t.Fatalf("%v\n%s", err, sql)
	}
	return pg.Code, pg.ConstraintName
}

// ─── Settlement and the connection pool ──────────────────────────────────────

// Suspending an outlet tells the country's managers, who are looked up while
// the settlement's transaction is open. With a second connection for that, more
// settlements than connections wait on each other for ever.
func TestSettlementsNeedOneConnectionEach(t *testing.T) {
	for _, c := range []struct {
		name        string
		settlements int
		pool        string
	}{{"one connection", 1, "pool_max_conns=1"}, {"four times the pool", 12, "pool_max_conns=3"}} {
		t.Run(c.name, func(t *testing.T) {
			f := newCfx(t, c.pool)
			f.rule("OUTLET", "SUSPEND_OUTLET", nil)
			manager := f.admin(f.country, iam.PermMerchantsComplianceManage)
			var outlets []string
			for range c.settlements {
				outlets = append(outlets, f.outlet(f.merchant().merchant, "ACTIVE"))
			}
			// Trading since long ago (the column's default is the database's clock, not ours).
			f.exec(`UPDATE "Outlet" SET "createdAt"='2024-01-01', "clearanceStatus"='CLEARED'`)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			start, errs := make(chan struct{}), make([]error, len(outlets))
			var wg sync.WaitGroup
			for i, o := range outlets {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					_, errs[i] = f.m.compliance.RecomputeOutletClearance(ctx, o, time.Now().UTC())
				}()
			}
			close(start)
			wg.Wait()
			if err := errors.Join(errs...); err != nil {
				t.Fatalf("settlements starved each other: %v", err)
			}
			for what, sql := range map[string]string{
				"suspended outlets":     `SELECT count(*)::int FROM "Outlet" WHERE "status"='SUSPENDED'`,
				"open suspensions":      `SELECT count(*)::int FROM "OutletSuspension" WHERE "liftedAt" IS NULL AND "source"='COMPLIANCE'`,
				"open cases":            `SELECT count(*)::int FROM "MerchantComplianceCase" WHERE "status"='OPEN'`,
				"clearance events":      `SELECT count(DISTINCT "key")::int FROM "OutboxMessage" WHERE "topic"='compliance.outlet_clearance.changed'`,
				"notices to the seller": `SELECT count(DISTINCT "merchantId")::int FROM "MerchantNotification"`,
			} {
				if n := f.count(sql); n != c.settlements {
					t.Errorf("%d %s, want %d", n, what, c.settlements)
				}
			}
			if n := f.count(`SELECT count(*)::int FROM "AdminNotification" WHERE "adminUserId"=$1 AND "type"='OUTLET_AUTO_SUSPENDED'`, manager.id); n != c.settlements {
				t.Errorf("the manager was told %d times, want %d", n, c.settlements)
			}
		})
	}
}

// The managers' notice is the last thing a suspension writes. When it fails,
// nothing before it stands; the next settlement does it all, once.
func TestAFailedSettlementLeavesNothing(t *testing.T) {
	f := newCfx(t)
	f.rule("OUTLET", "SUSPEND_OUTLET", nil)
	f.admin(f.country, iam.PermMerchantsComplianceManage)
	o := f.outlet(f.merchant().merchant, "ACTIVE")
	f.exec(`UPDATE "Outlet" SET "createdAt"='2024-01-01'`)
	f.exec(`CREATE FUNCTION fail_notice() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no notices today'; END $$`)
	f.exec(`CREATE TRIGGER fail_notice BEFORE INSERT ON "AdminNotification" FOR EACH ROW EXECUTE FUNCTION fail_notice()`)
	written := func() int {
		return f.count(`SELECT ((SELECT count(*) FROM "OutletSuspension") + (SELECT count(*) FROM "MerchantComplianceCase") + (SELECT count(*) FROM "OutboxMessage")
			+ (SELECT count(*) FROM "MerchantNotification") + (SELECT count(*) FROM "AdminNotification") + (SELECT count(*) FROM "AuditLog"))::int`)
	}
	before := written()
	if _, err := f.m.compliance.RecomputeOutletClearance(context.Background(), o, time.Now().UTC()); err == nil {
		t.Fatal("the notice did not fail, so this proves nothing")
	}
	if s := f.one(`SELECT "status"::text FROM "Outlet" WHERE "id"=$1`, o); s != "ACTIVE" || written() != before {
		t.Fatalf("half a settlement stands: outlet %s, %d rows", s, written()-before)
	}
	f.exec(`DROP TRIGGER fail_notice ON "AdminNotification"`)
	f.settle(o, time.Now().UTC())
	if s := f.one(`SELECT "status"::text FROM "Outlet" WHERE "id"=$1`, o); s != "SUSPENDED" || f.count(`SELECT count(*)::int FROM "OutletSuspension"`) != 1 {
		t.Fatalf("the next one did not finish it: %s", s)
	}
}

// ─── Notifying about a case while its merchant is settled ────────────────────

// gate holds every MerchantNotification insert until it is opened.
func (f *cfx) gate() (open func()) {
	f.t.Helper()
	ctx := context.Background()
	f.exec(`CREATE FUNCTION wait_at_gate() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_advisory_xact_lock_shared(4242); RETURN NEW; END $$`)
	f.exec(`CREATE TRIGGER wait_at_gate BEFORE INSERT ON "MerchantNotification" FOR EACH ROW EXECUTE FUNCTION wait_at_gate()`)
	c, err := f.db.Acquire(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := c.Exec(ctx, `SELECT pg_advisory_lock(4242)`); err != nil {
		f.t.Fatal(err)
	}
	var once sync.Once
	open = func() {
		once.Do(func() {
			_, _ = c.Exec(ctx, `SELECT pg_advisory_unlock(4242)`)
			c.Release()
		})
	}
	f.t.Cleanup(open)
	return open
}

// waiting waits until n sessions of this database wait for a lock.
func (f *cfx) waiting(n int, advisory bool) {
	f.t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if f.count(`SELECT count(*)::int FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND (wait_event='advisory')=$1`, advisory) == n {
			return
		}
	}
	f.t.Fatalf("never saw %d sessions waiting (advisory %v): the interleaving did not happen", n, advisory)
}

// Notify takes the merchant before the case, as a settlement does. The two are
// made to overlap, in either order: the first is stopped at its notification,
// with its locks held, and the second runs into them.
func TestNotifyAndSettlementDoNotDeadlock(t *testing.T) {
	for _, notifyFirst := range []bool{true, false} {
		name := map[bool]string{true: "notify first", false: "settlement first"}[notifyFirst]
		t.Run(name, func(t *testing.T) {
			f := newCfx(t)
			licence := f.rule("MERCHANT", "RESTRICT_ORDERS", nil)
			permit := f.rule("MERCHANT", "RESTRICT_ORDERS", nil)
			m := f.merchant()
			ann := f.admin(f.country, iam.PermMerchantsComplianceRead, iam.PermMerchantsComplianceClaim, iam.PermMerchantsComplianceManage, iam.PermMerchantsDocumentsReview)
			// Giving one document settles the merchant: the other becomes a case.
			f.give(m, ann, mer+"/account-documents", "documents", permit, nil)
			c := f.one(`SELECT "id" FROM "MerchantComplianceCase" WHERE "merchantId"=$1 AND "documentTypeId"=$2 AND "status"='OPEN'`, m.merchant, licence)
			f.want(f.call(ann, "POST", erp+"/compliance/cases/claim", map[string]any{"caseId": c}), 200, "")
			d := f.want(f.upload(m, mer+"/account-documents", licence, pdf("licence"), nil), 200, "")
			before := f.count(`SELECT count(*)::int FROM "MerchantNotification"`)

			notify := func() res { return f.call(ann, "POST", erp+"/compliance/notify", map[string]any{"caseId": c}) }
			// Approving settles the merchant and closes the very case.
			approve := func() res {
				return f.call(ann, "POST", erp+"/documents/"+d.data["id"].(string)+"/approve", map[string]any{"version": d.data["version"]})
			}
			first, second := notify, approve
			if !notifyFirst {
				first, second = approve, notify
			}
			open := f.gate()
			one, two := make(chan res, 1), make(chan res, 1)
			go func() { one <- first() }()
			f.waiting(1, true)
			go func() { two <- second() }()
			f.waiting(1, false)
			open()
			a, b := <-one, <-two

			f.want(a, 200, "")
			want := 2 // the reminder and the approval's
			if notifyFirst {
				f.want(b, 200, "")
			} else {
				f.want(b, 400, "INVALID_STATUS") // settled: nothing is left to remind of
				want = 1
			}
			if n := f.count(`SELECT count(*)::int FROM "MerchantNotification"`) - before; n != want {
				t.Errorf("%d notifications, want %d", n, want)
			}
			if s := f.one(`SELECT "status"::text FROM "MerchantComplianceCase" WHERE "id"=$1`, c); s != "RESOLVED" {
				t.Errorf("the case is %s", s)
			}
			if n := f.count(`SELECT "notifiedCount" FROM "MerchantComplianceCase" WHERE "id"=$1`, c); n != want-1 {
				t.Errorf("notified %d times, want %d", n, want-1)
			}
			if n := f.count(`SELECT count(*)::int FROM "AuditLog" WHERE "action"='compliance_case.merchant_notified'`); n != want-1 {
				t.Errorf("%d audit rows of the reminder, want %d", n, want-1)
			}
		})
	}
}

// ─── Taking over a visit ─────────────────────────────────────────────────────

func TestTakingOverAnInspection(t *testing.T) {
	f := newCfx(t)
	m := f.merchant()
	keys := []iam.PermissionKey{iam.PermMerchantsOutletsRead, iam.PermMerchantsOutletsInspect}
	ann, ben, cat := f.admin(f.country, keys...), f.admin(f.country, keys...), f.admin(f.country, keys...)
	boss := f.admin(f.country, append(keys, iam.PermMerchantsInspectionsWaive)...)
	why := "Ann is on leave until the end of the month"
	visit := func(of who) string {
		t.Helper()
		b := map[string]any{}
		if of.id != "" {
			b["inspectorAdminId"] = of.id
		}
		r := f.want(f.call(ann, "POST", erp+"/outlets/"+f.outlet(m.merchant, "PENDING_ACTIVATION")+"/inspections", b), 201, "")
		return erp + "/outlet-inspections/" + r.data["id"].(string)
	}
	give := func(by who, i string, to who, reason string) res {
		return f.call(by, "PATCH", i, map[string]any{"inspectorAdminId": to.id, "reason": reason})
	}
	inspector := func(i string) string {
		return f.one(`SELECT "inspectorAdminId" FROM "OutletInspection" WHERE "id"=$1`, i[strings.LastIndex(i, "/")+1:])
	}

	// An ordinary inspector takes nobody's visit, for themselves or for another,
	// and so cannot cancel it that way.
	i := visit(ann)
	for _, to := range []who{ben, cat} {
		f.want(give(ben, i, to, why), 403, "NOT_THE_INSPECTOR")
	}
	f.want(f.call(ben, "POST", i+"/cancel", map[string]any{"reason": why}), 403, "NOT_THE_INSPECTOR")
	// With the permission, not without saying why.
	for _, no := range []string{"", "on leave"} {
		f.want(give(boss, i, boss, no), 400, "REASON_REQUIRED")
	}
	if inspector(i) != ann.id || f.count(`SELECT count(*)::int FROM "AuditLog" WHERE "action"='outlet_inspection.reassigned'`) != 0 {
		t.Fatal("a refused takeover left its mark")
	}
	f.want(give(boss, i, boss, why), 200, "")
	if inspector(i) != boss.id {
		t.Fatal("not taken over")
	}
	if n := f.count(`SELECT count(*)::int FROM "AuditLog" WHERE "action"='outlet_inspection.reassigned' AND "adminUserId"=$1 AND "metadata"->>'reason'=$2 AND "metadata"->>'overrodeInspector'='true'
		AND "changes"->'before'->>'inspectorAdminId'=$3 AND "changes"->'after'->>'inspectorAdminId'=$1`, boss.id, why, ann.id); n != 1 {
		t.Fatal("the takeover is not on record with who, from whom and why")
	}
	// It is the new inspector's to cancel, and not the old one's any more.
	f.want(f.call(ann, "POST", i+"/cancel", map[string]any{"reason": why}), 403, "NOT_THE_INSPECTOR")
	f.want(f.call(boss, "POST", i+"/cancel", nil), 200, "")

	// What was legitimate stays so: one's own visit, nobody's, and a new date.
	i = visit(ann)
	f.want(f.call(ben, "PATCH", i, map[string]any{"inspectorAdminId": ann.id, "scheduledFor": time.Now().UTC().AddDate(0, 0, 3).Format(time.DateOnly)}), 200, "")
	f.want(f.call(ann, "POST", i+"/cancel", nil), 200, "")
	i = visit(ann)
	f.want(give(ann, i, ben, ""), 200, "")
	f.want(f.call(ben, "POST", i+"/start", nil), 200, "")
	i = visit(who{})
	f.want(give(cat, i, cat, ""), 200, "")
	if inspector(i) != cat.id {
		t.Fatal("an unassigned visit was not taken")
	}
}

// ─── A document that was sent back ───────────────────────────────────────────

func TestASentBackDocumentNeedsANewVersion(t *testing.T) {
	f := newCfx(t)
	licence := f.rule("MERCHANT", "RESTRICT_ORDERS", nil)
	permit := f.rule("OUTLET", "RESTRICT_ORDERS", nil)
	m := f.merchant()
	o := f.outlet(m.merchant, "ACTIVE")
	reviewer := f.admin(f.country, iam.PermMerchantsDocumentsReview)
	for _, c := range []struct{ base, kind, docType, table string }{
		{mer + "/account-documents", "documents", licence, "MerchantDocument"},
		{mer + "/outlets/" + o + "/documents", "outlet-documents", permit, "OutletDocument"},
	} {
		act := func(r res, what string, more map[string]any) res {
			b := map[string]any{"version": r.data["version"]}
			for k, v := range more {
				b[k] = v
			}
			return f.call(reviewer, "POST", erp+"/"+c.kind+"/"+r.data["id"].(string)+"/"+what, b)
		}
		old := f.want(f.upload(m, c.base, c.docType, pdf("blurred "+c.kind), nil), 200, "")
		f.want(act(old, "reject", map[string]any{"reasonCode": "ILLEGIBLE"}), 200, "")
		if f.one(`SELECT "message" FROM "DocumentDecision" WHERE "reasonCode"='ILLEGIBLE' AND COALESCE("merchantDocumentId","outletDocumentId")=$1`, old.data["id"]) != "The document cannot be read" ||
			f.count(`SELECT count(*)::int FROM "MerchantNotification" WHERE "message" LIKE '%The document cannot be read' AND "metadata"->>'documentId'=$1`, old.data["id"]) != 1 {
			t.Fatalf("%s: a reason without words of its own is not told", c.kind)
		}
		f.want(act(old, "approve", nil), 409, "NEW_VERSION_REQUIRED")
		if s := f.one(`SELECT "status"::text FROM "`+c.table+`" WHERE "id"=$1`, old.data["id"]); s != "REJECTED" {
			t.Fatalf("%s: the sent back one is %s", c.kind, s)
		}
		fresh := f.want(f.upload(m, c.base, c.docType, pdf("sharp "+c.kind), nil), 200, "")
		if r := act(old, "approve", nil); r.status != 409 {
			t.Fatalf("%s: the old version was approved beside the new one: %d", c.kind, r.status)
		}
		f.want(act(fresh, "approve", nil), 200, "")
		if n := f.count(`SELECT count(*)::int FROM "DocumentDecision" WHERE "kind"='VERIFIED' AND COALESCE("merchantDocumentId","outletDocumentId")=$1`, old.data["id"]); n != 0 {
			t.Fatalf("%s: the deficient file has an approval on record", c.kind)
		}
	}
}

// Two ways back, kept apart. Sending a document back says the file will not do:
// it takes another. Returning the application asks a question: a document that
// was not sent back is resubmitted and approved as it is.
func TestReturningAnApplicationAsksForNoNewFile(t *testing.T) {
	f := newCfx(t)
	licence, permit := f.rule("MERCHANT", "RESTRICT_ORDERS", nil), f.rule("MERCHANT", "RESTRICT_ORDERS", nil)
	u, app := f.apply()
	reviewer := f.admin(f.country, iam.PermMerchantsApplicationsRead, iam.PermMerchantsApplicationsClaim, iam.PermMerchantsApplicationsReview, iam.PermMerchantsApplicationsApprove)
	docs := mer + "/documents"
	fine := f.want(f.upload(u, docs, licence, pdf("licence"), nil), 200, "")
	blurred := f.want(f.upload(u, docs, permit, pdf("blurred"), nil), 200, "")
	submit := func() res { return f.call(u, "POST", mer+"/application/submit", nil) }
	approve := func(r res) res {
		return f.call(reviewer, "POST", erp+"/documents/"+r.data["id"].(string)+"/approve", map[string]any{"version": r.data["version"]})
	}
	f.want(submit(), 200, "")
	f.want(f.call(reviewer, "POST", erp+"/applications/"+app+"/claim", nil), 200, "")
	f.want(f.call(reviewer, "POST", erp+"/documents/"+blurred.data["id"].(string)+"/reject", map[string]any{"version": blurred.data["version"], "reasonCode": "ILLEGIBLE"}), 200, "")
	f.want(approve(blurred), 409, "NEW_VERSION_REQUIRED")
	sub := f.one(`SELECT s."id" FROM "ReviewSubmission" s JOIN "ReviewCase" c ON c."id"=s."caseId" WHERE c."merchantApplicationId"=$1 ORDER BY s."round" DESC LIMIT 1`, app)
	f.want(f.call(reviewer, "POST", erp+"/applications/"+app+"/needs-revision", map[string]any{"submissionId": sub, "reasonCode": "OTHER", "revisionNotes": "Which of your two trading names is on the licence?"}), 200, "")

	if r := submit(); r.status != 400 {
		t.Fatalf("resubmitted with the file that was sent back: %d %s", r.status, r.raw)
	}
	sharp := f.want(f.upload(u, docs, permit, pdf("sharp"), nil), 200, "")
	f.want(submit(), 200, "")
	f.want(f.call(reviewer, "POST", erp+"/applications/"+app+"/review", nil), 200, "")
	f.want(approve(fine), 200, "") // the same file, never sent back
	f.want(approve(sharp), 200, "")
}

// ─── What the law requires has no grace, in the database too ─────────────────

func TestTheDatabaseGivesTheLawNoGrace(t *testing.T) {
	f := newCfx(t)
	const check = "DocumentRequirement_legal_grace_check"
	insert := func(legal bool, grace int) (string, string) {
		typ := f.one(`INSERT INTO "DocumentTypeConfig" ("name","code","scope","countryId") VALUES ($1,$1,'OUTLET',$2) RETURNING "id"`, "ZZ law "+string(rune('a'+f.seq()%26)), f.country)
		return f.refusedBy(`INSERT INTO "DocumentRequirement" ("ruleId","version","documentTypeId","scope","countryId","isRequired","legallyMandatory","severity","requiresExpiry","expiryWarningDays",
			"gracePeriodDays","enforcementAction","effectiveFrom") VALUES (gen_random_uuid()::text,1,$1,'OUTLET',$2,true,$3,'CRITICAL',false,30,$4,'SUSPEND_OUTLET',now())`, typ, f.country, legal, grace)
	}
	for _, c := range []struct {
		legal bool
		grace int
		want  string
	}{{true, 0, ""}, {false, 30, ""}, {false, 0, ""}, {true, 1, check}, {true, 365, check}} {
		if _, got := insert(c.legal, c.grace); got != c.want {
			t.Errorf("legal %v with %d days: refused by %q, want %q", c.legal, c.grace, got, c.want)
		}
	}
	for what, sql := range map[string]string{
		"grace for a legal one":      `UPDATE "DocumentRequirement" SET "gracePeriodDays"=7 WHERE "legallyMandatory"`,
		"the law for one with grace": `UPDATE "DocumentRequirement" SET "legallyMandatory"=true WHERE "gracePeriodDays"=30`,
	} {
		if code, got := f.refusedBy(sql); code != "23514" || got != check {
			t.Errorf("%s: %s %s", what, code, got)
		}
	}

	admin := f.admin(f.country, iam.PermSettingsDocumentsRead, iam.PermSettingsDocumentsWrite)
	create := func(name string, grace any) res {
		rule := map[string]any{"legallyMandatory": true, "enforcementAction": "SUSPEND_OUTLET", "severity": "CRITICAL"}
		if grace != nil {
			rule["gracePeriodDays"] = grace
		}
		return f.call(admin, "POST", "/api/admin/v1/document-types", map[string]any{"name": name, "countryId": f.country, "scope": "OUTLET", "requirement": rule})
	}
	f.want(create("Fire permit", 3), 400, "VALIDATION_ERROR")
	for name, grace := range map[string]any{"Health permit": 0, "Food permit": nil} {
		r := f.want(create(name, grace), 201, "")
		if n := f.count(`SELECT "gracePeriodDays" FROM "DocumentRequirement" WHERE "documentTypeId"=$1 AND "legallyMandatory"`, r.data["id"]); n != 0 {
			t.Errorf("%s: %d days", name, n)
		}
	}
}

// ─── Append-only records ─────────────────────────────────────────────────────

func TestAppendOnlyRecords(t *testing.T) {
	f := newCfx(t)
	licence := f.rule("MERCHANT", "RESTRICT_ORDERS", nil)
	u, _, _ := f.underReview(licence) // freezes a set and decides a document
	for table, change := range map[string]string{
		"DocumentDecision":          `"internalNote"='rewritten'`,
		"ApplicationRequirementSet": `"requirements"='[]'`,
	} {
		sum := `SELECT md5(string_agg(x::text, '|' ORDER BY x."id")) FROM "` + table + `" x`
		before := f.one(sum)
		for _, sql := range []string{`UPDATE "` + table + `" SET ` + change, `UPDATE "` + table + `" SET "id"="id"`, `DELETE FROM "` + table + `"`} {
			if code, _ := f.refusedBy(sql); code != "23001" {
				t.Errorf("%s: %q, want 23001", sql, code)
			}
		}
		if f.one(sum) != before {
			t.Errorf("%s changed", table)
		}
	}
	// Who submitted is part of the record: their row cannot take it along.
	if code, _ := f.refusedBy(`DELETE FROM "MerchantUser" WHERE "id"=$1`, u.id); code != "23503" && code != "23001" {
		t.Errorf("deleting who submitted: %q", code)
	}
}

// ─── Asking more of merchants already trading ────────────────────────────────

func (f *cfx) gates(outlet string, day int) bool {
	f.t.Helper()
	s, err := f.m.compliance.OutletState(context.Background(), f.db, outlet, time.Now().UTC().AddDate(0, 0, day))
	if err != nil {
		f.t.Fatal(err)
	}
	return s.Gates()
}

type rule struct {
	f                      *cfx
	docType, id, path, why string
	writer, policy         who
}

// ruled is a requirement with two live outlets that lack its document, and who
// may change it.
func ruled(f *cfx, action string, set map[string]any) (r rule, outlets []string) {
	typ := f.rule("OUTLET", action, set)
	m := f.merchant()
	outlets = []string{f.outlet(m.merchant, "ACTIVE"), f.outlet(m.merchant, "ACTIVE")}
	f.exec(`UPDATE "Outlet" SET "createdAt"='2024-01-01'`)
	id := f.one(`SELECT "ruleId" FROM "DocumentRequirement" WHERE "documentTypeId"=$1`, typ)
	path := "/api/admin/v1/document-types/" + typ + "/requirements"
	return rule{f: f, docType: typ, id: id, path: path, why: "Inspectors found unlicensed kitchens in June",
		writer: f.admin(f.country, iam.PermSettingsDocumentsRead, iam.PermSettingsDocumentsWrite),
		policy: f.admin(f.country, iam.PermSettingsDocumentsRead, iam.PermSettingsDocumentsWrite, iam.PermSettingsDocumentsLegalPolicy)}, outlets
}

func (r rule) put(by who, version int, more map[string]any) res {
	return r.send(by, "PUT", r.path+"/"+r.id, version, more)
}

func (r rule) send(by who, method, path string, version int, more map[string]any) res {
	b := map[string]any{"isRequired": true, "severity": "CRITICAL", "enforcementAction": "SUSPEND_OUTLET", "requiresExpiry": false, "gracePeriodDays": 0,
		"changeReason": r.why, "reason": r.why, "version": version, "acknowledgedImpact": map[string]any{"merchants": 1, "outlets": 2}}
	for k, v := range more {
		b[k] = v
	}
	return r.f.call(by, method, path, b)
}

func (r rule) versions() int {
	return r.f.count(`SELECT count(*)::int FROM "DocumentRequirement" WHERE "documentTypeId"=$1`, r.docType)
}

// startsIn is whether the open version of the rule begins that far from now.
func (r rule) startsIn(d time.Duration) bool {
	return r.f.count(`SELECT count(*)::int FROM "DocumentRequirement" WHERE "documentTypeId"=$1 AND "effectiveTo" IS NULL
		AND "effectiveFrom" BETWEEN (now() AT TIME ZONE 'UTC') + $2::float8 * interval '1 second' - interval '1 minute' AND (now() AT TIME ZONE 'UTC') + $2::float8 * interval '1 second' + interval '1 minute'`, r.docType, d.Seconds()) == 1
}

const day = 24 * time.Hour

// From warning to suspending: seen, justified, on record, and two weeks away.
func TestTighteningTakesNotice(t *testing.T) {
	f := newCfx(t)
	r, os := ruled(f, "WARN", nil)
	settled := func(want string) {
		t.Helper()
		for _, o := range os {
			f.settle(o, time.Now().UTC())
			if s := f.one(`SELECT "status"::text FROM "Outlet" WHERE "id"=$1`, o); s != want {
				t.Fatalf("outlet %s, want %s", s, want)
			}
		}
	}
	settled("ACTIVE")

	p := f.want(r.send(r.writer, "PUT", r.path+"/"+r.id+"?preview=true", 1, map[string]any{"acknowledgedImpact": nil, "changeReason": ""}), 200, "")
	if p.data["merchants"].(float64) != 1 || p.data["outlets"].(float64) != 2 || p.data["tightens"] != true || p.data["loosensLaw"] != false || p.data["legalPolicy"] != false {
		t.Fatalf("preview: %v", p.data)
	}
	if at, err := time.Parse(time.RFC3339, p.data["earliestEffectiveFrom"].(string)); err != nil || at.Before(time.Now().AddDate(0, 0, 14).Add(-time.Minute)) {
		t.Fatalf("earliest %v (%v)", at, err)
	}
	f.want(r.put(r.writer, 1, map[string]any{"changeReason": "stricter"}), 400, "JUSTIFICATION_REQUIRED")
	f.want(r.put(r.writer, 1, map[string]any{"acknowledgedImpact": nil}), 409, "IMPACT_NOT_ACKNOWLEDGED")
	f.want(r.put(r.writer, 1, map[string]any{"acknowledgedImpact": map[string]any{"merchants": 1, "outlets": 1}}), 409, "IMPACT_NOT_ACKNOWLEDGED")
	f.want(r.put(r.writer, 1, map[string]any{"effectiveFrom": time.Now().UTC().AddDate(0, 0, 13)}), 400, "NOTICE_REQUIRED")
	if r.versions() != 1 {
		t.Fatal("a preview or a refused change left its mark")
	}
	settled("ACTIVE")

	f.want(r.put(r.writer, 1, nil), 200, "")
	if !r.startsIn(14 * day) {
		t.Fatal("not in force from two weeks ahead")
	}
	if n := f.count(`SELECT count(*)::int FROM "AuditLog" WHERE "adminUserId"=$1 AND "action"='document_requirement.changed' AND "metadata"->>'reason'=$2 AND "metadata"->'impact'->>'outlets'='2'
		AND "metadata"->>'tightens'='true' AND "metadata" ? 'effectiveFrom'`, r.writer.id, r.why); n != 1 {
		t.Fatal("not on record with its justification, impact and day")
	}
	settled("ACTIVE")
	for d, want := range map[int]bool{13: false, 15: true} {
		if f.gates(os[0], d) != want {
			t.Errorf("day %d: enforced %v", d, !want)
		}
	}
	// The notice given is not cut short by editing what is scheduled; the same
	// thing on the same day needs none of its own.
	f.want(r.put(r.writer, 2, map[string]any{"effectiveFrom": time.Now().UTC().AddDate(0, 0, 3)}), 400, "NOTICE_REQUIRED")
	from := f.one(`SELECT to_char("effectiveFrom",'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') FROM "DocumentRequirement" WHERE "documentTypeId"=$1 AND "effectiveTo" IS NULL`, r.docType)
	f.want(r.put(r.writer, 2, map[string]any{"effectiveFrom": from, "expiryWarningDays": 60, "acknowledgedImpact": nil}), 200, "")
	// And it can be called off at any time.
	f.want(r.send(r.writer, "POST", r.path+"/"+r.id+"/end", 3, map[string]any{"acknowledgedImpact": nil}), 200, "")
	if f.gates(os[0], 30) {
		t.Error("ended, and still coming")
	}
}

// Which changes take notice, and how much.
func TestWhatTightens(t *testing.T) {
	grace := func(n int) map[string]any { return map[string]any{"gracePeriodDays": n} }
	for _, c := range []struct {
		name   string
		action string
		have   map[string]any
		next   map[string]any
		policy bool
		notice time.Duration
	}{
		{"less grace", "SUSPEND_OUTLET", grace(300), grace(0), false, 14 * day},
		{"a little less grace", "SUSPEND_OUTLET", grace(30), grace(29), false, 14 * day},
		{"more grace", "SUSPEND_OUTLET", grace(5), grace(30), false, 0},
		{"a heavier action", "RESTRICT_ORDERS", nil, nil, false, 14 * day},
		{"a lighter action", "SUSPEND_OUTLET", nil, map[string]any{"enforcementAction": "RESTRICT_ORDERS"}, false, 0},
		{"optional to required", "SUSPEND_OUTLET", map[string]any{"isRequired": false}, grace(60), false, 14 * day},
		{"an expiry date asked for", "SUSPEND_OUTLET", nil, map[string]any{"requiresExpiry": true}, false, 14 * day},
		{"less grace before a warning", "WARN", grace(30), map[string]any{"enforcementAction": "WARN"}, false, 0},
		{"the law, by its own permission", "SUSPEND_OUTLET", nil, map[string]any{"legallyMandatory": true}, true, day},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newCfx(t)
			r, _ := ruled(f, c.action, c.have)
			by := r.writer
			if c.policy {
				f.want(r.put(r.writer, 1, c.next), 403, "LEGAL_POLICY_PERMISSION_REQUIRED")
				early := map[string]any{"effectiveFrom": time.Now().UTC().Add(time.Hour)}
				for k, v := range c.next {
					early[k] = v
				}
				f.want(r.put(r.policy, 1, early), 400, "LEGAL_NOTICE_REQUIRED")
				by = r.policy
			}
			if c.notice > 0 {
				without := map[string]any{"acknowledgedImpact": nil}
				for k, v := range c.next {
					without[k] = v
				}
				f.want(r.put(by, 1, without), 409, "IMPACT_NOT_ACKNOWLEDGED")
			}
			f.want(r.put(by, 1, c.next), 200, "")
			if !r.startsIn(c.notice) {
				t.Errorf("does not start %s from now", c.notice)
			}
		})
	}
}

// The other ways to the same end: a new requirement, a new document type, and
// ending the lenient rule that covered a harder one.
func TestTighteningByOtherRoutes(t *testing.T) {
	f := newCfx(t)
	r, os := ruled(f, "SUSPEND_OUTLET", nil)
	f.requirement(r.docType, "OUTLET", "WARN", map[string]any{"cityId": f.city, "isRequired": false})
	lenient := r.path + "/" + f.one(`SELECT "ruleId" FROM "DocumentRequirement" WHERE "documentTypeId"=$1 AND "cityId" IS NOT NULL`, r.docType)
	if f.gates(os[0], 0) {
		t.Fatal("the city's own rule does not cover its outlets")
	}
	f.want(r.send(r.writer, "POST", lenient+"/end", 1, map[string]any{"acknowledgedImpact": nil}), 409, "IMPACT_NOT_ACKNOWLEDGED")
	f.want(r.send(r.writer, "POST", lenient+"/end", 1, nil), 200, "")
	if f.gates(os[0], 13) || !f.gates(os[0], 15) {
		t.Error("ending the lenient rule did not take two weeks")
	}

	warn := f.rule("OUTLET", "WARN", nil)
	add := "/api/admin/v1/document-types/" + warn + "/requirements"
	f.want(r.send(r.writer, "POST", add, 0, map[string]any{"cityId": f.city, "acknowledgedImpact": nil}), 409, "IMPACT_NOT_ACKNOWLEDGED")
	f.want(r.send(r.writer, "POST", add, 0, map[string]any{"cityId": f.city}), 200, "")
	// Nobody trades in the other city, so nobody is caught unawares there.
	f.want(r.send(r.writer, "POST", add, 0, map[string]any{"cityId": f.city2, "acknowledgedImpact": nil}), 200, "")
	if n := f.count(`SELECT count(*)::int FROM "DocumentRequirement" WHERE "documentTypeId"=$1 AND (("cityId"=$2 AND "effectiveFrom" > now() + interval '13 days') OR ("cityId"=$3 AND "effectiveFrom" < now() + interval '1 day'))`, warn, f.city, f.city2); n != 2 {
		t.Error("the added requirements do not start when they should")
	}

	create := func(name, query string, seen any) res {
		return f.call(r.writer, "POST", "/api/admin/v1/document-types"+query, map[string]any{"name": name, "countryId": f.country, "scope": "OUTLET",
			"requirement": map[string]any{"enforcementAction": "SUSPEND_OUTLET", "changeReason": r.why, "acknowledgedImpact": seen}})
	}
	p := f.want(create("Grease trap", "?preview=true", nil), 200, "")
	if p.data["tightens"] != true || f.count(`SELECT count(*)::int FROM "DocumentTypeConfig" WHERE "name"='Grease trap'`) != 0 {
		t.Fatalf("preview of a new type: %v", p.data)
	}
	f.want(create("Grease trap", "", nil), 409, "IMPACT_NOT_ACKNOWLEDGED")
	if f.count(`SELECT count(*)::int FROM "DocumentTypeConfig" WHERE "name"='Grease trap'`) != 0 {
		t.Fatal("a refused requirement left its document type behind")
	}
	f.want(create("Grease trap", "", map[string]any{"merchants": 1, "outlets": 2}), 201, "")
}

// Notice is for changing the rules, not a way round them: who joins meanwhile
// is asked for what stands, then for what comes, on the same day as everybody.
// What an application was judged by does not change.
func TestJoiningDuringTheNotice(t *testing.T) {
	f := newCfx(t)
	licence := f.rule("MERCHANT", "SUSPEND_MERCHANT", nil)
	permit := f.rule("MERCHANT", "WARN", map[string]any{"isRequired": false})
	old := f.merchant()
	_, before, approve := f.underReview(licence)
	sets := `SELECT md5(string_agg(s::text, '|' ORDER BY s."id")) FROM "ApplicationRequirementSet" s WHERE "merchantApplicationId"=$1`
	frozen := f.one(sets, before)

	writer := f.admin(f.country, iam.PermSettingsDocumentsRead, iam.PermSettingsDocumentsWrite)
	id := f.one(`SELECT "ruleId" FROM "DocumentRequirement" WHERE "documentTypeId"=$1`, permit)
	f.want(f.call(writer, "PUT", "/api/admin/v1/document-types/"+permit+"/requirements/"+id, map[string]any{"version": 1, "enforcementAction": "SUSPEND_MERCHANT", "requiresExpiry": false,
		"severity": "CRITICAL", "changeReason": "The county asks for it from next month", "acknowledgedImpact": map[string]any{"merchants": 1, "outlets": 0}}), 200, "")

	f.want(approve(), 200, "") // applied before the change
	during := func() string {
		_, app, ok := f.underReview(licence) // and after it
		f.want(ok(), 200, "")
		return app
	}()
	if f.one(sets, before) != frozen {
		t.Fatal("a frozen set changed")
	}
	enforced := func(merchant string, day int) (out []string) {
		s, err := f.m.compliance.MerchantState(context.Background(), f.db, merchant, time.Now().UTC().AddDate(0, 0, day))
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range s.Items {
			if i.Gates() {
				out = append(out, i.Requirement.DocumentTypeID)
			}
		}
		return out
	}
	for _, app := range []string{before, during} {
		m, status := f.merchantOf(app)
		if status != "ACTIVE" || len(enforced(m, 13)) != 0 {
			t.Errorf("stopped before the day: %s %v", status, enforced(m, 13))
		}
		if got := enforced(m, 15); len(got) != 1 || got[0] != permit {
			t.Errorf("on the day: %v, want the permit", got)
		}
	}
	// The one who never gave the licence was held to it all along.
	if got := enforced(old.merchant, 1); len(got) != 1 || got[0] != licence {
		t.Errorf("the notice exempted somebody from what already stood: %v", got)
	}
}
