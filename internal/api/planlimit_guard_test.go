package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// The guard below is a lint over syntax, not a type-level guarantee: an
// aliased store or a limit written under a new method name escapes it. It
// keeps the common ways of reintroducing a count-then-insert limit, or a
// hand-written quota_exceeded, from compiling into a handler unnoticed.

// unlimitedCalls are store methods that apply no plan limit and read or write
// the counts a limit applies to. Request code goes through the *WithinLimit
// methods, which count and write under one lock.
var unlimitedCalls = map[string]bool{
	"CreateTenant":       true,
	"RestoreTenant":      true,
	"CountTenantsForOrg": true,
	"CountMirrors":       true,
}

// registryReceivers name the registries store in the tree; Create and
// Restore are common method names, so they only count on these receivers.
var registryReceivers = map[string]bool{"Registries": true, "regs": true, "registries": true}

// unlimitedAllowed lists where an unlimited call is right, each with why.
var unlimitedAllowed = map[string]string{
	"internal/app/run.go":                   "first-start bootstrap creates the one default tenant, before any plan applies",
	"internal/api/tenant_counts.go":         "display counts, not an admission check",
	"internal/api/github_onboarding.go":     "display count for the organization picker",
	"internal/registries/seed.go":           "the default mirror set is created for every tenant, outside the mirror ceiling",
	"internal/ociregistry/pgtest/pgtest.go": "test helper that builds fixtures",
}

// quotaAllowed lists where CodeQuotaExceeded may be written, as a file or as
// file#function. Plan limits go through WriteLimitError; the rest are
// entitlement gates (a feature the license lacks), not counters.
var quotaAllowed = map[string]string{
	"internal/api/limits.go":                             "WriteLimitError, the one writer of plan limits",
	"internal/api/members.go#writeSeatLimit":             "seat limit text (the seat error carries members and invites separately)",
	"internal/api/registries.go#requireHostedLicenseFor": "license gate: hosted registries",
	"internal/helmhosted/upload.go":                      "license gate: hosted charts",
	"internal/npmhosted/write.go":                        "license gate: hosted npm",
}

// guardRoots are scanned for non-test Go files; enterprise is absent on a
// plain clone.
var guardRoots = []string{"internal", "enterprise/internal"}

type guardViolation struct {
	pos  token.Position
	what string
}

func TestPlanLimitsGoThroughTheSharedHelper(t *testing.T) {
	root := filepath.Join("..", "..")
	var violations []string
	scanned := 0
	for _, dir := range guardRoots {
		base := filepath.Join(root, dir)
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if n := d.Name(); n == "testdata" || n == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if isStoreImplementation(rel) {
				return nil
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Errorf("%s: %v", rel, err)
				return nil
			}
			scanned++
			for _, v := range guardFile(fset, f, rel) {
				violations = append(violations, v.pos.String()+": "+v.what)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if scanned < 100 {
		t.Fatalf("scanned %d files; the guard is not looking at the tree", scanned)
	}
	sort.Strings(violations)
	for _, v := range violations {
		t.Error(v)
	}
}

// isStoreImplementation reports the Postgres stores, which define the
// unlimited methods and call each other's internals.
func isStoreImplementation(rel string) bool {
	return strings.HasPrefix(rel, "internal/tenancy/postgres/") ||
		strings.HasPrefix(rel, "internal/registries/postgres/")
}

// guardFile returns the violations in one parsed file.
func guardFile(fset *token.FileSet, f *ast.File, rel string) []guardViolation {
	var out []guardViolation
	allowedUnlimited := unlimitedAllowed[rel] != ""

	var walk func(n ast.Node, fn string)
	walk = func(n ast.Node, fn string) {
		ast.Inspect(n, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if n.Body != nil {
					walk(n.Body, n.Name.Name)
				}
				return false
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok || allowedUnlimited {
					return true
				}
				name := sel.Sel.Name
				if unlimitedCalls[name] || (name == "Create" || name == "Restore") && registryReceivers[lastIdent(sel.X)] {
					out = append(out, guardViolation{fset.Position(n.Pos()), name + " applies no plan limit: use the *WithinLimit method, or add this file to unlimitedAllowed with a reason"})
				}
			case *ast.SelectorExpr:
				if n.Sel.Name == "CodeQuotaExceeded" && !quotaPermitted(rel, fn) {
					out = append(out, guardViolation{fset.Position(n.Pos()), "CodeQuotaExceeded written outside the limit helpers: map the store's *planlimit.Error with WriteLimitError"})
				}
			case *ast.Ident:
				if n.Name == "CodeQuotaExceeded" && strings.HasPrefix(rel, "internal/api/") && !quotaPermitted(rel, fn) && fn != "" {
					out = append(out, guardViolation{fset.Position(n.Pos()), "CodeQuotaExceeded written outside the limit helpers: map the store's *planlimit.Error with WriteLimitError"})
				}
			}
			return true
		})
	}
	walk(f, "")
	return out
}

func quotaPermitted(rel, fn string) bool {
	return quotaAllowed[rel] != "" || quotaAllowed[rel+"#"+fn] != ""
}

// lastIdent is the final identifier of a receiver expression: Registries
// for deps.Registries, regs for regs.
func lastIdent(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	}
	return ""
}

func TestPlanLimitGuardRecognisesViolations(t *testing.T) {
	const src = `package x

func handler(deps Deps) {
	deps.Tenancy.CreateTenant(nil, "", "", "")
	deps.Registries.Create(nil, r)
	regs.Restore(nil, "", "", now)
	n, _ := deps.Tenancy.CountTenantsForOrg(nil, "")
	WriteError(c, 403, CodeQuotaExceeded, "x")
	sessions.Create(nil)
	deps.Tenancy.CreateTenantWithinLimit(nil, "", "", "", 1)
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	got := guardFile(fset, f, "internal/api/x.go")
	if len(got) != 5 {
		t.Fatalf("violations = %d, want 5: %+v", len(got), got)
	}
	if allowed := guardFile(fset, f, "internal/app/run.go"); len(allowed) != 0 {
		t.Fatalf("an allowlisted file reported violations: %+v", allowed)
	}
}
