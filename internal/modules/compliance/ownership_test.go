package compliance_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// complianceTables are the tables Compliance's SQL may name: its own, and the
// shared ones it adds rows of its own to (docs/table-ownership.md).
var complianceTables = []string{"MerchantDocument", "OutletDocument", "DocumentDecision", "DocumentTypeConfig", "DocumentRequirement", "ApplicationRequirementSet",
	"MerchantComplianceCase", "MerchantComplianceWaiver", "OutletInspection", "InspectionEvidence",
	"AuditLog", "AdminNotification", "MerchantNotification"}

// ownOnOutlet are Compliance's two statements on Merchant Management's Outlet,
// on its own two columns (subjects.sql), as a query and as sqlc generates it.
var ownOnOutlet = []string{
	`SELECT "clearanceStatus"::text FROM "Outlet" WHERE "id" = ?`,
	`UPDATE "Outlet" SET "clearanceStatus" = ?::"OutletClearanceStatus", "clearanceUpdatedAt" = ?, "updatedAt" = ? WHERE "id" = ?`,
}

// auditedAs are names of others' tables that Go code uses as words: the subject
// of an audit entry.
var auditedAs = []string{"Outlet", "OutletApplication", "MerchantApplication"}

var (
	sqlNoise  = regexp.MustCompile(`(?s)--[^\n]*|/\*.*?\*/|'(?:[^']|'')*'`)
	sqlParam  = regexp.MustCompile(`@\w+|\$\d+`)
	sqlSpace  = regexp.MustCompile(`\s+`)
	sqlQuoted = regexp.MustCompile(`"(\w+)"`)
)

// othersIn are the others' tables that SQL text names, wherever in it: after
// FROM, a comma, a schema or anything else. Every table is PascalCase, so SQL
// reaches one only by its quoted name. own counts Compliance's own statements on
// Outlet, which are passed over.
func othersIn(sql string, others []string) (found []string, own int) {
	sql = sqlSpace.ReplaceAllString(sqlParam.ReplaceAllString(sqlNoise.ReplaceAllString(sql, " "), "?"), " ")
	for _, s := range ownOnOutlet {
		own += strings.Count(sql, s)
		sql = strings.ReplaceAll(sql, s, "")
	}
	for _, m := range sqlQuoted.FindAllStringSubmatch(sql, -1) {
		if slices.Contains(others, m[1]) {
			found = append(found, m[1])
		}
	}
	return found, own
}

// othersInGo are the others' tables that a Go file's string literals name: in
// SQL, or as the bare name an identifier could be built from.
func othersInGo(t *testing.T, name string, src any, others []string) (found []string, own int) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		s, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Fatal(err)
		}
		in, n1 := othersIn(s, others)
		found, own = append(found, in...), own+n1
		if slices.Contains(others, s) && !slices.Contains(auditedAs, s) {
			found = append(found, s)
		}
		return true
	})
	return found, own
}

