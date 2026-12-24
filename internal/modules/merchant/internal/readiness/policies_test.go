package readiness_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/readiness"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/tradetest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

func TestPolicies(t *testing.T) {
	db := testdb.Tx(t)
	f, facts := tradetest.New(t, db, "81"), tradetest.Good()
	clock := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	h := &readiness.Policies{Store: store.New(db, nil), Geography: facts, Now: func() time.Time { clock = clock.Add(time.Second); return clock }}
	type policy struct {
		ID, CountryID, UpdatedAt string
		Finance                  *string
		FinanceLegalBasis        *string
		EndedAt                  *string
	}
	call := func(scope iam.Scope, hf httpx.HandlerFunc, id, body string, status int, code string) (one policy, all []policy) {
		t.Helper()
		req := httptest.NewRequest("POST", "/x", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.SetPathValue("id", id)
		req = req.WithContext(admintest.WithAdmin(req.Context(), f.Admin, scope))
		rec := httptest.NewRecorder()
		if err := hf(rec, req); err != nil {
			httpx.WriteError(rec, req, err)
		}
		var r struct {
			Code string
			Data json.RawMessage
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &r)
		if rec.Code != status || (code != "" && r.Code != code) {
			t.Fatalf("got %d %s, want %d %s", rec.Code, rec.Body, status, code)
		}
		var list struct{ Policies []policy }
		_ = json.Unmarshal(r.Data, &one)
		_ = json.Unmarshal(r.Data, &list)
		return one, list.Policies
	}
	in := iam.CountryScope(f.Country)
	const law = `"financeLegalBasis":"ZZ Payments Act 2020, s. 4"`
	country := `{"countryId":"` + f.Country + `",`
	call(in, h.Create, "", country+`"reason":"says nothing"}`, 400, "VALIDATION_ERROR")
	call(in, h.Create, "", country+`"finance":"SOMETIMES","reason":"x"}`, 400, "VALIDATION_ERROR")
	call(in, h.Create, "", country+`"finance":"REQUIRED","financeLegalBasis":"ZZ Payments Act 2020, s. 4"}`, 400, "VALIDATION_ERROR")
	call(in, h.Create, "", country+`"merchantTypeId":"nope","finance":"REVIEW","reason":"x"}`, 400, "VALIDATION_ERROR")
	facts.OtherCities = true
	call(in, h.Create, "", country+`"cityId":"elsewhere","finance":"REVIEW","reason":"x"}`, 400, "VALIDATION_ERROR")
	facts.OtherCities = false
	// A market-scoped admin decides nothing for a country; another country's
	// admin does not learn it exists.
	call(iam.MarketScope("area", f.Country), h.Create, "", country+`"finance":"REVIEW","reason":"x"}`, 404, "COUNTRY_NOT_FOUND")
	// Requiring a payout account takes the law that asks for one; nothing else
	// may cite it.
	for _, no := range []string{`"finance":"REQUIRED"`, `"finance":"REQUIRED","financeLegalBasis":"  "`, `"finance":"REQUIRED","financeLegalBasis":"the law"`,
		`"finance":"REQUIRED","financeLegalBasis":"` + strings.Repeat("x", 501) + `"`, `"finance":"REVIEW",` + law, `"activation":"MANUAL",` + law} {
		call(in, h.Create, "", country+no+`,"reason":"x"}`, 400, "VALIDATION_ERROR")
	}
	p, _ := call(in, h.Create, "", country+`"finance":"REQUIRED",`+law+`,"reason":"payouts first"}`, 201, "")
	if p.FinanceLegalBasis == nil || !strings.Contains(law, *p.FinanceLegalBasis) {
		t.Fatalf("the basis: %+v", p)
	}
	call(in, h.Create, "", country+`"finance":"ADVISORY","reason":"x"}`, 409, "DUPLICATE_RECORD")
	call(in, h.Create, "", country+`"cityId":"`+f.City+`","merchantTypeId":"`+f.Type+`","activation":"MANUAL","reason":"a launch"}`, 201, "")

	// It is asked at the next assessment, and the narrower one adds to it.
	o := f.Outlet("One", "PENDING_ACTIVATION")
	facts.Money.Met = false
	s, err := facts.Assessor().Assess(t.Context(), db, o, clock)
	if err != nil || strings.Join(s.Codes(readiness.Blocker), ",") != readiness.PayoutUnverified || strings.Join(s.Codes(readiness.Review), ",") != readiness.ManualActivation {
		t.Fatalf("%+v, %v", s.Items, err)
	}

	other := iam.CountryScope("elsewhere")
	version := `"updatedAt":"` + p.UpdatedAt + `"`
	call(in, h.Replace, p.ID, `{"finance":"REQUIRED","reason":"x",`+version+`}`, 400, "VALIDATION_ERROR") // not carried over: stated again
	call(other, h.Replace, p.ID, `{"finance":"ADVISORY","reason":"x",`+version+`}`, 404, "NOT_FOUND")
	call(in, h.Replace, p.ID, `{"finance":"ADVISORY","reason":"x","updatedAt":"2020-01-01T00:00:00.000Z"}`, 409, "VERSION_CONFLICT")
	q, _ := call(in, h.Replace, p.ID, `{"finance":"ADVISORY","reason":"loosened",`+version+`}`, 200, "")
	if q.Finance == nil || *q.Finance != "ADVISORY" || q.FinanceLegalBasis != nil {
		t.Fatalf("%+v", q)
	}
	call(in, h.End, p.ID, `{"reason":"x",`+version+`}`, 409, "VERSION_CONFLICT")
	call(in, h.End, p.ID, `{"updatedAt":"`+q.UpdatedAt+`"}`, 400, "VALIDATION_ERROR")
	call(in, h.End, p.ID, `{"reason":"over","updatedAt":"`+q.UpdatedAt+`"}`, 200, "")
	call(in, h.End, p.ID, `{"reason":"over","updatedAt":"`+q.UpdatedAt+`"}`, 404, "NOT_FOUND")
	if _, all := call(in, h.List, "", "", 200, ""); len(all) != 1 {
		t.Fatalf("in force: %+v", all)
	}
	if _, all := call(other, h.List, "", "", 200, ""); len(all) != 0 {
		t.Fatalf("another country's: %+v", all)
	}
	if n := f.One(`SELECT string_agg("action", ',' ORDER BY "createdAt", "action") FROM "AuditLog" WHERE "entityId" = $1`, p.ID); n != "outlet_readiness_policy.created,outlet_readiness_policy.changed,outlet_readiness_policy.ended" {
		t.Fatalf("on record: %s", n)
	}
	if b := f.One(`SELECT "changes"->'after'->>'financeLegalBasis' FROM "AuditLog" WHERE "entityId" = $1 AND "action" = 'outlet_readiness_policy.created'`, p.ID); !strings.Contains(law, b) || b == "" {
		t.Fatalf("the basis on record: %q", b)
	}
}

// The table holds the same rule, for a policy that is not written through the
// API (the ones a release sets before Go starts).
func TestARequiredPayoutAccountNamesItsLaw(t *testing.T) {
	for name, c := range map[string]struct {
		finance, basis any
		ok             bool
	}{
		"required, no law":     {"REQUIRED", nil, false},
		"required, blank":      {"REQUIRED", "              ", false},
		"required, too short":  {"REQUIRED", "the law", false},
		"required by a law":    {"REQUIRED", "ZZ Payments Act 2020, s. 4", true},
		"review":               {"REVIEW", nil, true},
		"review citing a law":  {"REVIEW", "ZZ Payments Act 2020, s. 4", false},
		"silent":               {nil, nil, true},
		"silent, citing a law": {nil, "ZZ Payments Act 2020, s. 4", false},
	} {
		t.Run(name, func(t *testing.T) {
			db := testdb.Tx(t)
			f := tradetest.New(t, db, "82")
			_, err := db.Exec(t.Context(), `INSERT INTO "OutletReadinessPolicy" ("countryId", "activation", "finance", "financeLegalBasis", "reason") VALUES ($1, 'AUTOMATIC', $2, $3, 'x')`, f.Country, c.finance, c.basis)
			if (err == nil) != c.ok || (err != nil && !strings.Contains(err.Error(), "OutletReadinessPolicy_finance_basis_check")) {
				t.Fatalf("%v", err)
			}
		})
	}
}
