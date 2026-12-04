package archtest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	iamInternal  = "github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/"
	realmsImport = iamInternal + "realms/"
)

// TestRealmIsolation enforces IAM's realm separation (Go ADR-0002 §2.1):
//
//   - internal/core/** is realm-agnostic: it imports no realm package;
//   - internal/realms/<realm>/** imports IAM's core and its own realm only,
//     never another realm's package;
//   - nothing else lives under iam/internal, so new code has to choose.
//
// Only IAM's root package wires realms together. Test files are checked too.
// A new realm (courier) is covered by being a directory under realms/.
func TestRealmIsolation(t *testing.T) {
	violations, realms, coreFiles := check(t, internalDir(t))
	for _, v := range violations {
		t.Error(v)
	}
	if coreFiles == 0 || len(realms) < 3 {
		t.Fatalf("checked %d core files and realms %v: the walk is wrong, the test would pass vacuously", coreFiles, realms)
	}
}

func internalDir(t *testing.T) string {
	t.Helper()
	_, here, _, _ := runtime.Caller(0)
	return filepath.Dir(filepath.Dir(here)) // iam/internal
}

// check returns every violation under dir (iam/internal), the realms found
// and how many core files were checked.
func check(t *testing.T, dir string) (violations, realms []string, coreFiles int) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		var owner string // "core" or the realm's name
		switch {
		case parts[0] == "archtest":
			return nil
		case parts[0] == "core":
			owner = "core"
			coreFiles++
		case parts[0] == "realms" && len(parts) > 2:
			owner = parts[1]
			if !slices.Contains(realms, owner) {
				realms = append(realms, owner)
			}
		default:
			violations = append(violations, rel+": IAM's internal code lives under core/ (realm-agnostic) or realms/<realm>/")
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if !strings.HasPrefix(p, realmsImport) {
				continue
			}
			target, _, _ := strings.Cut(strings.TrimPrefix(p, realmsImport), "/")
			switch {
			case owner == "core":
				violations = append(violations, rel+" imports "+p+": the core must not import a realm package")
			case target != owner:
				violations = append(violations, rel+" imports "+p+": realm "+owner+" must not import realm "+target)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(realms)
	return violations, realms, coreFiles
}
