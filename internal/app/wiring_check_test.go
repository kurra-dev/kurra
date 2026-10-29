package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/wirecheck"
)

// requiredDepsFields returns the names of the api.Deps fields tagged required,
// in declaration order.
func requiredDepsFields() []string {
	var names []string
	typ := reflect.TypeFor[api.Deps]()
	for i := range typ.NumField() {
		if f := typ.Field(i); f.Tag.Get(wirecheck.Tag) == wirecheck.Required {
			names = append(names, f.Name)
		}
	}
	return names
}

// nonNil returns a non-nil value of typ, for every kind but an interface: some
// interfaces in api.Deps have unexported methods, which only a real
// implementation can satisfy.
func nonNil(typ reflect.Type) (reflect.Value, bool) {
	switch typ.Kind() {
	case reflect.Pointer:
		return reflect.New(typ.Elem()), true
	case reflect.Map:
		return reflect.MakeMap(typ), true
	case reflect.Chan:
		return reflect.MakeChan(typ, 0), true
	case reflect.Func:
		return reflect.MakeFunc(typ, func([]reflect.Value) []reflect.Value {
			out := make([]reflect.Value, typ.NumOut())
			for i := range out {
				out[i] = reflect.Zero(typ.Out(i))
			}
			return out
		}), true
	}
	return reflect.Value{}, false
}

// reported returns the field names an error from verifyDeps lists.
func reported(t *testing.T, err error) []string {
	t.Helper()
	if err == nil {
		t.Fatal("verification passed")
	}
	_, list, ok := strings.Cut(err.Error(), "not wired: ")
	if !ok {
		t.Fatalf("error %q does not list fields", err)
	}
	return strings.Split(list, ", ")
}

func TestVerifyDeps_AnEmptyDepsNamesEveryRequiredField(t *testing.T) {
	got := reported(t, verifyDeps(api.Deps{}))
	if want := requiredDepsFields(); !slices.Equal(got, want) {
		t.Errorf("reported %v, want %v", got, want)
	}
}

// Setting a field that can be set here removes exactly that field from the
// error, so the tag, wirecheck and the message agree for every such field.
func TestVerifyDeps_ASetFieldIsNotReported(t *testing.T) {
	tried := 0
	for _, name := range requiredDepsFields() {
		var deps api.Deps
		field := reflect.ValueOf(&deps).Elem().FieldByName(name)
		v, ok := nonNil(field.Type())
		if !ok {
			continue
		}
		tried++
		field.Set(v)
		got := reported(t, verifyDeps(deps))
		want := slices.DeleteFunc(requiredDepsFields(), func(n string) bool { return n == name })
		if !slices.Equal(got, want) {
			t.Errorf("with only %s set, reported %v, want %v", name, got, want)
		}
	}
	if tried == 0 {
		t.Fatal("no required field could be set")
	}
}

// editionDerived lists the required api.Deps fields whose value in Run comes
// from the edition (ed, ext or rl) rather than from a store Run builds itself.
// A required field is only safe if every edition supplies a non-nil value for
// it, so the set is checked in: it fails when a field joins it and when one
// leaves it. The first four are the edition's own nil-ness; the rest are
// non-nil whatever the edition returns, and appear only because an edition
// value is an argument to the call that builds them.
var editionDerived = map[string]string{
	"Entitlement":          "ed.Entitlement(): every edition returns a checker (entitlement.Static{}, a licence checker, or the SaaS checker), never nil",
	"Sessions":             "wraps rl.SessionStore: the wrapper is never nil, and every edition's rate-limit backends set a session store",
	"RateLimitTokens":      "rl.TenantTokens: every edition's rate-limit backends build a token bucket",
	"RateLimitConcurrency": "rl.TenantConcurrency: every edition's rate-limit backends build a concurrency limiter",
	"Gateway":              "cache.New(..., rl.UpstreamOption, ...): a *Gateway whatever the option is",
	"SettingsInvalidator":  "invalidation.NewHub(rl.InvalidationBus, ...): a *Hub whatever the bus is",
	"RegistryContent":      "gateway.TenantStorage: a method value of the gateway above, never nil",

	"RegistryUpstreamInvalidator": "invalidation.NewHub(rl.InvalidationBus, ...): a *Hub whatever the bus is",
}

