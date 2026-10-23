package policy

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// declaredGates reads the Gate* string constants out of policy.go, so a new
// gate added there cannot be forgotten in Gates.
func declaredGates(t *testing.T) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "policy.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if !strings.HasPrefix(name.Name, "Gate") || i >= len(vs.Values) {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok {
					continue
				}
				v, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, v)
			}
		}
	}
	return out
}

func TestGates_ListsEveryGateConstant(t *testing.T) {
	declared := declaredGates(t)
	if len(declared) == 0 {
		t.Fatal("found no Gate* constants in policy.go")
	}
	for _, g := range declared {
		if !slices.Contains(Gates, g) {
			t.Errorf("gate %q is declared but missing from Gates", g)
		}
	}
	for _, g := range Gates {
		if !slices.Contains(declared, g) {
			t.Errorf("Gates lists %q, which no Gate* constant declares", g)
		}
	}
}

func TestValidGate(t *testing.T) {
	for _, g := range Gates {
		if !ValidGate(g) {
			t.Errorf("ValidGate(%q) = false", g)
		}
	}
	for _, g := range []string{"", "Advisory", "advisory ", "listing", "nonsense", "scan"} {
		if ValidGate(g) {
			t.Errorf("ValidGate(%q) = true", g)
		}
	}
}
