package core_test

// The port of RuntimeDependenciesTest (api/packages/core/tests/Features/RuntimeDependenciesTest.php):
// the PHP test runs scripts/check-runtime-deps.php, a guard that walks the
// runtime sources and fails when one reaches outside the allowed set — the
// framework, the standard library and the app packages the core may depend
// on — while test sources stay free. The Go port is an import-boundary test:
// every non-test source file under api-go/core imports only the framework
// (go.laravel.com), the standard library, app/compat, app/tenancy,
// app/passport, app/permissions, app/contracts, app/models and core's own
// subpackages (port/packages/core/deviations.md).

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// isStandardImportPath reports whether importPath looks like a standard
// library path: its first segment carries no dot. It is the logic
// go/build.IsStandardImportPath carried before Go 1.27 moved it into the
// cmd/go internal packages, where a test cannot reach it.
func isStandardImportPath(importPath string) bool {
	i := strings.Index(importPath, "/")
	if i < 0 {
		i = len(importPath)
	}

	return !strings.Contains(importPath[:i], ".")
}

// allowedImport reports whether importPath sits inside the set the runtime
// code may reach. The app/ check comes before isStandardImportPath: a
// dotless first segment ("app") reads as standard to it, so app/tests would
// slip through without the earlier check. The bare go.laravel.com import
// (the root package) is allowed the way its subpackages are.
func allowedImport(importPath string) bool {
	if importPath == "app" || strings.HasPrefix(importPath, "app/") {
		switch importPath {
		case "app/compat", "app/tenancy", "app/passport", "app/permissions", "app/contracts", "app/models":
			return true
		}

		// Core's own subpackages are the package itself.
		return strings.HasPrefix(importPath, "app/core/")
	}

	if importPath == "go.laravel.com" || strings.HasPrefix(importPath, "go.laravel.com/") {
		return true
	}

	return isStandardImportPath(importPath)
}

// importViolation is one import the boundary flags: the file, the line of
// the import and the path.
type importViolation struct {
	File string
	Line int
	Path string
}

// scanImports walks dir and returns one violation per import a non-test
// source file carries that the boundary does not allow, the Go counterpart
// of the PHP guard's findings. Test files are free: they may reach any
// package the test app wires.
func scanImports(dir string) ([]importViolation, error) {
	var violations []importViolation

	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if entry.IsDir() {
			if entry.Name() == "testdata" || entry.Name() == "vendor" {
				return fs.SkipDir
			}
			return nil
		}

		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		fset := token.NewFileSet()
		file, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if parseErr != nil {
			violations = append(violations, importViolation{File: path, Path: "parse error: " + parseErr.Error()})
			return nil
		}

		for _, spec := range file.Imports {
			importPath := strings.Trim(spec.Path.Value, `"`)
			if !allowedImport(importPath) {
				violations = append(violations, importViolation{
					File: path,
					Line: fset.Position(spec.Path.Pos()).Line,
					Path: importPath,
				})
			}
		}

		return nil
	})

	return violations, err
}

// TestRuntimeCodeImportsStayWithinTheAllowedSet ports
// RuntimeDependenciesTest::testTheGuardPassesOnTheRepository: the runtime
// sources of the core package carry no import the boundary does not allow.
func TestRuntimeCodeImportsStayWithinTheAllowedSet(t *testing.T) {
	violations, err := scanImports(".")
	if err != nil {
		t.Fatalf("scanning the core sources: %v", err)
	}

	for _, violation := range violations {
		t.Errorf("%s:%d imports %s, outside the allowed set", violation.File, violation.Line, violation.Path)
	}
}

// TestTheBoundaryFlagsDisallowedImports ports
// RuntimeDependenciesTest::testTheGuardFailsOnABadFile: the PHP guard fails
// on a runtime source that reaches outside the allowed set and leaves the
// allowed lines alone; the Go boundary flags the same on a source file that
// imports a package outside it, and the classifier answers the same for the
// paths the guard's allow-list names.
func TestTheBoundaryFlagsDisallowedImports(t *testing.T) {
	dir := t.TempDir()

	// The offending imports sit on lines 4 and 5; the allowed one on line 6
	// must stay unflagged, the way the PHP guard leaves its clean line alone.
	bad := "package core\n" +
		"\n" +
		"import (\n" +
		"\t\"app/tests\"\n" +
		"\t\"app/bootstrap\"\n" +
		"\t\"context\"\n" +
		")\n"

	if err := os.WriteFile(filepath.Join(dir, "Bad.go"), []byte(bad), 0o644); err != nil {
		t.Fatalf("writing the bad file: %v", err)
	}

	violations, err := scanImports(dir)
	if err != nil {
		t.Fatalf("scanning the tree: %v", err)
	}

	want := map[string]bool{
		"Bad.go:4:app/tests":     true,
		"Bad.go:5:app/bootstrap": true,
	}

	for _, violation := range violations {
		key := fmt.Sprintf("%s:%d:%s", filepath.Base(violation.File), violation.Line, violation.Path)
		if !want[key] {
			t.Errorf("unexpected violation %s", key)
		}
		delete(want, key)
	}

	for key := range want {
		t.Errorf("the boundary missed the violation %s", key)
	}

	// The classifier answers the paths the guard's allow-list names.
	allowed := []string{
		"go.laravel.com",
		"go.laravel.com/web",
		"go.laravel.com/db/postgres",
		"context",
		"net/http",
		"log/slog",
		"app/compat",
		"app/tenancy",
		"app/passport",
		"app/permissions",
		"app/contracts",
		"app/models",
		"app/core/migrations",
	}

	for _, importPath := range allowed {
		if !allowedImport(importPath) {
			t.Errorf("allowedImport(%q) = false, want true", importPath)
		}
	}

	denied := []string{
		"app/tests",
		"app/bootstrap",
		"app/tenancy/tenancytest",
		"app/example",
		"github.com/google/uuid",
		"gorm.io/gorm",
	}

	for _, importPath := range denied {
		if allowedImport(importPath) {
			t.Errorf("allowedImport(%q) = true, want false", importPath)
		}
	}
}