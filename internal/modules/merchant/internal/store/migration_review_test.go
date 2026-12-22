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
	check("the member is audited", `SELECT count(*)::text FROM "AuditLog" WHERE "action"='merchant_member.reconciled'`, "1")
	check("the appeal's reviewer is history", `SELECT count(*)::text FROM "ReviewAssignment" WHERE "appealId"=$1 AND "toAdminId"=$2`, "1", appeal, admin)

	// The database refuses, whatever the code does.
	refuse := func(name, sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	refuse("a second open application for a login", `INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId") SELECT "countryId","merchantTypeId","userId" FROM "MerchantApplication" WHERE "id"=$1`, open)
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
