package access

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/merchanttest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// TestRolePermissionTable pins the fixed table (PLAN G-3, G.0): who may do
// what. A change here is a business decision, not a refactor.
func TestRolePermissionTable(t *testing.T) {
	all := []Permission{MembersManage, MerchantProfileRead, MerchantProfileManage, LegalEntityRead, OutletsRead,
		OutletsManage, OutletAvailabilityManage, OutletHoursManage, OutletProfileManage, MenuManage,
		ListingAvailability, DiscountsManage, FinanceManage, DocumentsManage, OrdersManage}
	manager := map[Permission]bool{MerchantProfileRead: true, OutletsRead: true, OutletAvailabilityManage: true,
		OutletHoursManage: true, ListingAvailability: true, OrdersManage: true}
	staff := map[Permission]bool{MerchantProfileRead: true, OutletsRead: true, ListingAvailability: true, OrdersManage: true}
	for _, p := range all {
		if !Has(MerchantAdmin, p) {
			t.Errorf("MERCHANT_ADMIN lacks %s", p)
		}
		if Has(OutletManager, p) != manager[p] {
			t.Errorf("OUTLET_MANAGER %s: %v", p, Has(OutletManager, p))
		}
		if Has(Staff, p) != staff[p] {
			t.Errorf("STAFF %s: %v", p, Has(Staff, p))
		}
	}
	if Has("OWNER", MembersManage) || Has("ADMIN", MembersManage) {
		t.Fatal("there is no OWNER or ADMIN role")
	}
}

// TestFixtureIsTheTable: testdata/permissions.json is the table, and the
// Express backend's copy (its permission gates) is identical.
func TestFixtureIsTheTable(t *testing.T) {
	ours, err := TableJSON()
	if err != nil {
		t.Fatal(err)
	}
	ours = append(ours, '\n')
	if os.Getenv("UPDATE_FIXTURE") == "1" {
		_ = os.WriteFile(filepath.Join("testdata", "permissions.json"), ours, 0o644)
	}
	file, err := os.ReadFile(filepath.Join("testdata", "permissions.json"))
	if err != nil {
		t.Fatal(err)
	}
	crlf := func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }
	if !bytes.Equal(crlf(file), ours) {
		t.Fatal("testdata/permissions.json differs from the table: run with UPDATE_FIXTURE=1 and copy it to the Express backend")
	}
	express := filepath.Join("..", "..", "..", "..", "..", "..", "DailyBread", "apps", "backend", "src",
		"modules", "merchant", "access", "merchant.permissions.json")
	theirs, err := os.ReadFile(express)
	if os.IsNotExist(err) {
		t.Skip("the DailyBread repository is not beside this one")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(crlf(theirs), ours) {
		t.Fatal("the Express backend's merchant.permissions.json differs: copy testdata/permissions.json over")
	}
}

type fakeStatus map[string]string

func (f fakeStatus) MerchantStatus(_ context.Context, id string) (string, error) { return f[id], nil }

