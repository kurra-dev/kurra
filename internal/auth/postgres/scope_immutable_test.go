package postgres_test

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
)

// scopeTableSQL matches SQL that changes a token's scope rows after minting.
var scopeTableSQL = regexp.MustCompile(`(?i)\b(update|delete\s+from|merge\s+into|truncate(\s+table)?)\s+(only\s+)?("?\w+"?\.)?"?api_token_(permissions|registries)\b`)

// scopeModels are the bun models of the scope rows.
var scopeModels = map[string]bool{"apiTokenPermission": true, "apiTokenRegistry": true}

// TestTokenScopeRowsAreWrittenOnlyAtMint fails when non-test Go code updates,
// deletes or merges into api_token_permissions or api_token_registries, in
// SQL text or through a bun builder. A token's scope is written once, when
// it is minted, which is why minting invalidates no cached verification and
// a single token's write invalidates that token alone. Deleting the token
// removes its scope rows by cascade.
func TestTokenScopeRowsAreWrittenOnlyAtMint(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	for _, dir := range []string{"internal", "cmd"} {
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
			if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			found, err := scopeWrites(path, nil)
			if err != nil {
				return err
			}
			for _, f := range found {
				t.Errorf("%s: changes a token's scope rows after minting", f)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// The audit catches both spellings of a scope write.
func TestTokenScopeAuditCatchesWrites(t *testing.T) {
	src := `package x
func f() {
	db.NewDelete().
		Model((*apiTokenPermission)(nil)).
		Where("token_id = ?", id).Exec(ctx)
	db.NewUpdate().Table("api_token_registries").Set("registry_id = ?", r).Exec(ctx)
	db.NewRaw("UPDATE \"api_token_permissions\" SET permission_key = ?", k).Exec(ctx)
	db.NewInsert().Model(&[]apiTokenPermission{}).Exec(ctx)
	db.NewUpdate().Model((*apiToken)(nil)).Set("revoked_at = now()").Exec(ctx)
}`
	found, err := scopeWrites("x.go", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 3 {
		t.Fatalf("found %v, want the delete, the update and the raw update", found)
	}
}

// scopeWrites returns where the Go file at path (or src, when set) changes
// a token's scope rows.
func scopeWrites(path string, src any) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var found []string
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BasicLit:
			if n.Kind != token.STRING {
				return true
			}
			if s, err := strconv.Unquote(n.Value); err == nil && scopeTableSQL.MatchString(s) {
				found = append(found, fset.Position(n.Pos()).String())
			}
		case *ast.CallExpr:
			if builderWritesScope(n) {
				found = append(found, fset.Position(n.Pos()).String())
				return false
			}
		}
		return true
	})
	return found, nil
}

// builderWritesScope reports whether call is a chain of method calls started
// by NewUpdate, NewDelete or NewMerge that names a scope model or table.
func builderWritesScope(call *ast.CallExpr) bool {
	writes, names := false, false
	for expr := ast.Expr(call); ; {
		c, ok := expr.(*ast.CallExpr)
		if !ok {
			break
		}
		sel, ok := c.Fun.(*ast.SelectorExpr)
		if !ok {
			break
		}
		switch sel.Sel.Name {
		case "NewUpdate", "NewDelete", "NewMerge":
			writes = true
		}
		for _, arg := range c.Args {
			ast.Inspect(arg, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.Ident:
					names = names || scopeModels[n.Name]
				case *ast.BasicLit:
					names = names || strings.Contains(n.Value, "api_token_permissions") || strings.Contains(n.Value, "api_token_registries")
				}
				return true
			})
		}
		expr = sel.X
	}
	return writes && names
}
