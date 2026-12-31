package netguard_test

import (
	"bufio"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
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
	"internal/storage/gcs/gcs.go":                 "fixed vendor hosts (Google Cloud Storage and IAM); the tenant's bucket name is only a validated path segment",
	"cmd/popularnames/sources.go":                 "offline developer tool fetching fixed public download-count sources, not part of the server",
}

// enterpriseAllowlist is unguardedClientAllowed for the enterprise/ submodule,
// which keeps its own list. Absent on a plain clone.
const enterpriseAllowlist = "enterprise/outbound_clients.txt"

// readAllowlist parses lines of "<path>: <reason>"; blank lines and lines
// starting with # are skipped. Every path must be under prefix, so a list
// speaks only for its own tree.
func readAllowlist(r io.Reader, prefix string) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		file, reason, ok := strings.Cut(line, ":")
		reason = strings.TrimSpace(reason)
		if !ok || reason == "" {
			return nil, fmt.Errorf("%q has no reason", line)
		}
		if path.Clean(file) != file || !strings.HasPrefix(file, prefix) || file == prefix {
			return nil, fmt.Errorf("%q does not name a file under %s", file, prefix)
		}
		out[file] = reason
	}
	return out, sc.Err()
}

// outboundAllowlist is unguardedClientAllowed plus the enterprise list, when
// there is one.
func outboundAllowlist(t *testing.T, root string) map[string]string {
	t.Helper()
	allowed := maps.Clone(unguardedClientAllowed)
	f, err := os.Open(filepath.Join(root, filepath.FromSlash(enterpriseAllowlist)))
	if errors.Is(err, fs.ErrNotExist) {
		return allowed
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	extra, err := readAllowlist(f, "enterprise/")
	if err != nil {
		t.Fatalf("%s: %v", enterpriseAllowlist, err)
	}
	maps.Copy(allowed, extra)
	return allowed
}

func TestReadAllowlist(t *testing.T) {
	got, err := readAllowlist(strings.NewReader("# comment\n\nenterprise/a.go: fixed host: example\n"), "enterprise/")
	if err != nil || len(got) != 1 || got["enterprise/a.go"] != "fixed host: example" {
		t.Errorf("readAllowlist = %v, %v", got, err)
	}
	for _, bad := range []string{
		"enterprise/a.go",
		"enterprise/a.go:",
		"internal/a.go: not its tree",
		"enterprise/../internal/a.go: not its tree",
		"enterprise/: everything",
	} {
		if got, err := readAllowlist(strings.NewReader(bad), "enterprise/"); err == nil {
			t.Errorf("readAllowlist(%q) = %v, want an error", bad, got)
		}
	}
}

func allowedUnguarded(allowed map[string]string, rel string) bool {
	for k := range allowed {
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
	allowed := outboundAllowlist(t, root)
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
			if allowedUnguarded(allowed, rel) {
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