func TestGateRefusals(t *testing.T) {
	g := Gate{Merchants: fakeStatus{"m_active": "ACTIVE", "m_susp": "SUSPENDED", "m_banned": "BANNED"}}
	run := func(ctx context.Context, path string, p func() error) *httpx.Error {
		t.Helper()
		_ = path
		err := p()
		var e *httpx.Error
		if err == nil {
			return nil
		}
		if !errors.As(err, &e) {
			t.Fatalf("unexpected %v", err)
		}
		return e
	}
	req := func(ctx context.Context, outlet string) *http.Request {
		r := httptest.NewRequest("GET", "/x", nil).WithContext(ctx)
		r.SetPathValue("id", outlet)
		return r
	}
	bg := context.Background()
	cases := []struct {
		name   string
		ctx    context.Context
		perm   Permission
		outlet string // "" = merchant route
		status int
		code   string
	}{
		{"admin may", merchanttest.WithMember(bg, "u", "m_active", MerchantAdmin, nil), MembersManage, "", 0, ""},
		{"staff may not manage members", merchanttest.WithMember(bg, "u", "m_active", Staff, nil), MembersManage, "", 403, "MERCHANT_PERMISSION_DENIED"},
		{"manager may not edit the profile", merchanttest.WithMember(bg, "u", "m_active", OutletManager, nil), MerchantProfileManage, "", 403, "MERCHANT_PERMISSION_DENIED"},
		{"suspended merchant is locked out", merchanttest.WithMember(bg, "u", "m_susp", MerchantAdmin, nil), MembersManage, "", 403, "INVALID_MERCHANT_STATE"},
		{"banned merchant is locked out", merchanttest.WithMember(bg, "u", "m_banned", MerchantAdmin, nil), OutletsRead, "", 403, "INVALID_MERCHANT_STATE"},
		{"no merchant", merchanttest.WithMerchant(bg, "u", ""), OutletsRead, "", 404, "MERCHANT_NOT_FOUND"},
		{"banned login", merchanttest.WithBannedMerchant(bg, "u"), OutletsRead, "", 403, "INVALID_MERCHANT_STATE"},
		{"in-scope outlet", merchanttest.WithMember(bg, "u", "m_active", OutletManager, []string{"o1"}), OutletHoursManage, "o1", 0, ""},
		{"out-of-scope outlet is 404", merchanttest.WithMember(bg, "u", "m_active", OutletManager, []string{"o1"}), OutletHoursManage, "o2", 404, "NOT_FOUND"},
		{"staff may mark sold out at its outlet", merchanttest.WithMember(bg, "u", "m_active", Staff, []string{"o1"}), ListingAvailability, "o1", 0, ""},
		{"staff may not mark sold out elsewhere", merchanttest.WithMember(bg, "u", "m_active", Staff, []string{"o1"}), ListingAvailability, "o2", 404, "NOT_FOUND"},
		{"staff may not pause its outlet", merchanttest.WithMember(bg, "u", "m_active", Staff, []string{"o1"}), OutletAvailabilityManage, "o1", 403, "MERCHANT_PERMISSION_DENIED"},
		{"staff may not write the menu", merchanttest.WithMember(bg, "u", "m_active", Staff, nil), MenuManage, "", 403, "MERCHANT_PERMISSION_DENIED"},
		{"admin covers every outlet", merchanttest.WithMember(bg, "u", "m_active", MerchantAdmin, nil), OutletsManage, "o9", 0, ""},
	}
	// What reaches every outlet at once: a member covering them all, never staff.
	for name, c := range map[string]struct {
		role    Role
		outlets []string
		ok      bool
	}{
		"admin": {MerchantAdmin, nil, true}, "manager of all": {OutletManager, nil, true}, "manager of one": {OutletManager, []string{"o1"}, false},
		"staff of one": {Staff, []string{"o1"}, false}, "staff of all": {Staff, nil, false},
	} {
		ctx := merchanttest.WithMember(bg, "u", "m_active", c.role, c.outlets)
		e := run(ctx, "", func() error { return g.EveryOutlet(ListingAvailability).Gate()(req(ctx, "")) })
		if (e == nil) != c.ok || (e != nil && e.Code != "MERCHANT_PERMISSION_DENIED") {
			t.Errorf("every outlet, %s: %+v", name, e)
		}
	}
	for _, c := range cases {
		pol := g.Permission(c.perm)
		if c.outlet != "" {
			pol = g.OutletPermission(c.perm, "id")
		}
		e := run(c.ctx, "", func() error { return pol.Gate()(req(c.ctx, c.outlet)) })
		switch {
		case c.status == 0 && e != nil:
			t.Errorf("%s: refused %d %s", c.name, e.Status, e.Code)
		case c.status != 0 && (e == nil || e.Status != c.status || e.Code != c.code):
			t.Errorf("%s: got %+v, want %d %s", c.name, e, c.status, c.code)
		}
	}
}
