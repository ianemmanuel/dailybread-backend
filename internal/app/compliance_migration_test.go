package app

import (
	"context"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest"
)

// The merchant_documents_compliance migration over data Express left behind:
// the duplicates it allowed are resolved and recorded, its rules become
// version 1 of a requirement, its marker a suspension record, and Finance's
// proofs its own.
func TestComplianceMigrationBackfill(t *testing.T) {
	u, files := emptyDB(t)
	split := -1
	for i, n := range files {
		if strings.HasSuffix(n, "_merchant_documents_compliance.sql") {
			split = i
		}
	}
	if split < 0 {
		t.Fatal("migration not found")
	}
	migrate(t, u, files[:split])
	db := openDB(t, u)
	f := &cfx{t: t, db: db, merchants: iamtest.NewInstance("merchant")}
	t.Cleanup(f.merchants.Close)
	f.country = f.one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug","status") VALUES ('Mig','QM','KES','+997','mig','ACTIVE') RETURNING "id"`)
	f.city = f.one(`INSERT INTO "City" ("name","countryId","status") VALUES ('Mig City',$1,'ACTIVE') RETURNING "id"`, f.country)
	f.mtype = f.one(`INSERT INTO "MerchantType" ("name","slug") VALUES ('Mig Type','mig-type') RETURNING "id"`)
	m := f.merchant()
	marked, waiting, fine := f.outlet(m.merchant, "ACTIVE"), f.outlet(m.merchant, "PENDING_ACTIVATION"), f.outlet(m.merchant, "ACTIVE")
	f.exec(`UPDATE "Outlet" SET "adminStatus"='SUSPENDED_COMPLIANCE' WHERE "id" IN ($1,$2)`, marked, waiting)
	docType := func(name, scope, severity string, required bool, city any) string {
		return f.one(`INSERT INTO "DocumentTypeConfig" ("name","code","scope","countryId","isRequired","complianceSeverity","gracePeriodDays","cityId") VALUES ($1,$1,$2,$3,$4,$5,7,$6) RETURNING "id"`,
			name, scope, f.country, required, severity, city)
	}
	permit := docType("Permit", "OUTLET", "CRITICAL", true, f.city)
	licence := docType("Licence", "MERCHANT", "MEDIUM", false, nil)
	cityType := docType("City paper", "CITY", "CRITICAL", true, f.city)
	proof := docType("Bank letter", "PAYOUT_ACCOUNT", "MEDIUM", true, nil)
	f.exec(`INSERT INTO "DocumentTypeMerchantType" ("documentTypeId","merchantTypeId","isRequired") VALUES ($1,$2,true)`, licence, f.mtype)

	doc := func(owner, id, typ, status string, version int) string {
		table := map[string]string{"merchantId": "MerchantDocument", "payoutAccountId": "MerchantDocument", "outletId": "OutletDocument"}[owner]
		return f.one(`INSERT INTO "`+table+`" ("`+owner+`","documentTypeId","storageKey","documentName","status","version") VALUES ($1,$2,'k','a.pdf',$3::text::"DocumentStatus",$4) RETURNING "id"`, id, typ, status, version)
	}
	doc("merchantId", m.merchant, licence, "APPROVED", 1)
	keep := doc("merchantId", m.merchant, licence, "APPROVED", 2)
	doc("merchantId", m.merchant, licence, "EXPIRED", 3)
	doc("merchantId", m.merchant, licence, "PENDING", 4)
	newest := doc("merchantId", m.merchant, licence, "PENDING", 5)
	doc("outletId", fine, permit, "EXPIRED", 2)
	outKeep := doc("outletId", fine, permit, "APPROVED", 1)
	c := func(issue, status string) string {
		return f.one(`INSERT INTO "MerchantComplianceCase" ("merchantId","documentTypeId","issueType","severity","status") VALUES ($1,$2,$3::text::"ComplianceIssueKind",'CRITICAL',$4::text::"ComplianceCaseStatus") RETURNING "id"`, m.merchant, licence, issue, status)
	}
	c("MISSING", "OPEN")
	taken := c("EXPIRED", "CLAIMED")
	for _, s := range []string{"SCHEDULED", "IN_PROGRESS", "SCHEDULED"} {
		f.exec(`INSERT INTO "OutletInspection" ("outletId","status","photos","inspectorAdminId") VALUES ($1,$2::text::"OutletInspectionStatus",'{p/1,p/2}','gone')`, fine, s)
	}
	method := f.one(`INSERT INTO "PaymentMethod" ("code","name","type") VALUES ('MIG_BANK','Bank',(enum_range(NULL::"PaymentMethodType"))[1]) RETURNING "id"`)
	method = f.one(`INSERT INTO "CountryPaymentMethod" ("countryId","paymentMethodId","direction") VALUES ($1,$2,(enum_range(NULL::"PaymentDirection"))[1]) RETURNING "id"`, f.country, method)
	account := f.one(`INSERT INTO "MerchantPayoutAccount" ("merchantId","countryPaymentMethodId") VALUES ($1,$2) RETURNING "id"`, m.merchant, method)
	letter := doc("payoutAccountId", account, proof, "PENDING", 1)

	migrate(t, u, files[split:])

	is := func(what, want, sql string, args ...any) {
		t.Helper()
		if got := f.one(sql, args...); got != want {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	is("the document in force", keep, `SELECT string_agg("id",',') FROM "MerchantDocument" WHERE "merchantId"=$1 AND "supersededAt" IS NULL AND "status" IN ('APPROVED','EXPIRED')`, m.merchant)
	is("the document waiting", newest, `SELECT string_agg("id",',') FROM "MerchantDocument" WHERE "merchantId"=$1 AND "supersededAt" IS NULL AND "status"='PENDING'`, m.merchant)
	is("the outlet's", outKeep, `SELECT string_agg("id",',') FROM "OutletDocument" WHERE "outletId"=$1 AND "supersededAt" IS NULL`, fine)
	is("the open case", taken, `SELECT string_agg("id",',') FROM "MerchantComplianceCase" WHERE "status"<>'RESOLVED'`)
	is("the inspection under way", "IN_PROGRESS", `SELECT string_agg("status"::text,',') FROM "OutletInspection" WHERE "status" IN ('SCHEDULED','IN_PROGRESS')`)
	is("photos", "6/0", `SELECT count(*)||'/'||count("contentSha256") FROM "InspectionEvidence"`)
	is("the proof", letter+"/"+account, `SELECT "id"||'/'||"payoutAccountId" FROM "PayoutAccountProof"`)
	is("the outlet requirement", "true/SUSPEND_OUTLET/7/false/true", `SELECT "isRequired"||'/'||"enforcementAction"||'/'||"gracePeriodDays"||'/'||"legallyMandatory"||'/'||("cityId" IS NOT NULL) FROM "DocumentRequirement" WHERE "documentTypeId"=$1`, permit)
	is("the merchant requirement takes the link's own word", "true/WARN/"+f.mtype, `SELECT "isRequired"||'/'||"enforcementAction"||'/'||"merchantTypeId" FROM "DocumentRequirement" WHERE "documentTypeId"=$1`, licence)
	is("a CITY type is reported, not guessed", "0/1", `SELECT (SELECT count(*) FROM "DocumentRequirement" WHERE "documentTypeId"=$1)||'/'||(SELECT count(*) FROM "AuditLog" WHERE "entityId"=$1)`, cityType)
	is("the marked outlet", "SUSPENDED/ACTIVE/1", `SELECT o."status"||'/'||o."adminStatus"||'/'||(SELECT count(*) FROM "OutletSuspension" s WHERE s."outletId"=o."id" AND s."source"='COMPLIANCE' AND s."liftedAt" IS NULL) FROM "Outlet" o WHERE "id"=$1`, marked)
	is("one never activated", "PENDING_ACTIVATION/ACTIVE/0", `SELECT o."status"||'/'||o."adminStatus"||'/'||(SELECT count(*) FROM "OutletSuspension" s WHERE s."outletId"=o."id") FROM "Outlet" o WHERE "id"=$1`, waiting)
	is("the untouched outlet", "ACTIVE", `SELECT "status"::text FROM "Outlet" WHERE "id"=$1`, fine)
	// Three merchant documents (two in force, one waiting), one outlet document,
	// one case, two inspections, one CITY type, two markers.
	is("each change is recorded", "10", `SELECT count(*)::text FROM "AuditLog"`)

	// The database now refuses what Express allowed.
	for what, sql := range map[string]string{
		"two in force":                     `INSERT INTO "MerchantDocument" ("merchantId","documentTypeId","storageKey","documentName","status") SELECT "merchantId","documentTypeId",'x','x','APPROVED' FROM "MerchantDocument" WHERE "id"='` + keep + `'`,
		"two waiting":                      `INSERT INTO "MerchantDocument" ("merchantId","documentTypeId","storageKey","documentName","status") SELECT "merchantId","documentTypeId",'x','x','PENDING' FROM "MerchantDocument" WHERE "id"='` + keep + `'`,
		"two cases":                        `INSERT INTO "MerchantComplianceCase" ("merchantId","documentTypeId","issueType","severity") SELECT "merchantId","documentTypeId",'MISSING','CRITICAL' FROM "MerchantComplianceCase" WHERE "id"='` + taken + `'`,
		"two visits":                       `INSERT INTO "OutletInspection" ("outletId","status") VALUES ('` + fine + `','SCHEDULED')`,
		"deleting an outlet with evidence": `DELETE FROM "Outlet" WHERE "id"='` + fine + `'`,
	} {
		if _, err := db.Exec(context.Background(), sql); err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
}