// TestRequiredDepsAreAssignedByRun reads run.go, not the running program, so it
// is a lexical check and not a proof. It fails when:
//   - a required field is not assigned in the api.Deps literal, or is nil;
//   - a Deps field is assigned after the literal, where this check cannot see
//     it;
//   - the set of required fields whose value comes from the edition differs
//     from editionDerived.
//
// A value comes from the edition when its expression is a selector or call
// rooted at ed, ext or rl, or is a local (or a selector on one) defined by such
// an expression or by a call with one among its arguments. It does not look
// inside composite literals, nested calls or other locals, which keeps an
// edition value that is only an argument from marking every field built from
// it.
func TestRequiredDepsAreAssignedByRun(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "run.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var body *ast.BlockStmt
	for _, d := range file.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "run" {
			body = fn.Body
		}
	}
	if body == nil {
		t.Fatal("run.go has no func run")
	}

	defs := map[string][]ast.Expr{}
	var literals []*ast.CompositeLit
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if n.Tok != token.DEFINE && n.Tok != token.ASSIGN {
				break
			}
			for i, lhs := range n.Lhs {
				id, ok := lhs.(*ast.Ident)
				if !ok || id.Name == "_" {
					continue
				}
				rhs := n.Rhs[0]
				if len(n.Rhs) == len(n.Lhs) {
					rhs = n.Rhs[i]
				}
				defs[id.Name] = append(defs[id.Name], rhs)
			}
			for _, lhs := range n.Lhs {
				if sel, ok := lhs.(*ast.SelectorExpr); ok && identName(sel.X) == "deps" {
					t.Errorf("run.go:%d assigns deps.%s after the literal; set it in the literal so this check sees it",
						fset.Position(n.Pos()).Line, sel.Sel.Name)
				}
			}
		case *ast.CompositeLit:
			if sel, ok := n.Type.(*ast.SelectorExpr); ok && identName(sel.X) == "api" && sel.Sel.Name == "Deps" {
				literals = append(literals, n)
			}
		}
		return true
	})
	if len(literals) != 1 {
		t.Fatalf("Run builds %d api.Deps literals, want exactly 1", len(literals))
	}

	assigned := map[string]ast.Expr{}
	for _, el := range literals[0].Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			t.Fatalf("run.go:%d: the api.Deps literal has an element that is not Field: value", fset.Position(el.Pos()).Line)
		}
		assigned[identName(kv.Key)] = kv.Value
	}

	got := map[string]bool{}
	for _, name := range requiredDepsFields() {
		v, ok := assigned[name]
		switch {
		case !ok:
			t.Errorf("required field %s is not assigned in the api.Deps literal in Run", name)
		case identName(v) == "nil":
			t.Errorf("required field %s is assigned nil in Run", name)
		case fromEdition(v, defs):
			got[name] = true
		}
	}

	for _, name := range slices.Sorted(maps.Keys(got)) {
		if _, ok := editionDerived[name]; !ok {
			t.Errorf("required field %s now takes its value from the edition: confirm every edition sets it, then add it to editionDerived", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(editionDerived)) {
		if !got[name] {
			t.Errorf("editionDerived lists %s but Run no longer takes it from the edition (or it is no longer required): remove it", name)
		}
	}
}

// fromEdition reports whether v's own value, as opposed to something it is
// built from, comes from the edition.
func fromEdition(v ast.Expr, defs map[string][]ast.Expr) bool {
	if editionRooted(v) {
		return true
	}
	switch v.(type) {
	case *ast.Ident, *ast.SelectorExpr:
	default:
		return false
	}
	root := rootIdent(v)
	if root == nil || isEditionName(root.Name) {
		return false
	}
	for _, d := range defs[root.Name] {
		if editionRooted(d) {
			return true
		}
		if call, ok := d.(*ast.CallExpr); ok {
			for _, arg := range call.Args {
				if editionRooted(arg) {
					return true
				}
			}
		}
	}
	return false
}

// editionRooted reports whether e is a selector or call whose leftmost
// identifier is ed, ext or rl.
func editionRooted(e ast.Expr) bool {
	switch e.(type) {
	case *ast.SelectorExpr, *ast.CallExpr:
		root := rootIdent(e)
		return root != nil && isEditionName(root.Name)
	}
	return false
}

func isEditionName(name string) bool { return name == "ed" || name == "ext" || name == "rl" }

// rootIdent returns the leftmost identifier of a chain of selectors, calls,
// index expressions, parentheses and dereferences.
func rootIdent(e ast.Expr) *ast.Ident {
	for {
		switch x := e.(type) {
		case *ast.Ident:
			return x
		case *ast.SelectorExpr:
			e = x.X
		case *ast.CallExpr:
			e = x.Fun
		case *ast.IndexExpr:
			e = x.X
		case *ast.ParenExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		default:
			return nil
		}
	}
}

func identName(e ast.Expr) string {
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// The checker must flag what it claims to. These shapes stand in for run.go
// lines so a refactor of the rule cannot quietly stop it flagging anything.
func TestFromEdition_Shapes(t *testing.T) {
	parse := func(src string) ast.Expr {
		e, err := parser.ParseExpr(src)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	defs := map[string][]ast.Expr{
		"viaCall":    {parse("ed.Entitlement(ctx, cfg)")},
		"viaArg":     {parse("wrap(rl.SessionStore, tp)")},
		"nestedArg":  {parse("wrap(opts{Field: ext.X}, tp)")},
		"plain":      {parse("pg.New(database)")},
		"reassigned": {parse("pg.New(database)"), parse("append(x, ext.More...)")},
	}
	tests := []struct {
		expr string
		want bool
	}{
		{"rl.TenantTokens", true},
		{"ext.Provenance", true},
		{"ed.Name()", true},
		{"viaCall", true},
		{"viaArg", true},
		{"reassigned", true},
		{"viaArg.Field", true},
		{"nestedArg", false},
		{"plain", false},
		{"plain.Method", false},
		{"pg.New(rl.Thing)", false},
		{"&T{F: ext.X}", false},
		{"cfg.Addr", false},
		{"ed", false},
	}
	for _, tc := range tests {
		if got := fromEdition(parse(tc.expr), defs); got != tc.want {
			t.Errorf("fromEdition(%s) = %v, want %v", tc.expr, got, tc.want)
		}
	}
}
