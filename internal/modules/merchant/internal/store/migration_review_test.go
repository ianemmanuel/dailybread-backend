package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
)

// TestReviewMigrationBackfill applies merchant_applications_review over
// Express-era applications, appeals and accounts: what was recorded is
// carried over and marked migrated, what was not is not invented.
func TestReviewMigrationBackfill(t *testing.T) {
	files, split := testdb.Migrations(t), -1
	for i, f := range files {
		if strings.HasSuffix(filepath.Base(f), "_merchant_applications_review.sql") {
			split = i
		}
	}
	if split < 0 {
		t.Fatal("merchant_applications_review migration not found")
	}
	u := testdb.Empty(t)
	testdb.Apply(t, u, files[:split])
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	one := func(sql string, args ...any) string {
		t.Helper()
		var v string
		if err := conn.QueryRow(ctx, sql, args...).Scan(&v); err != nil {
			t.Fatalf("%v\n%s", err, sql)
		}
		return v
	}
	country := one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('Rev','QR','KES','+998','rev') RETURNING "id"`)
	mtype := one(`INSERT INTO "MerchantType" ("name","slug") VALUES ('Rev Type','rev-type') RETURNING "id"`)
	admin := one(`INSERT INTO "AdminUser" ("email","firstName","lastName","status") VALUES ('rev-admin@example.test','R','A','active') RETURNING "id"`)
	dtype := one(`INSERT INTO "DocumentTypeConfig" ("countryId","name","code","scope","status") VALUES ($1,'Licence','REV_LIC','MERCHANT','ACTIVE') RETURNING "id"`, country)
	user := func(n string) string {
		return one(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ($1,$2) RETURNING "id"`, "user_rev_"+n, "rev-"+n+"@example.test")
	}
	app := func(n, status, cols string) string {
		return one(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","legalBusinessName","status"` + strings.SplitN(cols, "|", 2)[0] + `)
			VALUES ('` + country + `','` + mtype + `','` + user(n) + `','` + n + ` Ltd','` + status + `'` + strings.SplitN(cols, "|", 2)[1] + `) RETURNING "id"`)
	}
	draft := app("draft", "DRAFT", "|")
	edited := app("edited", "DRAFT", `,"submittedAt","revisionCount"|,'2026-11-01 10:00',1`)
	open := app("open", "UNDER_REVIEW", `,"submittedAt","assignedReviewerId","assignedAt"|,'2026-11-01 10:00','`+admin+`','2026-11-02 10:00'`)
	orphan := app("orphan", "SUBMITTED", `,"submittedAt","assignedReviewerId"|,'2026-11-01 10:00','gone-admin'`)
	rejected := app("rejected", "REJECTED", `,"submittedAt","reviewedAt","reviewedById","rejectionReason","reasonCode"|,'2026-11-01 10:00','2026-11-03 10:00','`+admin+`','no licence','X'`)
	bare := app("bare", "APPROVED", "|") // no times were recorded
	one(`INSERT INTO "MerchantDocument" ("applicationId","documentTypeId","storageKey") VALUES ($1,$2,'k/1') RETURNING "id"`, open, dtype)
	bareUser := one(`SELECT "userId" FROM "MerchantApplication" WHERE "id"=$1`, bare)
	account := one(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail",
		"businessPhone","ownerFirstName","ownerLastName","businessAddress","userId")
		VALUES ($1,$2,$3,'Bare Ltd','bare-biz@example.test','+998','M','M','Somewhere',$4) RETURNING "id"`, mtype, bare, country, bareUser)
	appeal := one(`INSERT INTO "MerchantAppeal" ("applicationId","subjectType","reason","createdByAdminId","status","assignedReviewerId")
		VALUES ($1,'APPLICATION_REJECTION','wrong',$2,'UNDER_REVIEW',$2) RETURNING "id"`, rejected, admin)

	// Appeals of a suspension or a ban, and what is on record of who took it.
	other := one(`INSERT INTO "AdminUser" ("email","firstName","lastName","status") VALUES ('rev-other@example.test','O','A','active') RETURNING "id"`)
	merchant := func(n, cols string) string {
		return one(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail",
			"businessPhone","ownerFirstName","ownerLastName","businessAddress","userId"` + strings.SplitN(cols, "|", 2)[0] + `)
			SELECT "merchantTypeId","id","countryId",'` + n + ` Ltd','` + n + `-biz@example.test','+998-` + n + `','M','M','Somewhere',"userId"` + strings.SplitN(cols, "|", 2)[1] + `
			FROM "MerchantApplication" WHERE "id"='` + app(n, "APPROVED", `,"approvedAt"|,'2026-11-01 10:00'`) + `' RETURNING "id"`)
	}
	const isBanned = `,"status","bannedAt","banReason"|,'BANNED','2026-11-05 10:00','fraud'`
	audit := func(table, action, entity, id, at string, by any) {
		one(`INSERT INTO "`+table+`" ("adminUserId","action","entityType","entityId","createdAt") VALUES ($1,$2,$3,$4,$5::text::timestamp) RETURNING "id"`, by, action, entity, id, at)
	}
	appealed := func(subject, id, status string) string {
		return one(`INSERT INTO "MerchantAppeal" ("merchantId","subjectType","reason","createdByAdminId","status","createdAt","resolvedAt","resolvedByAdminId")
			VALUES ($1,$2::text::"AppealSubjectType",'wrong',$3,$4::text::"AppealStatus",'2026-11-10 10:00',CASE WHEN $4='OPEN' THEN NULL ELSE timestamp '2026-11-12 10:00' END,
			CASE WHEN $4='OPEN' THEN NULL ELSE $3 END) RETURNING "id"`, id, subject, admin, status)
	}
	suspended := func(n string, by any) string {
		m := merchant(n, `|`)
		one(`INSERT INTO "MerchantSuspension" ("merchantId","source","reason","startsAt","createdByAdminId") VALUES ($1,'PLATFORM','late','2026-11-05 10:00',$2) RETURNING "id"`, m, by)
		return m
	}
	const susp, bans = "ACCOUNT_SUSPENSION", "ACCOUNT_BAN"
	deciders := map[string][2]string{} // appeal → what it is, who decided ("": nobody known)
	add := func(name, subject, m, want string) { deciders[appealed(subject, m, "OPEN")] = [2]string{name, want} }

	add("a suspension that names its admin", susp, suspended("s1", other), other)
	m := suspended("s2", nil)
	audit("AuditLog", "vendor_account.suspended", "VendorAccount", m, "2026-11-05 10:00", other)
	audit("AuditLog", "merchant_account.suspended", "MerchantAccount", m, "2026-11-20 10:00", admin) // after the appeal
	add("a Vendor-era suspension in the audit log", susp, m, other)
	add("a suspension nobody is recorded for", susp, suspended("s3", nil), "")
	m = suspended("s4", nil)
	audit("AuditLog", "merchant_account.suspended", "MerchantAccount", m, "2026-11-02 10:00", other)
	audit("AuditLog", "merchant_account.reinstated", "MerchantAccount", m, "2026-11-03 10:00", admin)
	add("a suspension whose own entry was lost, after an older one", susp, m, "")
	m = merchant("b1", isBanned)
	audit("AuditLogArchive", "vendor_account.banned", "VendorAccount", m, "2026-11-05 10:00", other)
	add("a ban in the audit archive", bans, m, other)
	m = merchant("b2", isBanned)
	audit("AuditLogArchive", "merchant_account.banned", "MerchantAccount", m, "2026-11-05 10:00", "gone-admin")
	add("a ban by an admin who no longer exists", bans, m, "")
	m = merchant("b3", isBanned)
	audit("AuditLog", "merchant_account.banned", "MerchantAccount", m, "2026-11-05 10:00", nil)
	add("a ban whose entry names nobody", bans, m, "")

	// Bans already appealed: only the overturned one gives the identity back.
	freed, held := merchant("b4", isBanned), merchant("b5", isBanned)
	appealed(bans, freed, "OVERTURNED")
	appealed(bans, held, "UPHELD")
	for _, x := range []string{freed, held} {
		one(`INSERT INTO "MerchantMember" ("merchantId","merchantUserId","role","status","outletScope","joinedAt") SELECT "id","userId",'MERCHANT_ADMIN','ACTIVE','ALL',now() FROM "MerchantAccount" WHERE "id"=$1 RETURNING "id"`, x)
	}

	testdb.Apply(t, u, files[split:split+1])

	check := func(name, sql, want string, args ...any) {
		t.Helper()
		if got := one(sql, args...); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	summary := `SELECT concat_ws('/', (SELECT count(*) FROM "ReviewCase" c WHERE c."merchantApplicationId"=$1),
		(SELECT count(*) FROM "ReviewSubmission" s JOIN "ReviewCase" c ON c."id"=s."caseId" WHERE c."merchantApplicationId"=$1 AND s."migrated"),
		(SELECT count(*) FROM "ReviewDecision" d JOIN "ReviewCase" c ON c."id"=d."caseId" WHERE c."merchantApplicationId"=$1 AND d."migrated"),
		(SELECT count(*) FROM "ReviewAssignment" x JOIN "ReviewCase" c ON c."id"=x."caseId" WHERE c."merchantApplicationId"=$1 AND x."action"='MIGRATED'))`
	for _, c := range []struct{ name, id, want string }{
		{"never submitted", draft, "0/0/0/0"}, {"edited after a revision request", edited, "1/0/0/0"},
		{"under review", open, "1/1/0/1"}, {"orphan reviewer", orphan, "1/1/0/0"},
		{"rejected", rejected, "1/1/1/0"}, {"approved without times", bare, "1/0/0/0"},
	} {
		check(c.name+" (cases/submissions/decisions/assignments)", summary, c.want, c.id)
	}
	check("status is untouched", `SELECT "status"::text FROM "MerchantApplication" WHERE "id"=$1`, "DRAFT", edited)
	check("the reviewer is kept", `SELECT "assignedReviewerId" FROM "ReviewCase" WHERE "merchantApplicationId"=$1`, admin, open)
	check("the snapshot has its document", `SELECT s."documents"->0->>'storageKey' FROM "ReviewSubmission" s JOIN "ReviewCase" c ON c."id"=s."caseId" WHERE c."merchantApplicationId"=$1`, "k/1", open)
	check("the rejection keeps its reason and person", `SELECT d."message"||'/'||d."reasonCode"||'/'||(d."decidedByAdminId"=$2)::text
		FROM "ReviewDecision" d JOIN "ReviewCase" c ON c."id"=d."caseId" WHERE c."merchantApplicationId"=$1`, "no licence/X/true", rejected, admin)
	check("the applicant is a member", `SELECT "role"::text||'/'||"status"::text FROM "MerchantMember" WHERE "merchantId"=$1 AND "merchantUserId"=$2`, "MERCHANT_ADMIN/ACTIVE", account, bareUser)
	check("the member is audited", `SELECT count(*)::text FROM "AuditLog" WHERE "action"='merchant_member.reconciled'`, "8") // every account without one: Bare, s1-s4, b1-b3
	check("the appeal's reviewer is history", `SELECT count(*)::text FROM "ReviewAssignment" WHERE "appealId"=$1 AND "toAdminId"=$2`, "1", appeal, admin)

	check("the appealed rejection's decider", `SELECT COALESCE("originalDecisionByAdminId",'') FROM "MerchantAppeal" WHERE "id"=$1`, admin, appeal)
	for id, d := range deciders {
		check(d[0], `SELECT COALESCE("originalDecisionByAdminId",'') FROM "MerchantAppeal" WHERE "id"=$1`, d[1], id)
	}
	const identity = `SELECT concat_ws('/', a."status", a."banReason", (a."identityReleasedAt" IS NOT NULL)::text, (SELECT string_agg(m."status"::text, ',') FROM "MerchantMember" m WHERE m."merchantId"=a."id"),
		(SELECT count(*) FROM "AuditLog" l WHERE l."entityId"=a."id" AND l."action"='merchant_account.identity_released')) FROM "MerchantAccount" a WHERE a."id"=$1`
	check("an overturned ban", identity, "BANNED/fraud/true/REMOVED/1", freed)
	check("an upheld ban", identity, "BANNED/fraud/false/ACTIVE/0", held)
	check("every other ban", `SELECT count(*)::text FROM "MerchantAccount" WHERE "identityReleasedAt" IS NOT NULL`, "1")

	// The database refuses, whatever the code does.
	refuse := func(name, sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	refuse("a second open application for a login", `INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId") SELECT "countryId","merchantTypeId","userId" FROM "MerchantApplication" WHERE "id"=$1`, open)
	for _, col := range []string{"userId", "businessEmail", "businessPhone"} {
		refuse("an upheld ban's "+col+" on another merchant", `UPDATE "MerchantAccount" SET "`+col+`"=(SELECT "`+col+`" FROM "MerchantAccount" WHERE "id"=$1) WHERE "id"=$2`, held, account)
	}
	refuse("releasing the identity of a merchant that is not banned", `UPDATE "MerchantAccount" SET "identityReleasedAt"=now() WHERE "id"=$1`, account)
	if _, err := conn.Exec(ctx, `UPDATE "MerchantAccount" a SET "businessEmail"=b."businessEmail", "businessPhone"=b."businessPhone", "userId"=b."userId" FROM "MerchantAccount" b WHERE b."id"=$1 AND a."id"=$2`, freed, account); err != nil {
		t.Errorf("an overturned ban's identity is still held: %v", err)
	}
	refuse("WITHDRAWN without its time", `UPDATE "MerchantApplication" SET "status"='WITHDRAWN' WHERE "id"=$1`, draft)
	refuse("a case in another country", `INSERT INTO "ReviewCase" ("merchantApplicationId","countryId") VALUES ($1,'elsewhere')`, draft)
	refuse("a second open appeal", `INSERT INTO "MerchantAppeal" ("applicationId","subjectType","reason","createdByAdminId") VALUES ($1,'APPLICATION_REJECTION','again',$2)`, rejected, admin)
	sub := one(`SELECT s."id" FROM "ReviewSubmission" s JOIN "ReviewCase" c ON c."id"=s."caseId" WHERE c."merchantApplicationId"=$1`, open)
	refuse("a HIGH-risk approval by one person", `INSERT INTO "ReviewDecision" ("caseId","submissionId","kind","decidedByAdminId","decidedAt","riskLevel","firstApproverAdminId")
		SELECT "caseId","id",'APPROVED',$2,now(),'HIGH',$2 FROM "ReviewSubmission" WHERE "id"=$1`, sub, admin)
	refuse("a rejection without a reason", `INSERT INTO "ReviewDecision" ("caseId","submissionId","kind","decidedByAdminId","decidedAt")
		SELECT "caseId","id",'REJECTED',$2,now() FROM "ReviewSubmission" WHERE "id"=$1`, sub, admin)
	refuse("a second end to a case", `INSERT INTO "ReviewDecision" ("caseId","kind","decidedAt","migrated") SELECT "id",'APPROVED',now(),true FROM "ReviewCase" WHERE "merchantApplicationId"=$1`, rejected)
}
