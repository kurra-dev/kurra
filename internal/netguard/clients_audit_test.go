package netguard_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// unguardedClientAllowed names the non-test files that may build an HTTP
// client or dialer without the guarded constructors in internal/registry,
// each with the reason. A new outbound client lands here on purpose or the
// test fails. A key ending in "/" covers every file under that directory.
var unguardedClientAllowed = map[string]string{
	"internal/registry/transport.go": "the guarded constructors themselves",

	"internal/registry/apk/":       "nil-client fallback; the server always passes the guarded client",
	"internal/registry/apt/":       "nil-client fallback; the server always passes the guarded client",
	"internal/registry/cargo/":     "nil-client fallback; the server always passes the guarded client",
	"internal/registry/composer/":  "nil-client fallback; the server always passes the guarded client",
	"internal/registry/gomod/":     "nil-client fallback; the server always passes the guarded client",
	"internal/registry/helmrepo/":  "nil-client fallback; the server always passes the guarded client",
	"internal/registry/maven/":     "nil-client fallback; the server always passes the guarded client",
	"internal/registry/npm/":       "nil-client fallback; the server always passes the guarded client",
	"internal/registry/nuget/":     "nil-client fallback; the server always passes the guarded client",
	"internal/registry/oci/":       "nil-client fallback; the server always passes the guarded client",
	"internal/registry/pypi/":      "nil-client fallback; the server always passes the guarded client",
	"internal/registry/rpm/":       "nil-client fallback; the server always passes the guarded client",
	"internal/registry/rubygems/":  "nil-client fallback; the server always passes the guarded client",
	"internal/registry/terraform/": "nil-client fallback; the server always passes the guarded client",

	"internal/bucket/tester.go":                   "wraps the guarded transport with a probe-specific client",
	"internal/githubauth/githubauth.go":           "fixed vendor host (github.com), not tenant-influenced",
	"internal/telemetry/telemetry.go":             "operator-configured telemetry endpoint",
	"internal/storage/storagetest/conformance.go": "test support",
	"internal/storage/s3/transport.go":            "the S3 SDK's own clients, dialing through registry.DialControl, SafeDialContext and PrivateAwareDialContext",
	"internal/osvingest/client.go":                "fixed vendor host (OSV bucket)",

	"enterprise/internal/saas/checkout.go":                      "fixed vendor host (Stripe)",
	"enterprise/internal/wiring/licensecompliance.go":           "fixed vendor host (deps.dev)",
	"enterprise/internal/wiring/packagist_licensecompliance.go": "fixed vendor host (Packagist)",
	"enterprise/cmd/popularnames/sources.go":                    "operator tool with fixed public sources",
}

func allowedUnguarded(rel string) bool {
	for k := range unguardedClientAllowed {
		if rel == k || (strings.HasSuffix(k, "/") && strings.HasPrefix(rel, k)) {
			return true
		}
	}
	return false
}

// unguardedUse reports what, if anything, an AST node builds that bypasses
// the guarded outbound client.
func unguardedUse(n ast.Node, name func(ast.Expr) string) string {
	switch x := n.(type) {
	case *ast.SelectorExpr:
		switch pkg := name(x.X); {
		case pkg == "net/http" && (x.Sel.Name == "DefaultClient" || x.Sel.Name == "DefaultTransport"):
			return "http." + x.Sel.Name
		case pkg == "net/http" && (x.Sel.Name == "Get" || x.Sel.Name == "Post" || x.Sel.Name == "Head" || x.Sel.Name == "PostForm"):
			return "http." + x.Sel.Name
		case (pkg == "net" || pkg == "crypto/tls") && strings.HasPrefix(x.Sel.Name, "Dial"):
			return pkg + "." + x.Sel.Name
		}
	case *ast.CompositeLit:
		if sel, ok := x.Type.(*ast.SelectorExpr); ok {
			pkg := name(sel.X)
			switch {
			case pkg == "net/http" && (sel.Sel.Name == "Client" || sel.Sel.Name == "Transport"):
				return "http." + sel.Sel.Name + "{}"
			case pkg == "net" && sel.Sel.Name == "Dialer":
				return "net.Dialer{}"
			case pkg == "crypto/tls" && sel.Sel.Name == "Dialer":
				return "tls.Dialer{}"
			}
		}
	}
	return ""
}

// TestOutboundClientsAreGuarded fails when non-test code builds an HTTP
// client, transport or dialer outside the guarded constructors without an
// entry in unguardedClientAllowed, so a new tenant-reachable fetch path
// cannot skip the address guard unnoticed.
func TestOutboundClientsAreGuarded(t *testing.T) {
	root := filepath.Join("..", "..")
	var violations []string
	walked := 0

	for _, dir := range []string{"internal", "cmd", "enterprise/internal", "enterprise/cmd"} {
		base := filepath.Join(root, filepath.FromSlash(dir))
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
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
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if allowedUnguarded(rel) {
				return nil
			}
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if perr != nil {
				return perr
			}
			walked++
			imports := map[string]string{}
			for _, imp := range f.Imports {
				p, _ := strconv.Unquote(imp.Path.Value)
				local := filepath.Base(p)
				if imp.Name != nil {
					local = imp.Name.Name
				}
				imports[local] = p
			}
			name := func(e ast.Expr) string {
				if id, ok := e.(*ast.Ident); ok {
					return imports[id.Name]
				}
				return ""
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if what := unguardedUse(n, name); what != "" {
					violations = append(violations, rel+":"+strconv.Itoa(fset.Position(n.Pos()).Line)+" "+what)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	if walked == 0 {
		t.Fatal("no source files were inspected")
	}
	sort.Strings(violations)
	for _, v := range violations {
		t.Errorf("%s: outbound client outside the guarded constructors; use registry.NewUpstreamHTTPClient or add the file to unguardedClientAllowed with a reason", v)
	}
}

// TestGuardedConstructorsAreTheOnlyDialContextSetters pins that only the two
// constructors in internal/registry/transport.go install a DialContext on a
// transport, so a guarded-looking client cannot skip the address check.
func TestGuardedConstructorsAreTheOnlyDialContextSetters(t *testing.T) {
	root := filepath.Join("..", "..")
	var found []string
	for _, dir := range []string{"internal", "cmd", "enterprise/internal", "enterprise/cmd"} {
		base := filepath.Join(root, filepath.FromSlash(dir))
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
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
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if perr != nil {
				return perr
			}
			ast.Inspect(f, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.AssignStmt:
					for _, l := range x.Lhs {
						if sel, ok := l.(*ast.SelectorExpr); ok && sel.Sel.Name == "DialContext" {
							rel, _ := filepath.Rel(root, path)
							found = append(found, filepath.ToSlash(rel))
						}
					}
				case *ast.KeyValueExpr:
					if id, ok := x.Key.(*ast.Ident); ok && id.Name == "DialContext" {
						rel, _ := filepath.Rel(root, path)
						found = append(found, filepath.ToSlash(rel))
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range found {
		if !dialContextAllowed[rel] {
			t.Errorf("%s sets a DialContext; clients must come from registry.NewUpstreamHTTPClient or NewPrivateAwareHTTPClient", rel)
		}
	}
}

// dialContextAllowed holds the files that may install a DialContext: the
// guarded constructors, test support, and the storage transport, which
// installs the same guarded dialers on the S3 SDK's clients.
var dialContextAllowed = map[string]bool{
	"internal/registry/transport.go":              true,
	"internal/storage/storagetest/conformance.go": true,
	"internal/storage/s3/transport.go":            true,
}
