package compliance

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Code that holds a transaction uses that transaction. Asking the pool for a
// second connection meanwhile is how as many transactions as there are
// connections wait on each other for ever, so nothing here does it: neither
// through the module's own store nor through IAM's directory.
func TestTransactionsTakeNoSecondConnection(t *testing.T) {
	forbidden := map[string]string{"AdminsHolding": "use AdminsHoldingIn", "AdminStandingFor": "ask before the transaction", "AdminNames": "ask after the transaction",
		"DB": "use tx.Tx", "Write": "it is already in one"}
	bodies := 0
	set := token.NewFileSet()
	err := filepath.WalkDir("internal", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(set, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			var typ *ast.FuncType
			var body *ast.BlockStmt
			switch f := n.(type) {
			case *ast.FuncDecl:
				typ, body = f.Type, f.Body
			case *ast.FuncLit:
				typ, body = f.Type, f.Body
			}
			if body == nil || !holdsTx(typ) {
				return true
			}
			bodies++
			ast.Inspect(body, func(n ast.Node) bool {
				s, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				why, bad := forbidden[s.Sel.Name]
				of, _ := s.X.(*ast.SelectorExpr)
				if s.Sel.Name == "Q" {
					why, bad = "use tx.Q", true
				}
				if bad && of != nil && (of.Sel.Name == "Store" || of.Sel.Name == "Admins") {
					t.Errorf("%s: %s.%s inside a transaction: %s", set.Position(s.Pos()), of.Sel.Name, s.Sel.Name, why)
				}
				return true
			})
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if bodies < 30 {
		t.Fatalf("only %d functions with a transaction found: this looks in the wrong place", bodies)
	}
}

// holdsTx reports whether a function is given a *store.Tx or a pgx.Tx.
func holdsTx(f *ast.FuncType) bool {
	for _, p := range f.Params.List {
		typ := p.Type
		if s, ok := typ.(*ast.StarExpr); ok {
			typ = s.X
		}
		if s, ok := typ.(*ast.SelectorExpr); ok && s.Sel.Name == "Tx" {
			return true
		}
	}
	return false
}
