package rbac_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/rbac"
)

// literalAllowed holds the files where a catalog key written as a string is
// the point: the constants themselves, and the tests that pin their values
// against the wire and the seeded rows so a changed constant fails.
var literalAllowed = map[string]bool{
	"internal/rbac/permissions.go":            true,
	"internal/rbac/catalog_pinned_test.go":    true,
	"internal/rbac/literals_test.go":          true,
	"internal/rbac/rbactest/rbactest_test.go": true,
	"internal/db/integration_test.go":         true,

	// The conformance suite is its own module and cannot import this
	// package; TestConformancePermKeysAreInCatalog keeps its list honest.
	conformancePerm: true,
}

const conformancePerm = "tests/conformance/internal/perm/perm.go"

// literalMarker on a literal's line, or the line above, exempts it: for a
// test that checks the JSON wire shape, or one that names a key on purpose.
const literalMarker = "rbac:literal"

// keyShaped matches a "<resource>:<verb>" token; boundaries are enforced by
// the token being matched whole.
var keyShaped = regexp.MustCompile(`[a-z][a-z0-9_]*:[a-z][a-z_]*`)

// keyPermission matches a key a comment names as a permission, e.g.
// "Requires the `nuget:delete` permission".
var keyPermission = regexp.MustCompile("([a-z][a-z0-9_]*:[a-z][a-z_]*)`? permission")

// TestNoCatalogKeyLiterals fails when a Go file outside the exemptions writes
// a catalog key as a string literal, instead of the rbac.Permission constant.
// A typed constant is a compile error when misspelt; a literal passed where a
// rbac.Permission is expected is not. It also checks that every key a comment
// names as a permission (swag @Description lines included, which cannot use
// constants) exists in the catalog.
func TestNoCatalogKeyLiterals(t *testing.T) {
	root := filepath.Join("..", "..")
	catalog := map[string]bool{}
	for _, e := range rbac.Catalog() {
		catalog[string(e.Key)] = true
	}

	for _, dir := range []string{"internal", "cmd", "tests"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if n := d.Name(); n == "node_modules" || n == "testdata" || n == "vendor" {
					return filepath.SkipDir
				}
				return nil
			}
			if filepath.Ext(path) != ".go" {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			checkFile(t, path, filepath.ToSlash(rel), catalog)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func checkFile(t *testing.T, path, rel string, catalog map[string]bool) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		t.Errorf("%s: %v", rel, err)
		return
	}

	marked := map[int]bool{}
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			line := fset.Position(c.Slash).Line
			if strings.Contains(c.Text, literalMarker) {
				marked[line], marked[line+1] = true, true
			}
			for _, m := range keyPermission.FindAllStringSubmatch(c.Text, -1) {
				if !catalog[m[1]] {
					t.Errorf("%s:%d: comment names %q as a permission, which is not in the catalog", rel, line, m[1])
				}
			}
		}
	}

	if literalAllowed[rel] {
		return
	}
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		val, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		line := fset.Position(lit.Pos()).Line
		if marked[line] {
			return true
		}
		for _, k := range keyShaped.FindAllString(val, -1) {
			if catalog[k] {
				t.Errorf("%s:%d: %q written as a string literal; use the rbac.Permission constant", rel, line, k)
			}
		}
		return true
	})
}

// TestConformancePermKeysAreInCatalog checks every key the conformance module
// spells for itself against the catalog.
func TestConformancePermKeysAreInCatalog(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "..", filepath.FromSlash(conformancePerm)), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	ast.Inspect(f, func(node ast.Node) bool {
		lit, ok := node.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		n++
		key, _ := strconv.Unquote(lit.Value)
		if _, ok := rbac.Lookup(key); !ok {
			t.Errorf("%s names %q, which is not in the catalog", conformancePerm, key)
		}
		return true
	})
	if n == 0 {
		t.Fatalf("%s holds no keys", conformancePerm)
	}
}
