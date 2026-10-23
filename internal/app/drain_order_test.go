package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// signalContextName is the context cancelled on SIGINT/SIGTERM.
const signalContextName = "ctx"

// drainStarters returns, for every select clause receiving from
// <signalContextName>.Done() inside func run, whether its first statement is
// ready.beginDrain(). src is passed to parser.ParseFile (nil reads run.go).
func drainStarters(t *testing.T, src any) []bool {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "run.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []bool
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != "run" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			cc, ok := n.(*ast.CommClause)
			if !ok || !receivesDone(cc.Comm) {
				return true
			}
			out = append(out, len(cc.Body) > 0 && isCall(cc.Body[0], "ready", "beginDrain"))
			return true
		})
	}
	return out
}

func receivesDone(comm ast.Stmt) bool {
	es, ok := comm.(*ast.ExprStmt)
	if !ok {
		return false
	}
	u, ok := es.X.(*ast.UnaryExpr)
	if !ok || u.Op != token.ARROW {
		return false
	}
	call, ok := u.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Done" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == signalContextName
}

func isCall(s ast.Stmt, recv, method string) bool {
	es, ok := s.(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := es.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == recv
}

func TestDrainStartersDetectsOrder(t *testing.T) {
	good := `package app
func run() { select { case <-ctx.Done(): ready.beginDrain(); stop(); server.Shutdown(c) } }`
	late := `package app
func run() { select { case <-ctx.Done(): stop(); ready.beginDrain() } }`
	none := `package app
func run() { select { case <-other.Done(): stop() } }`
	elsewhere := `package app
func Run() { select { case <-ctx.Done(): stop() } }`
	if got := drainStarters(t, good); len(got) != 1 || !got[0] {
		t.Fatalf("good: %v", got)
	}
	if got := drainStarters(t, late); len(got) != 1 || got[0] {
		t.Fatalf("late: %v", got)
	}
	if got := drainStarters(t, none); len(got) != 0 {
		t.Fatalf("none: %v", got)
	}
	if got := drainStarters(t, elsewhere); len(got) != 0 {
		t.Fatalf("elsewhere: %v", got)
	}
}

// The shutdown branch of the select in run must flip readiness before it
// does anything else, so a load balancer sees 503 before a listener stops.
func TestShutdownBranchDrainsFirst(t *testing.T) {
	got := drainStarters(t, nil)
	if len(got) == 0 {
		t.Fatalf("no select clause in run receives from %s.Done() in run.go; update signalContextName", signalContextName)
	}
	for i, first := range got {
		if !first {
			t.Errorf("clause %d receiving %s.Done() does not start with ready.beginDrain()", i, signalContextName)
		}
	}
}