// othersTables is every table of the schema that is not Compliance's to name.
func othersTables(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("../../../db/schema/schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	var all, others []string
	for _, m := range regexp.MustCompile(`(?m)^CREATE TABLE "(\w+)"`).FindAllStringSubmatch(string(b), -1) {
		all = append(all, m[1])
		if !slices.Contains(complianceTables, m[1]) {
			others = append(others, m[1])
		}
	}
	if len(all) != strings.Count(string(b), "\nCREATE TABLE ") || len(all) < 100 {
		t.Fatalf("read %d tables: the schema is written differently now", len(all))
	}
	for _, own := range complianceTables {
		if !slices.Contains(all, own) {
			t.Errorf("%q is no table any more: take it off the list", own)
		}
	}
	return others
}

// TestComplianceReadsNobodyElsesTables: a merchant's, an outlet's, a country's
// or a city's facts, and what Finance keeps, come from the module that owns them
// (ports.Merchants, ports.Countries, ports.PayoutProofs), on the caller's
// transaction. The one exception is Compliance's own two columns on Outlet.
//
// It searches every .sql and non-test .go file under this module, its root and
// sqlc's output included, and the adapters internal/app gives it, for the quoted
// name of any table in db/schema/schema.sql that is not Compliance's. It is a
// search of the text, not a SQL parser. It does not see a name put together from
// pieces at run time, SQL inside a database function or view, SQL that another
// module runs for Compliance, or which rows and columns of its own and the
// shared tables a statement touches.
func TestComplianceReadsNobodyElsesTables(t *testing.T) {
	others := othersTables(t)
	seen := map[string]int{}
	own := map[string]int{}
	scan := func(path string) {
		b, err := os.ReadFile(path) //nolint:gosec // our own sources
		if err != nil {
			t.Fatal(err)
		}
		kind := filepath.Ext(path)
		var found []string
		var n int
		if kind == ".sql" {
			found, n = othersIn(string(b), others)
		} else {
			found, n = othersInGo(t, path, b, others)
		}
		seen[kind]++
		own[kind] += n
		for _, table := range found {
			t.Errorf("%s names %q: ask the module that owns it", path, table)
		}
	}
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && (strings.HasSuffix(p, ".sql") || strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go")) {
			scan(p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	scan("../../app/compliance.go")
	if seen[".sql"] < 6 || seen[".go"] < 20 {
		t.Errorf("scanned %v: this looks in the wrong place", seen)
	}
	if own[".sql"] != len(ownOnOutlet) || own[".go"] != len(ownOnOutlet) {
		t.Errorf("found %v of Compliance's own %d statements on Outlet: update this test with them", own, len(ownOnOutlet))
	}
	// Its queries are where this looks, and nowhere else.
	b, err := os.ReadFile("../../../sqlc.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), "queries: internal/modules/compliance/"); n != 1 {
		t.Errorf("sqlc.yaml has %d query directories in this module, want 1", n)
	}
}

// The guard itself, on what it must and must not catch.
func TestOwnershipGuardCatches(t *testing.T) {
	others := othersTables(t)
	for name, c := range map[string]struct {
		sql  string
		want []string
	}{
		"a read":              {`SELECT 1 FROM "PayoutAccountProof"`, []string{"PayoutAccountProof"}},
		"with its schema":     {`SELECT 1 FROM public."PayoutAccountProof" p`, []string{"PayoutAccountProof"}},
		"with a quoted one":   {`SELECT 1 FROM "public"."MerchantPayoutAccount"`, []string{"MerchantPayoutAccount"}},
		"after a comma":       {`SELECT 1 FROM "MerchantDocument" d, "CountryProviderAccount" a`, []string{"CountryProviderAccount"}},
		"a comma and schema":  {"SELECT 1 FROM \"MerchantDocument\" d,\n\tpublic.\"Currency\" c", []string{"Currency"}},
		"after a comment":     {"SELECT 1 FROM /* ours */ \"PaymentProvider\" -- \"City\"", []string{"PaymentProvider"}},
		"only, and a join":    {`SELECT 1 FROM ONLY "PaymentMethod" JOIN LATERAL (SELECT 1 FROM "Country") x ON true`, []string{"PaymentMethod", "Country"}},
		"a write":             {`UPDATE "Outlet" SET "clearanceStatus" = @status, "name" = @name WHERE "id" = @id`, []string{"Outlet"}},
		"another own column":  {`SELECT "clearanceStatus"::text, "name" FROM "Outlet" WHERE "id" = @id`, []string{"Outlet"}},
		"its own and shared":  {`SELECT "outletId" FROM "OutletDocument" JOIN "AuditLog" ON true`, nil},
		"a name in a comment": {`SELECT 1 -- FROM "City"`, nil},
		"a name as a value":   {`SELECT 1 FROM "AuditLog" WHERE "entityType" = 'City' OR "entityType" = '"City"'`, nil},
		"its own on Outlet":   {"SELECT \"clearanceStatus\"::text\r\nFROM \"Outlet\" WHERE \"id\" = $1", nil},
	} {
		if got, _ := othersIn(c.sql, others); !slices.Equal(got, c.want) {
			t.Errorf("%s: found %v, want %v", name, got, c.want)
		}
		if got, _ := othersInGo(t, "x.go", "package x\nconst q = "+strconv.Quote(c.sql), others); !slices.Equal(got, c.want) {
			t.Errorf("%s, in Go: found %v, want %v", name, got, c.want)
		}
	}
	for name, c := range map[string]struct {
		src  string
		want []string
	}{
		"a bare name":        {`var id = pgx.Identifier{"CountryFinancialConfig"}`, []string{"CountryFinancialConfig"}},
		"an audited subject": {`var of = "Outlet"`, nil},
		"in a comment":       {"// FROM \"City\"\nvar x = 1", nil},
	} {
		if got, _ := othersInGo(t, "x.go", "package x\n"+c.src, others); !slices.Equal(got, c.want) {
			t.Errorf("%s: found %v, want %v", name, got, c.want)
		}
	}
}
