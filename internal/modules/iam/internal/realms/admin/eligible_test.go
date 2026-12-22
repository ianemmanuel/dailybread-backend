package admin

import (
	"context"
	"testing"
)

// Who can be handed review work: the effective permissions and scope a
// request would have, never the role or a raw grant.
func TestEligibleForWork(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	country := one[string](t, tx, `INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('ZZ Elig','ZZEL','KES','+99992','zz-elig') RETURNING "id"`)
	other := one[string](t, tx, `INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('ZZ Elig B','ZZEB','KES','+99993','zz-elig-b') RETURNING "id"`)
	area := one[string](t, tx, `INSERT INTO "MarketplaceArea" ("countryId","name","publicName","slug","timezone","boundaries","authorizedAt")
		VALUES ($1,'ZZ Elig','ZZ Elig','zz-elig','Africa/Nairobi',$2::jsonb,CURRENT_TIMESTAMP) RETURNING "id"`, country,
		`{"type":"Polygon","coordinates":[[[-50,-60],[-49.99,-60],[-49.99,-59.99],[-50,-59.99],[-50,-60]]]}`)
	role := one[string](t, tx, `INSERT INTO "AdminRole" ("name","displayName") VALUES ('merchant_ops','Merchant Ops')
		ON CONFLICT ("name") DO UPDATE SET "name" = EXCLUDED."name" RETURNING "id"`)
	const key = PermissionKey("zz:elig:review")
	perm := one[string](t, tx, `INSERT INTO "AdminPermission" ("key","module") VALUES ($1,'zz') RETURNING "id"`, string(key))
	exec(t, tx, `INSERT INTO "AdminRolePermission" ("roleId","permissionId") VALUES ($1,$2)`, role, perm)
	mk := func(tag, status, available, scope string, c, a any, granted bool) string {
		id := one[string](t, tx, `INSERT INTO "AdminUser" ("email","firstName","lastName","status","reviewAvailability","roleId")
			VALUES ($1,$2,'Elig',$3::"AdminUserStatus",$4::"AdminReviewAvailability",$5) RETURNING "id"`, "zz-elig-"+tag+"@example.test", tag, status, available, role)
		exec(t, tx, `INSERT INTO "AdminUserScope" ("adminUserId","scopeType","countryId","marketplaceAreaId") VALUES ($1,$2::"AdminScopeType",$3,$4)`, id, scope, c, a)
		if granted {
			exec(t, tx, `INSERT INTO "AdminUserPermission" ("adminUserId","permissionId","grantedById") VALUES ($1,$2,$1)`, id, perm)
		}
		return id
	}
	want := map[string]Standing{
		mk("country", "active", "AVAILABLE", "COUNTRY", country, nil, true):      Eligible,
		mk("global", "active", "AVAILABLE", "GLOBAL", nil, nil, true):            Eligible,
		mk("away", "active", "UNAVAILABLE", "COUNTRY", country, nil, true):       Unavailable,
		mk("elsewhere", "active", "AVAILABLE", "COUNTRY", other, nil, true):      OutOfScope,
		mk("market", "active", "AVAILABLE", "MARKET", country, area, true):       OutOfScope,
		mk("ungranted", "active", "AVAILABLE", "COUNTRY", country, nil, false):   NotCapable,
		mk("suspended", "suspended", "AVAILABLE", "COUNTRY", country, nil, true): Inactive,
		"nobody": NotFound,
	}
	for id, st := range want {
		ref, got, err := StandingOf(ctx, tx, id, key, country)
		if err != nil || got != st {
			t.Errorf("%s: %s %v, want %s", ref.FirstName, got, err, st)
		}
	}
	refs, err := EligibleFor(ctx, tx, key, country)
	if err != nil || len(refs) != 2 || refs[0].FirstName != "country" || refs[0].Global || !refs[1].Global {
		t.Fatalf("eligible: %+v %v", refs, err)
	}
	// A key withdrawn from the role's pool is withdrawn from everybody.
	exec(t, tx, `DELETE FROM "AdminRolePermission" WHERE "permissionId" = $1`, perm)
	if refs, err := EligibleFor(ctx, tx, key, country); err != nil || len(refs) != 0 {
		t.Fatalf("after withdrawal: %+v %v", refs, err)
	}
}
