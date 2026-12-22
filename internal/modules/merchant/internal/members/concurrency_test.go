package members

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
)

// Concurrency tests (PLAN 1.5): the winner must COMMIT for the loser to see
// it, which the shared dev database's rule (tests roll back) forbids, so
// each runs on a throwaway database built from every migration.

func race(n int, fn func(i int) result) []result {
	out := make([]result, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; out[i] = fn(i) }()
	}
	close(start)
	wg.Wait()
	return out
}

func statuses(rs []result) map[int]int {
	m := map[int]int{}
	for _, r := range rs {
		m[r.Status]++
	}
	return m
}

func TestTheLastTwoAdminsCannotBothLeave(t *testing.T) {
	f := newFixture(t, testdb.Throwaway(t))
	_, _, token := f.invite(f.applicant, "zz-members-admin2@example.test", "MERCHANT_ADMIN", "ALL")
	want(t, f.accept(f.users["admin2"], token), http.StatusOK, "")
	for round := range 3 {
		rs := race(2, func(i int) result {
			return f.as([]string{f.applicant, f.users["admin2"]}[i], f.h.Leave, "POST", "/x", "", nil)
		})
		got := statuses(rs)
		if round == 0 && (got[http.StatusOK] != 1 || got[http.StatusConflict] != 1) {
			t.Fatalf("round %d: %+v %+v", round, got, rs)
		}
		if n := f.count(`SELECT count(*) FROM "MerchantMember" WHERE "merchantId" = $1 AND "status" = 'ACTIVE' AND "role" = 'MERCHANT_ADMIN'`, f.merchant); n != 1 {
			t.Fatalf("round %d: %d active admins", round, n)
		}
	}
}

func TestTheLastTwoAdminsCannotDemoteEachOther(t *testing.T) {
	f := newFixture(t, testdb.Throwaway(t))
	_, second, token := f.invite(f.applicant, "zz-members-admin2@example.test", "MERCHANT_ADMIN", "ALL")
	want(t, f.accept(f.users["admin2"], token), http.StatusOK, "")
	first := f.one(`SELECT "id" FROM "MerchantMember" WHERE "merchantId" = $1 AND "merchantUserId" = $2`, f.merchant, f.applicant)
	body, _ := json.Marshal(map[string]any{"role": "STAFF", "outletScope": "ALL"})
	rs := race(2, func(i int) result {
		as, target := f.applicant, second
		if i == 1 {
			as, target = f.users["admin2"], first
		}
		return f.as(as, f.h.Change, "PATCH", "/x", string(body), map[string]string{"memberId": target})
	})
	if n := f.count(`SELECT count(*) FROM "MerchantMember" WHERE "merchantId" = $1 AND "status" = 'ACTIVE' AND "role" = 'MERCHANT_ADMIN'`, f.merchant); n != 1 {
		t.Fatalf("%d active admins after %+v", n, rs)
	}
}

func TestOneTokenAcceptedTwiceAtOnce(t *testing.T) {
	f := newFixture(t, testdb.Throwaway(t))
	_, _, token := f.invite(f.applicant, "zz-members-staff@example.test", "STAFF", "ALL")
	rs := race(2, func(int) result { return f.accept(f.users["staff"], token) })
	got := statuses(rs)
	if got[http.StatusOK] != 1 || got[http.StatusGone]+got[http.StatusConflict] != 1 {
		t.Fatalf("%+v %+v", got, rs)
	}
	if n := f.count(`SELECT count(*) FROM "MerchantMember" WHERE "merchantUserId" = $1 AND "status" = 'ACTIVE'`, f.users["staff"]); n != 1 {
		t.Fatalf("%d memberships", n)
	}
}

func TestAcceptRacingARevoke(t *testing.T) {
	f := newFixture(t, testdb.Throwaway(t))
	_, memberID, token := f.invite(f.applicant, "zz-members-staff@example.test", "STAFF", "ALL")
	rs := race(2, func(i int) result {
		if i == 0 {
			return f.accept(f.users["staff"], token)
		}
		return f.as(f.applicant, f.h.Revoke, "DELETE", "/x", "", map[string]string{"memberId": memberID})
	})
	// Exactly one wins: either an ACTIVE member with an ACCEPTED invitation,
	// or a REMOVED member with a REVOKED one; never a mix.
	var status, inv string
	if err := f.db.QueryRow(context.Background(), `SELECT m."status"::text, i."status"::text FROM "MerchantMember" m
		JOIN "MerchantInvitation" i ON i."memberId" = m."id" WHERE m."id" = $1`, memberID).Scan(&status, &inv); err != nil {
		t.Fatal(err)
	}
	if (status == "ACTIVE") != (inv == "ACCEPTED") || (status == "REMOVED") != (inv == "REVOKED") {
		t.Fatalf("member %s with invitation %s after %+v", status, inv, rs)
	}
	if got := statuses(rs); got[http.StatusOK] != 1 {
		t.Fatalf("exactly one must succeed: %+v", rs)
	}
}
