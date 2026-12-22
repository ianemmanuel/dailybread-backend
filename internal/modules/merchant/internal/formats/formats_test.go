package formats

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/reviewtest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

func TestCatalogIsGlobalAndEnablementIsTheCountrys(t *testing.T) {
	f := reviewtest.New(t, testdb.Tx(t))
	h := &Handlers{Store: f.Store, Now: f.Now}
	keys := []iam.PermissionKey{iam.PermSettingsOperatingFormatsRead, iam.PermSettingsOperatingFormatsManage}
	global, country := f.Admin(iam.GlobalScope, keys...), f.Admin(iam.CountryScope(f.Country), keys...)
	market := f.Admin(iam.MarketScope("area", f.Country), keys...)

	f.Want(f.As(country, h.Create, "", `{"code":"ZZ_STALL","name":"Stall"}`), 403, "GLOBAL_SCOPE_REQUIRED")
	f.Want(f.As(global, h.Create, "", `{"code":"9 bad","name":"Stall"}`), 400, "VALIDATION_ERROR")
	var a struct{ ID, Code string }
	f.Want(f.As(global, h.Create, "", `{"code":"zz_stall","name":"Stall"}`), 201, "").Into(t, &a)
	if a.Code != "ZZ_STALL" {
		t.Fatal(a.Code)
	}
	set := func(who *reviewtest.Admin, countryID string) int {
		ctx := admintest.WithAdminPermissions(context.Background(), who.ID, who.Scope, who.Keys...)
		req := httptest.NewRequest(http.MethodPut, "/x", strings.NewReader(`{"status":"ACTIVE"}`)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		req.SetPathValue("id", a.ID)
		req.SetPathValue("countryId", countryID)
		rec := httptest.NewRecorder()
		if err := h.SetCountry(rec, req); err != nil {
			httpx.WriteError(rec, req, err)
		}
		return rec.Code
	}
	if c := set(country, f.Country); c != 200 {
		t.Fatalf("own country: %d", c)
	}
	if c := set(country, f.Elsewhere); c != 404 {
		t.Fatalf("another country: %d", c)
	}
	if c := set(market, f.Country); c != 404 {
		t.Fatalf("a market admin: %d", c)
	}
	f.Want(f.As(country, h.Update, a.ID, `{"status":"DEPRECATED"}`), 403, "GLOBAL_SCOPE_REQUIRED")
	f.Want(f.As(global, h.Update, a.ID, `{"status":"DEPRECATED"}`), 200, "")
	f.Want(f.As(global, h.Update, "nope", `{}`), 404, "NOT_FOUND")
	if s := string(f.Want(f.List(country, h.List, ""), 200, "").Data); !strings.Contains(s, f.Country) || strings.Contains(s, "outletCount") {
		t.Fatalf("country view: %s", s)
	}
	if n := f.Count(`SELECT count(*) FROM "AuditLog" WHERE "entityType" = 'OperatingFormat' AND "entityId" = $1`, a.ID); n != 3 {
		t.Fatalf("audits: %d", n)
	}
}
