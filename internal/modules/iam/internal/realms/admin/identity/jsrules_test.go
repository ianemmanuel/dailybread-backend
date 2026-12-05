package identity

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Expected values produced by Node (v22, the Express backend's runtime):
// parseInt(s, 10), parseInt(s), and Array.prototype.sort with localeCompare.

func TestParseIntMatchesNode(t *testing.T) {
	const fromNode = `[["1",1,1],["0",0,0],["-3",-3,-3],[" 7",7,7],["2abc",2,2],["abc",null,null],["",null,null],["1.9",1,1],["0x10",0,16],["0X1f",0,31],["1e3",1,1],["+4",4,4],["99999999999999999999",100000000000000000000,100000000000000000000],[" 5",5,5],["0x",0,null],["-0x10",0,-16],["9007199254740993",9007199254740992,9007199254740992]]`
	var cases [][3]any
	if err := json.Unmarshal([]byte(fromNode), &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		in := c[0].(string)
		for i, radix := range []int{10, 0} {
			got, _ := jsNumber(parseInt(in, radix)).MarshalJSON()
			want, _ := json.Marshal(c[1+i])
			if string(got) != string(want) {
				t.Errorf("parseInt(%q, %d) = %s, want %s", in, radix, got, want)
			}
		}
	}
	if b, _ := jsNumber(math.NaN()).MarshalJSON(); string(b) != "null" {
		t.Errorf("NaN = %s", b)
	}
}

func TestLocaleCompareMatchesNode(t *testing.T) {
	sorted := []string{"a b", "a_1", "a-b", "a1", "admin_users:profiles:read", "admin:users:x", "audit_logs:all:read",
		"merchant", "merchants", "merchants_x:a:b", "merchants:a_b:c", "merchants:a:c", "merchants:ab:c",
		"merchants:accounts:read", "settings:geography:read"}
	in := slices.Clone(sorted)
	slices.Reverse(in)
	slices.SortStableFunc(in, localeCompare)
	if !slices.Equal(in, sorted) {
		t.Errorf("got  %q\nwant %q", in, sorted)
	}
}

// TestCatalogFitsCollation: every permission key and module in the database
// is inside the alphabet localeCompare reproduces exactly.
func TestCatalogFitsCollation(t *testing.T) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(ctx, `SELECT "key", "module" FROM "AdminPermission"`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var k, m string
		if err := rows.Scan(&k, &m); err != nil {
			t.Fatal(err)
		}
		n++
		if !collatable(k) || !collatable(m) {
			t.Errorf("%q / %q is outside localeCompare's exact alphabet", k, m)
		}
	}
	if n == 0 { // CI's database is migrated, not seeded
		t.Skip("no permissions in the catalog (unseeded database)")
	}
}
