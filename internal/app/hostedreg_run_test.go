package app

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
)

// hostedAddReceiver is the variable Run adds hosted ecosystems to.
const hostedAddReceiver = "hostedReg"

// TestEveryEcosystemIsAddedInRun is the build-time twin of verifyHosted: a
// forgotten add fails here, before anyone starts the server.
func TestEveryEcosystemIsAddedInRun(t *testing.T) {
	added, err := hostedAddsIn(readSource(t, "run.go"), readSource(t, "../registries/registries.go"))
	if err != nil {
		t.Fatal(err)
	}

	seen := map[string]bool{}
	for _, eco := range added {
		if seen[eco] {
			t.Errorf("ecosystem %q is added more than once", eco)
		}
		seen[eco] = true
	}
	for _, eco := range registries.Ecosystems {
		if !seen[eco] {
			t.Errorf("ecosystem %q is in registries.Ecosystems but run.go never adds it to %s", eco, hostedAddReceiver)
		}
	}
	for eco := range seen {
		if !slices.Contains(registries.Ecosystems, eco) {
			t.Errorf("run.go adds %q, which is not in registries.Ecosystems", eco)
		}
	}
}

func TestHostedAddsIn(t *testing.T) {
	consts := []byte(`package registries
const (
	NPM  = "npm"
	Helm = "helm"
	Odd  = other.Thing
)
`)
	tests := []struct {
		name    string
		run     string
		want    []string
		wantErr string // substring; empty: no error
	}{
		{"selectors resolve to their strings", `package app
func Run() { hostedReg.add(registries.NPM, a); hostedReg.add(registries.Helm, b) }`,
			[]string{"npm", "helm"}, ""},
		{"other receivers are ignored", `package app
func Run() { hostedReg.add(registries.NPM, a); other.add(registries.Helm, b) }`,
			[]string{"npm"}, ""},
		{"no add call at all is an error", `package app
func Run() {}`, nil, "no hostedReg.add calls"},
		{"a string literal is an error", `package app
func Run() { hostedReg.add("npm", a) }`, nil, `first argument must be a registries.<Const> selector, got "npm"`},
		{"a loop variable is an error", `package app
func Run() { for _, e := range es { hostedReg.add(e, a) } }`, nil, "first argument must be a registries.<Const> selector, got e"},
		{"another package's selector is an error", `package app
func Run() { hostedReg.add(ecosystem.NPM, a) }`, nil, "got ecosystem.NPM"},
		{"a call without arguments is an error", `package app
func Run() { hostedReg.add() }`, nil, "needs two arguments"},
		{"an unknown constant is an error", `package app
func Run() { hostedReg.add(registries.Nope, a) }`, nil, "registries.Nope is not a string constant"},
		{"a constant that is not a literal is an error", `package app
func Run() { hostedReg.add(registries.Odd, a) }`, nil, "registries.Odd is not a string constant"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := hostedAddsIn([]byte(tt.run), consts)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("adds = %v, want %v", got, tt.want)
			}
		})
	}
}

// hostedAddsIn returns the ecosystem string of every hostedReg.add call in
// runSrc, in source order. It resolves each registries.<Const> argument
// through the const declarations in constsSrc, and fails on any call it
// cannot resolve so a refactor cannot silently shrink what is checked.
func hostedAddsIn(runSrc, constsSrc []byte) ([]string, error) {
	values, err := registryStringConsts(constsSrc)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "run.go", runSrc, 0)
	if err != nil {
		return nil, err
	}

	var adds []string
	var walkErr error
	ast.Inspect(file, func(n ast.Node) bool {
		if walkErr != nil {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "add" || !isIdentNamed(sel.X, hostedAddReceiver) {
			return true
		}
		pos := fset.Position(call.Pos())
		if len(call.Args) != 2 {
			walkErr = fmt.Errorf("%s: %s.add needs two arguments, has %d", pos, hostedAddReceiver, len(call.Args))
			return false
		}
		arg, ok := call.Args[0].(*ast.SelectorExpr)
		if !ok || !isIdentNamed(arg.X, "registries") {
			walkErr = fmt.Errorf("%s: %s.add first argument must be a registries.<Const> selector, got %s",
				pos, hostedAddReceiver, types.ExprString(call.Args[0]))
			return false
		}
		eco, found := values[arg.Sel.Name]
		if !found {
			walkErr = fmt.Errorf("%s: registries.%s is not a string constant in the registries source", pos, arg.Sel.Name)
			return false
		}
		adds = append(adds, eco)
		return true
	})
	if walkErr != nil {
		return nil, walkErr
	}
	if len(adds) == 0 {
		return nil, fmt.Errorf("run.go has no %s.add calls: was the receiver renamed or the registration moved?", hostedAddReceiver)
	}
	return adds, nil
}

func isIdentNamed(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// registryStringConsts maps every constant declared with a string literal to
// its value.
func registryStringConsts(src []byte) (map[string]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), "registries.go", src, 0)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if i >= len(vs.Values) {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					return nil, err
				}
				out[name.Name] = s
			}
		}
	}
	return out, nil
}

func readSource(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
