package outlets

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/reviewtest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// complianceClearance is internal/app's adapter: the real Compliance module.
type complianceClearance struct{ c *compliance.Module }

func (o complianceClearance) Status(ctx context.Context, tx store.PgTx, id string, at time.Time) (string, error) {
	v, err := o.c.OutletClearance(ctx, tx, id, at)
	return v.Status, err
}

// Activation holds the outlet's row lock while it asks Compliance. An answer
// that took the same lock on another connection would leave the request waiting
// for itself for ever (Postgres sees no deadlock: the first connection is idle
// in transaction). Only a real pool shows it.
func TestActivationWithTheRealComplianceDoesNotWaitForItself(t *testing.T) {
	pool := testdb.Throwaway(t)
	one := func(sql string, args ...any) string {
		t.Helper()
		var v string
		if err := pool.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
			t.Fatalf("%v\n%s", err, sql)
		}
		return v
	}
	admin := one(`INSERT INTO "AdminUser" ("email","firstName","lastName") VALUES ('zz-wire@example.test','Z','Z') RETURNING "id"`)
	country := one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('ZZ Wire','ZZWR','KES','+99951','zz-wire') RETURNING "id"`)
	city := one(`INSERT INTO "City" ("name","countryId","status") VALUES ('ZZ Wire City',$1,'ACTIVE') RETURNING "id"`, country)
	mtype := one(`INSERT INTO "MerchantType" ("name","slug") VALUES ('ZZ Wire Type','zz-wire-type') RETURNING "id"`)
	user := one(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ('user_zz_wire','zz-wire-m@example.test') RETURNING "id"`)
	app := one(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status") VALUES ($1,$2,$3,'APPROVED') RETURNING "id"`, country, mtype, user)
	merchant := one(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail",
		"businessPhone","ownerFirstName","ownerLastName","businessAddress","userId")
		VALUES ($1,$2,$3,'ZZ Wire Ltd','zz-wire-biz@example.test','+99950','Z','Z','Somewhere',$4) RETURNING "id"`, mtype, app, country, user)
	outlet := one(`INSERT INTO "Outlet" ("merchantId","cityId","name","addressLine1","latitude","longitude","status")
		VALUES ($1,$2,'ZZ Wire Outlet','1 Road',-1.28,36.82,'PENDING_ACTIVATION') RETURNING "id"`, merchant, city)
	doc := one(`INSERT INTO "DocumentTypeConfig" ("countryId","code","name","scope","status","isRequired","complianceSeverity","enforcedFrom")
		VALUES ($1,'ZZ_PERMIT','ZZ Permit','OUTLET','ACTIVE',true,'CRITICAL','2020-01-01') RETURNING "id"`, country)
	one(`INSERT INTO "DocumentRequirement" ("ruleId","version","documentTypeId","countryId","scope","isRequired","severity","enforcementAction","gracePeriodDays","requiresExpiry","expiryWarningDays","effectiveFrom")
		VALUES (gen_random_uuid()::text,1,$1,$2,'OUTLET',true,'CRITICAL','RESTRICT_ORDERS',0,false,30,'2020-01-01') RETURNING "id"`, doc, country)

	h := &Lifecycle{Store: store.New(pool, nil), Geography: &fakeGeo{ok: true},
		Clearance: complianceClearance{reviewtest.Compliance(pool)}}
	activate := func() (int, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req := httptest.NewRequest("POST", "/x", nil)
		req.SetPathValue("outletId", outlet)
		req = req.WithContext(admintest.WithAdmin(ctx, admin, iam.CountryScope(country)))
		rec := httptest.NewRecorder()
		if err := h.Activate(rec, req); err != nil {
			httpx.WriteError(rec, req, err)
		}
		if ctx.Err() != nil {
			t.Fatal("activation waited for its own row lock")
		}
		var b struct{ Code string }
		_ = json.Unmarshal(rec.Body.Bytes(), &b)
		return rec.Code, b.Code
	}
	// Compliance's live answer decides: the critical document is missing.
	if s, c := activate(); s != 409 || c != "OUTLET_NOT_READY" {
		t.Fatalf("without the document: %d %s", s, c)
	}
	one(`INSERT INTO "OutletDocument" ("outletId","documentTypeId","storageKey","status","approvedAt") VALUES ($1,$2,'k','APPROVED',now()) RETURNING "id"`, outlet, doc)
	if s, c := activate(); s != 200 {
		t.Fatalf("with the document: %d %s", s, c)
	}
	if s := one(`SELECT "status"::text FROM "Outlet" WHERE "id" = $1`, outlet); s != "ACTIVE" {
		t.Fatalf("status %s", s)
	}
}
