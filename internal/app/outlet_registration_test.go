package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// atOnce runs do for 0..n-1 together and gives up after 20 seconds: requests
// that starve each other of connections never answer.
func atOnce(n int, do func(ctx context.Context, i int)) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { do(ctx, i) })
	}
	wg.Wait()
}

func (f *cfx) send(ctx context.Context, w who, method, path, body string) (int, string) {
	req := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+w.token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// Submitting an application, approving it and moving a pin each hold the
// merchant's row while the real Geography is asked. It answers on the same
// connection: with one of its own, more of them than there are connections
// would wait on each other for ever.
func TestRegistrationsNeedOneConnectionEach(t *testing.T) {
	for _, c := range []struct {
		name, pool string
		n          int
	}{{"one connection", "pool_max_conns=1", 1}, {"four times the pool", "pool_max_conns=3", 12}} {
		t.Run(c.name, func(t *testing.T) {
			f := newCfx(t, c.pool)
			around := `{"type":"Polygon","coordinates":[[[36,-2],[37,-2],[37,-1],[36,-1],[36,-2]]]}`
			f.exec(`UPDATE "Country" SET "readyForMerchantOnboarding"=true WHERE "id"=$1`, f.country)
			f.exec(`INSERT INTO "MarketplaceArea" ("countryId","name","publicName","slug","timezone","boundaries","authorizedAt","outletRegistrationEnabled")
				VALUES ($1,'ZZ Area','ZZ Area','zz-area','Africa/Nairobi',$2,now(),true)`, f.country, around)
			format := f.one(`INSERT INTO "OperatingFormat" ("code","name") VALUES ('ZZ_KITCHEN','ZZ Kitchen') RETURNING "id"`)
			f.exec(`INSERT INTO "OperatingFormatCountry" ("operatingFormatId","countryId","status") VALUES ($1,$2,'ACTIVE')`, format, f.country)
			rev := f.admin(f.country, iam.PermMerchantsOutletApplicationsRead, iam.PermMerchantsOutletApplicationsClaim, iam.PermMerchantsOutletApplicationsReview, iam.PermMerchantsOutletApplicationsApprove)

			users, apps := make([]who, c.n), make([]string, c.n)
			for i := range c.n {
				users[i] = f.merchant()
				a := f.want(f.call(users[i], "POST", mer+"/outlet-applications", map[string]any{"name": "ZZ Kitchen " + users[i].merchant[:8], "operatingFormatId": format,
					"addressLine1": "1 Road", "cityId": f.city, "latitude": -1.2 - float64(i)/100, "longitude": 36.8}), 201, "")
				apps[i] = a.data["id"].(string)
			}
			ok := func(what string, status int, body string) {
				if status != http.StatusOK {
					t.Errorf("%s: %d %.300s", what, status, body)
				}
			}
			atOnce(c.n, func(ctx context.Context, i int) {
				s, b := f.send(ctx, users[i], "POST", mer+"/outlet-applications/"+apps[i]+"/submit", "")
				ok("submit", s, b)
			})
			if t.Failed() {
				return
			}
			sent := make([]string, c.n)
			for i, a := range apps {
				f.want(f.call(rev, "POST", erp+"/outlet-applications/"+a+"/claim", nil), 200, "")
				sent[i] = f.one(`SELECT s."id" FROM "ReviewSubmission" s JOIN "ReviewCase" c ON c."id"=s."caseId" WHERE c."outletApplicationId"=$1`, a)
			}
			atOnce(c.n, func(ctx context.Context, i int) {
				s, b := f.send(ctx, rev, "POST", erp+"/outlet-applications/"+apps[i]+"/approve", `{"submissionId":"`+sent[i]+`"}`)
				ok("approve", s, b)
			})
			if t.Failed() {
				return
			}
			outlets := make([]string, c.n)
			for i, a := range apps {
				outlets[i] = f.one(`SELECT "outletId" FROM "OutletApplication" WHERE "id"=$1 AND "status"='APPROVED'`, a)
			}
			atOnce(c.n, func(ctx context.Context, i int) {
				s, b := f.send(ctx, users[i], "PATCH", mer+"/outlets/"+outlets[i], `{"latitude":-1.5}`)
				ok("move", s, b)
			})
			// The same policy still refuses: outside the area nothing moves.
			f.want(f.call(users[0], "PATCH", mer+"/outlets/"+outlets[0], map[string]any{"latitude": 5}), 422, "OUTSIDE_MARKETPLACE_AREA")
			if n := f.count(`SELECT count(*)::int FROM "Outlet" WHERE "latitude" = -1.5`); n != c.n {
				t.Errorf("%d pins moved, want %d", n, c.n)
			}
		})
	}
}
