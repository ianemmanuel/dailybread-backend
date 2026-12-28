package controls

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/merchanttest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/tradetest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

type fx struct {
	*tradetest.Seed
	facts *tradetest.Facts
	h     *Handlers
	clock time.Time
	o     string
}

// The outlet trades 08:00–20:00 every day in Nairobi (UTC+3); it is Monday
// 2026-12-21, 13:00 there.
func newFx(t *testing.T) *fx {
	tx := testdb.Tx(t)
	f := &fx{Seed: tradetest.New(t, tx, "71"), facts: tradetest.Good(), clock: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)}
	f.h = &Handlers{Store: store.New(tx, nil), Trading: f.facts.Trading(), Now: func() time.Time { return f.clock }}
	f.o = f.Outlet("One", "ACTIVE")
	return f
}

type answer struct {
	Status int `json:"-"`
	Code   string
	Data   struct {
		Mode            string
		ModeUntil       *time.Time
		ModeReason      *string
		Open            bool
		AcceptingOrders bool
		ClosedBecause   *string
		Reasons         []string
		LongestOverride *int `json:"longestOverrideMinutes"`
		Inherits        bool
		Hours, OwnHours []struct{ DayOfWeek, OpenTime, CloseTime string }
	}
}

func (f *fx) call(hf httpx.HandlerFunc, outlet, body string) answer {
	f.T.Helper()
	req := httptest.NewRequest("PUT", "/x", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.SetPathValue("id", outlet)
	req = req.WithContext(merchanttest.WithMerchant(req.Context(), f.User, f.Merchant))
	rec := httptest.NewRecorder()
	if err := hf(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	var a answer
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		f.T.Fatal(err)
	}
	a.Status = rec.Code
	return a
}

func (f *fx) want(a answer, status int, code string) answer {
	f.T.Helper()
	if a.Status != status || (code != "" && a.Code != code) {
		f.T.Fatalf("got %d %s %+v, want %d %s", a.Status, a.Code, a.Data, status, code)
	}
	return a
}

func (f *fx) mode(mode string, until ...string) string {
	b := `{"mode":"` + mode + `"`
	if len(until) > 0 {
		b += `,"until":"` + until[0] + `"`
	}
	if mode == "FORCE_CLOSED" {
		b += `,"reason":" No gas "`
	}
	return b + `}`
}

func at(s string) time.Time {
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return v
}

func (f *fx) runs(a answer, mode string, until string, open bool) {
	f.T.Helper()
	d := a.Data
	if d.Mode != mode || d.Open != open || (until == "") != (d.ModeUntil == nil) || (until != "" && !d.ModeUntil.Equal(at(until))) {
		f.T.Fatalf("%s until %v, open %v; want %s until %s, open %v", d.Mode, d.ModeUntil, d.Open, mode, until, open)
	}
}

func TestOverrides(t *testing.T) {
	f := newFx(t)
	f.runs(f.want(f.call(f.h.GetAvailability, f.o, ""), 200, ""), "AUTO", "", true)
	// Closed by hand while the schedule is open: until it next opens.
	a := f.want(f.call(f.h.PutAvailability, f.o, f.mode("FORCE_CLOSED")), 200, "")
	f.runs(a, "FORCE_CLOSED", "2026-12-22T05:00:00Z", false)
	if a.Data.AcceptingOrders || a.Data.LongestOverride != nil {
		t.Fatalf("%+v", a.Data)
	}
	if a.Data.ModeReason == nil || *a.Data.ModeReason != "No gas" ||
		f.One(`SELECT "changes"->'after'->>'reason' FROM "AuditLog" WHERE "action" = 'outlet.availability_changed' AND "entityId" = $1`, f.o) != "No gas" {
		t.Fatalf("the reason is not kept: %+v", a.Data)
	}
	// It lapses on its own: nothing has to run.
	f.clock = at("2026-12-22T04:59:59Z")
	f.runs(f.call(f.h.GetAvailability, f.o, ""), "FORCE_CLOSED", "2026-12-22T05:00:00Z", false)
	f.clock = at("2026-12-22T05:00:00Z")
	f.runs(f.call(f.h.GetAvailability, f.o, ""), "AUTO", "", true)
	// Open after hours: until the next scheduled close.
	f.clock = at("2026-12-22T18:00:00Z")
	f.runs(f.want(f.call(f.h.PutAvailability, f.o, f.mode("FORCE_OPEN")), 200, ""), "FORCE_OPEN", "2026-12-23T17:00:00Z", true)
	// Ended by hand; asking again is no second change.
	f.runs(f.want(f.call(f.h.PutAvailability, f.o, f.mode("AUTO")), 200, ""), "AUTO", "", false)
	f.want(f.call(f.h.PutAvailability, f.o, f.mode("AUTO")), 200, "")
	if n := f.One(`SELECT (SELECT count(*) FROM "AuditLog" WHERE "action" = 'outlet.availability_changed' AND "entityId" = $1 AND "merchantUserId" = $2)::text||'/'||
		(SELECT count(*) FROM "OutboxMessage" WHERE "topic" = 'merchant.outlet.availability_changed' AND "key" = $1)::text||'/'||
		(SELECT string_agg("mode"::text||' '||to_char("endedAt", 'DD HH24:MI'), ',' ORDER BY "startsAt") FROM "OutletAvailabilityOverride" WHERE "outletId" = $1)`, f.o, f.User); n != "3/3/FORCE_CLOSED 22 05:00,FORCE_OPEN 22 18:00" {
		t.Fatalf("on record: %s", n)
	}
}

func TestOverrideRefusals(t *testing.T) {
	f := newFx(t)
	later := "2026-12-21T12:00:00Z"
	f.want(f.call(f.h.PutAvailability, f.o, `{"mode":"OPEN"}`), 400, "VALIDATION_ERROR")
	f.want(f.call(f.h.PutAvailability, f.o, f.mode("AUTO", later)), 400, "VALIDATION_ERROR")
	for _, b := range []string{`{"mode":"FORCE_CLOSED"}`, `{"mode":"FORCE_CLOSED","reason":"  "}`, `{"mode":"FORCE_OPEN","reason":"Why not"}`,
		`{"mode":"FORCE_CLOSED","reason":"` + strings.Repeat("é", 201) + `"}`} {
		f.want(f.call(f.h.PutAvailability, f.o, b), 400, "VALIDATION_ERROR")
	}
	f.want(f.call(f.h.PutAvailability, f.o, f.mode("FORCE_CLOSED", "2026-12-21T10:00:00Z")), 400, "VALIDATION_ERROR")
	// No maximum has been decided: no period can be chosen.
	f.want(f.call(f.h.PutAvailability, f.o, f.mode("FORCE_CLOSED", later)), 422, "OVERRIDE_PERIOD_NOT_AVAILABLE")
	f.h.Longest = 3 * time.Hour
	f.runs(f.want(f.call(f.h.PutAvailability, f.o, f.mode("FORCE_CLOSED", later)), 200, ""), "FORCE_CLOSED", later, false)
	f.want(f.call(f.h.PutAvailability, f.o, f.mode("FORCE_CLOSED", "2026-12-21T13:00:01Z")), 422, "OVERRIDE_TOO_LONG")
	// A boundary beyond the maximum is brought forward to it.
	f.runs(f.want(f.call(f.h.PutAvailability, f.o, f.mode("FORCE_CLOSED")), 200, ""), "FORCE_CLOSED", "2026-12-21T13:00:00Z", false)

	f.want(f.call(f.h.PutAvailability, "nope", f.mode("AUTO")), 404, "NOT_FOUND")
	other := tradetest.New(t, f.DB, "72")
	f.want(f.call(f.h.PutAvailability, other.Outlet("Theirs", "ACTIVE"), f.mode("FORCE_CLOSED")), 404, "NOT_FOUND")
	f.want(f.call(f.h.PutAvailability, f.Outlet("Waiting", "PENDING_ACTIVATION"), f.mode("FORCE_OPEN")), 409, "OUTLET_NOT_ACTIVE")
	bare := f.Outlet("No hours", "ACTIVE")
	f.Exec(`DELETE FROM "OutletOperatingHours" WHERE "outletId" = $1`, bare)
	f.want(f.call(f.h.PutAvailability, bare, f.mode("FORCE_OPEN")), 422, "OVERRIDE_NEEDS_SCHEDULE")
}

// Opening by hand never opens what may not operate, and a suspension made while
// it is open closes it.
func TestAnOverrideNeverBypasses(t *testing.T) {
	f := newFx(t)
	f.want(f.call(f.h.PutAvailability, f.o, f.mode("FORCE_OPEN")), 200, "")
	f.Exec(`UPDATE "Outlet" SET "status" = 'SUSPENDED', "adminSuspendedAt" = now() WHERE "id" = $1`, f.o)
	if a := f.call(f.h.GetAvailability, f.o, ""); a.Data.AcceptingOrders || len(a.Data.Reasons) != 1 || a.Data.Reasons[0] != "OUTLET_SUSPENDED" {
		t.Fatalf("suspended: %+v", a.Data)
	}
	f.want(f.call(f.h.PutAvailability, f.o, f.mode("FORCE_OPEN")), 409, "OUTLET_NOT_ACTIVE")
	// Closing changes no lifecycle, and following the schedule is always possible.
	f.want(f.call(f.h.PutAvailability, f.o, f.mode("AUTO")), 200, "")
	if s := f.One(`SELECT "status"::text FROM "Outlet" WHERE "id" = $1`, f.o); s != "SUSPENDED" {
		t.Fatal(s)
	}
}

// The closures of before overrides still close, and any choice replaces them.
func TestLegacyPauses(t *testing.T) {
	f := newFx(t)
	f.Exec(`UPDATE "Outlet" SET "temporarilyClosedUntil" = '2026-12-24' WHERE "id" = $1`, f.o)
	if a := f.call(f.h.GetAvailability, f.o, ""); a.Data.AcceptingOrders {
		t.Fatalf("closed until the 24th: %+v", a.Data)
	}
	f.runs(f.want(f.call(f.h.PutAvailability, f.o, f.mode("AUTO")), 200, ""), "AUTO", "", true)
}

const evening = `{"dayOfWeek":"MONDAY","openTime":"18:00","closeTime":"02:00"}`

func TestHours(t *testing.T) {
	f := newFx(t)
	for name, body := range map[string]string{"empty": `{"hours":[]}`, "none": `{}`, "bad day": `{"hours":[{"dayOfWeek":"FUNDAY"}]}`, "bad time": `{"hours":[{"dayOfWeek":"MONDAY","openTime":"8","closeTime":"10:00"}]}`,
		"no time at all": `{"hours":[{"dayOfWeek":"MONDAY","openTime":"10:00","closeTime":"10:00"}]}`, "twice": `{"hours":[` + evening + `,` + evening + `]}`} {
		if a := f.call(f.h.PutHours, f.o, body); a.Status != 400 || a.Code != "INVALID_OPERATING_HOURS" {
			t.Errorf("%s: %d %s", name, a.Status, a.Code)
		}
	}
	f.want(f.call(f.h.PutHours, f.o, `{"inherit":true}`), 409, "NO_DEFAULT_SCHEDULE")
	f.want(f.call(f.h.PutHours, f.o, `{"inherit":true,"hours":[`+evening+`]}`), 400, "VALIDATION_ERROR")

	// Closed by hand until tomorrow 08:00; the new week moves that to 18:00 today.
	f.want(f.call(f.h.PutAvailability, f.o, f.mode("FORCE_CLOSED")), 200, "")
	f.want(f.call(f.h.PutHours, f.o, `{"hours":[`+evening+`]}`), 200, "")
	f.runs(f.call(f.h.GetAvailability, f.o, ""), "FORCE_CLOSED", "2026-12-21T15:00:00Z", false)
	// The week before is history, with when it ended; saving the same is no change.
	f.want(f.call(f.h.PutHours, f.o, `{"hours":[`+evening+`]}`), 200, "")
	if n := f.One(`SELECT count(*) FILTER (WHERE "isActive")::text||'/'||count(*) FILTER (WHERE NOT "isActive" AND "validUntil" = $2)::text FROM "OutletOperatingHours" WHERE "outletId" = $1`, f.o, f.clock); n != "1/7" {
		t.Fatalf("history: %s", n)
	}
	// Past midnight still belongs to Monday's window.
	f.want(f.call(f.h.PutAvailability, f.o, f.mode("AUTO")), 200, "")
	f.clock = at("2026-12-21T22:59:00Z")
	f.runs(f.call(f.h.GetAvailability, f.o, ""), "AUTO", "", true)
	f.clock = at("2026-12-21T23:00:00Z")
	f.runs(f.call(f.h.GetAvailability, f.o, ""), "AUTO", "", false)

	other := tradetest.New(t, f.DB, "72")
	f.want(f.call(f.h.PutHours, other.Outlet("Theirs", "ACTIVE"), `{"hours":[`+evening+`]}`), 404, "NOT_FOUND")
	f.Exec(`UPDATE "Outlet" SET "status" = 'DECOMMISSIONED', "decommissionedAt" = now(), "decommissionReason" = 'x' WHERE "id" = $1`, f.o)
	f.want(f.call(f.h.PutHours, f.o, `{"hours":[`+evening+`]}`), 403, "OUTLET_DECOMMISSIONED")
}

// Following the merchant's default is a choice; changing the default changes
// exactly the outlets that made it, and going back keeps the outlet's own week.
func TestInheritedHours(t *testing.T) {
	f := newFx(t)
	own := f.Outlet("Own", "ACTIVE")
	f.want(f.call(f.h.PutDefault, "", `{"hours":[`+evening+`]}`), 200, "")
	f.runs(f.call(f.h.GetAvailability, f.o, ""), "AUTO", "", true) // nothing follows it yet
	a := f.want(f.call(f.h.PutHours, f.o, `{"inherit":true}`), 200, "")
	if !a.Data.Inherits || len(a.Data.Hours) != 1 || len(a.Data.OwnHours) != 7 {
		t.Fatalf("%+v", a.Data)
	}
	f.runs(f.call(f.h.GetAvailability, f.o, ""), "AUTO", "", false)
	f.want(f.call(f.h.PutDefault, "", `{"hours":[{"dayOfWeek":"MONDAY","openTime":"12:00","closeTime":"14:00"}]}`), 200, "")
	f.runs(f.call(f.h.GetAvailability, f.o, ""), "AUTO", "", true)
	if n := f.One(`SELECT string_agg(DISTINCT "key", ',') FROM "OutboxMessage" WHERE "topic" = 'merchant.outlet.availability_changed' AND "payload"->>'cause' = 'merchant_hours'`); n != f.o {
		t.Fatalf("told of a change to %s", n)
	}
	if n := f.One(`SELECT "metadata"->>'outletIds' FROM "AuditLog" WHERE "action" = 'merchant_account.hours_changed' AND "entityId" = $1 AND "changes"->'before' <> '[]'`, f.Merchant); !strings.Contains(n, f.o) || strings.Contains(n, own) {
		t.Fatalf("on record: %s", n)
	}
	if n := f.One(`SELECT count(*) FILTER (WHERE "isActive")::text||'/'||count(*)::text FROM "MerchantOperatingHours" WHERE "merchantId" = $1`, f.Merchant); n != "1/2" {
		t.Fatalf("default history: %s", n)
	}
}
