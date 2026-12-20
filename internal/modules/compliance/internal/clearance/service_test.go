package clearance

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

type fx struct {
	t                     *testing.T
	db                    pgx.Tx
	s                     *Service
	outlet, typ, merchant string
	now                   time.Time
}

func (f *fx) one(sql string, args ...any) string {
	f.t.Helper()
	var v string
	if err := f.db.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		f.t.Fatalf("%v\n%s", err, sql)
	}
	return v
}

func (f *fx) stored() string {
	return f.one(`SELECT "clearanceStatus"::text FROM "Outlet" WHERE "id"=$1`, f.outlet)
}

// newFx builds an outlet in a country with one CRITICAL outlet document type.
func newFx(t *testing.T) *fx {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	f := &fx{t: t, db: tx, s: &Service{DB: tx}, now: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)}
	country := f.one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('ZZ Clr','ZZCL','KES','+99981','zz-clr') RETURNING "id"`)
	city := f.one(`INSERT INTO "City" ("name","countryId","status") VALUES ('ZZ Clr City',$1,'ACTIVE') RETURNING "id"`, country)
	mtype := f.one(`INSERT INTO "MerchantType" ("name","slug") VALUES ('ZZ Clr Type','zz-clr-type') RETURNING "id"`)
	user := f.one(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ('user_zz_clr','zz-clr@example.test') RETURNING "id"`)
	app := f.one(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status") VALUES ($1,$2,$3,'APPROVED') RETURNING "id"`, country, mtype, user)
	f.merchant = f.one(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail",
		"businessPhone","ownerFirstName","ownerLastName","businessAddress","userId") VALUES ($1,$2,$3,'ZZ Clr Ltd','zz-clr-biz@example.test','+99980','Z','Z','Somewhere',$4) RETURNING "id"`, mtype, app, country, user)
	f.outlet = f.one(`INSERT INTO "Outlet" ("merchantId","cityId","name","addressLine1","latitude","longitude","status","isMainOutlet")
		VALUES ($1,$2,'ZZ Outlet','1 Road',-1.28,36.82,'PENDING_ACTIVATION',true) RETURNING "id"`, f.merchant, city)
	f.typ = f.one(`INSERT INTO "DocumentTypeConfig" ("name","code","scope","countryId","isRequired","requiresExpiry","complianceSeverity")
		VALUES ('ZZ Licence','zz-licence','OUTLET',$1,true,true,'CRITICAL') RETURNING "id"`, country)
	return f
}

func (f *fx) doc(status string, expiry *time.Time) {
	f.t.Helper()
	f.one(`INSERT INTO "OutletDocument" ("outletId","documentTypeId","storageKey","status","expiryDate")
		VALUES ($1,$2,'k','`+status+`',$3) RETURNING "id"`, f.outlet, f.typ, expiry)
}

func TestANewOutletIsBlockedUntilCompliancesDecision(t *testing.T) {
	f := newFx(t)
	if f.stored() != PendingDocuments {
		t.Fatalf("the column default must fail closed, got %s", f.stored())
	}
	// A required critical document that is missing keeps it blocked.
	v, err := f.s.Recompute(context.Background(), f.outlet, f.now)
	if err != nil || v.Status != PendingDocuments || f.stored() != PendingDocuments {
		t.Fatalf("missing: %+v %v %s", v, err, f.stored())
	}
	// Approved and unexpired clears it, with an audit row and an outbox message.
	exp := f.now.Add(24 * time.Hour)
	f.doc("APPROVED", &exp)
	if v, err = f.s.Recompute(context.Background(), f.outlet, f.now); err != nil || v.Status != Cleared || f.stored() != Cleared {
		t.Fatalf("approved: %+v %v %s", v, err, f.stored())
	}
	if f.one(`SELECT count(*)::text FROM "AuditLog" WHERE "entityId"=$1 AND "action"='outlet.clearance_changed' AND "adminUserId" IS NULL`, f.outlet) != "1" {
		t.Fatal("no clearance audit row")
	}
	if f.one(`SELECT count(*)::text FROM "OutboxMessage" WHERE "topic"='compliance.outlet_clearance.changed' AND "key"=$1`, f.outlet) != "1" {
		t.Fatal("one outbox message for the one change (the first recompute changed nothing)")
	}
	// Recomputing an unchanged verdict writes nothing more.
	if _, err = f.s.Recompute(context.Background(), f.outlet, f.now); err != nil {
		t.Fatal(err)
	}
	if f.one(`SELECT count(*)::text FROM "AuditLog" WHERE "entityId"=$1 AND "action"='outlet.clearance_changed'`, f.outlet) != "1" {
		t.Fatal("an unchanged verdict was written again")
	}
	// Time alone expires it: Check is live, the stored value is not trusted.
	later := f.now.Add(48 * time.Hour)
	if v, err = f.s.Check(context.Background(), f.outlet, later); err != nil || v.Status != PendingDocuments || v.Documents[0].Status != Expired {
		t.Fatalf("check after expiry: %+v %v", v, err)
	}
	if f.stored() != Cleared {
		t.Fatal("Check must not write")
	}
}

func TestHoldBlocksAndTheLeaseKeepsReconcileFromUndoingIt(t *testing.T) {
	f := newFx(t)
	f.doc("APPROVED", nil)
	if _, err := f.s.Recompute(context.Background(), f.outlet, f.now); err != nil || f.stored() != Cleared {
		t.Fatalf("setup: %v %s", err, f.stored())
	}
	if err := f.s.Hold(context.Background(), f.outlet, f.now); err != nil || f.stored() != PendingDocuments {
		t.Fatalf("hold: %v %s", err, f.stored())
	}
	// A reconciliation pass right after must not raise it (the document change
	// the hold announced may not have committed yet).
	if _, err := f.s.Reconcile(context.Background(), f.now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if f.stored() != PendingDocuments {
		t.Fatalf("reconcile undid a fresh hold: %s", f.stored())
	}
	// Once the lease has run out, the documents decide.
	if _, err := f.s.Reconcile(context.Background(), f.now.Add(HoldLease+time.Minute)); err != nil {
		t.Fatal(err)
	}
	if f.stored() != Cleared {
		t.Fatalf("reconcile did not repair a stale hold: %s", f.stored())
	}
}

func TestReconcileBlocksAStaleClearedAtOnce(t *testing.T) {
	f := newFx(t)
	exp := f.now.Add(time.Hour)
	f.doc("APPROVED", &exp)
	if _, err := f.s.Recompute(context.Background(), f.outlet, f.now); err != nil || f.stored() != Cleared {
		t.Fatalf("setup: %v %s", err, f.stored())
	}
	// The document expires; no recompute was ever called. Reconciliation blocks
	// immediately, with no lease on the way down.
	if _, err := f.s.Reconcile(context.Background(), f.now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if f.stored() != PendingDocuments {
		t.Fatalf("a stale CLEARED stayed: %s", f.stored())
	}
}

func TestUnknownOutletIsNotFoundNeverCleared(t *testing.T) {
	f := newFx(t)
	if _, err := f.s.Check(context.Background(), "no-such-outlet", f.now); !errors.Is(err, ErrOutletNotFound) {
		t.Fatalf("check: %v", err)
	}
	if _, err := f.s.Recompute(context.Background(), "no-such-outlet", f.now); !errors.Is(err, ErrOutletNotFound) {
		t.Fatalf("recompute: %v", err)
	}
	if err := f.s.Hold(context.Background(), "no-such-outlet", f.now); !errors.Is(err, ErrOutletNotFound) {
		t.Fatalf("hold: %v", err)
	}
}
