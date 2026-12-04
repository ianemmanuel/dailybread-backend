package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// TestModuleRootIsContractOnly enforces Go ADR-0001 rule 1: a module's root
// package (internal/modules/<name>/*.go) holds only its public contract and
// its wiring. Implementation lives under the module's internal/ tree, so a
// root file may not:
//
//   - import pgx, platform/database or any sqlc package (SQL is internal), or
//   - declare an HTTP handler, i.e. a function taking http.ResponseWriter
//     (handlers are internal; the root declares routes and their policies).
//
// Importing the module's own internal packages to wire them is allowed.
// Test files are exempt: they exercise the module through its contract.
func TestModuleRootIsContractOnly(t *testing.T) {
	_, here, _, _ := runtime.Caller(0)
	modules := filepath.Join(filepath.Dir(here), "..", "modules")
	files, err := filepath.Glob(filepath.Join(modules, "*", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no module root files under %s (%v)", modules, err)
	}
	forbidden := func(path string) bool {
		return strings.HasPrefix(path, "github.com/jackc/pgx") ||
			path == "github.com/ianemmanuel/dailybread-backend/internal/platform/database" ||
			strings.HasSuffix(path, "/sqlc")
	}
	checked := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(token.NewFileSet(), f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		rel, _ := filepath.Rel(modules, f)
		httpName := ""
		for _, imp := range file.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if forbidden(path) {
				t.Errorf("%s imports %s: SQL belongs under the module's internal/ (Go ADR-0001 rule 1)", rel, path)
			}
			if path == "net/http" {
				httpName = "http"
				if imp.Name != nil {
					httpName = imp.Name.Name
				}
			}
		}
		if httpName == "" {
			continue
		}
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			for _, p := range fn.Type.Params.List {
				if sel, ok := p.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "ResponseWriter" {
					if x, ok := sel.X.(*ast.Ident); ok && x.Name == httpName {
						t.Errorf("%s declares HTTP handler %s: handlers belong under the module's internal/ (Go ADR-0001 rule 1)", rel, fn.Name.Name)
					}
				}
			}
		}
	}
	if checked < 5 {
		t.Fatalf("checked only %d root files: the glob is wrong", checked)
	}
}
