package engine

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/tests/conformance/internal/redact"
	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

// fakeT records failures instead of failing the real test.
type fakeT struct {
	errs   []string
	failed bool
}

func (f *fakeT) Helper()             {}
func (f *fakeT) Logf(string, ...any) {}
func (f *fakeT) Errorf(s string, a ...any) {
	f.errs = append(f.errs, fmt.Sprintf(s, a...))
	f.failed = true
}
func (f *fakeT) FailNow() { panic(failNow{}) }

// expectFail runs fn and returns the failure text, or fails the test if fn
// passed.
func expectFail(t *testing.T, fn func(ft *fakeT)) string {
	t.Helper()
	ft := &fakeT{}
	func() {
		defer func() {
			if p := recover(); p != nil {
				if _, ok := p.(failNow); !ok {
					panic(p)
				}
			}
		}()
		fn(ft)
	}()
	if !ft.failed {
		t.Fatal("assertion unexpectedly passed")
	}
	return strings.Join(ft.errs, "\n")
}

func expectPass(t *testing.T, fn func(ft *fakeT)) {
	t.Helper()
	ft := &fakeT{}
	func() {
		defer func() {
			if p := recover(); p != nil {
				t.Fatalf("assertion failed: %v %v", p, ft.errs)
			}
		}()
		fn(ft)
	}()
	if ft.failed {
		t.Fatalf("assertion failed: %v", ft.errs)
	}
}

func run(exit int, proxy, upstream []trace.Event) *Run {
	return &Run{
		Op:       OpInstall,
		Ref:      Ref{Spec: "conf-simple@1.0.0"},
		Exec:     ExecResult{Argv: []string{"npm", "install"}, ExitCode: exit, Stderr: "boom"},
		Observed: Observed{Proxy: proxy, Upstream: upstream},
	}
}

func TestExitCodeAssertions(t *testing.T) {
	ok, bad := run(0, nil, nil), run(1, nil, nil)
	expectPass(t, func(ft *fakeT) { RequireSuccess(ft, ok); RequireFailure(ft, bad); RequireExitCode(ft, bad, 1) })
	msg := expectFail(t, func(ft *fakeT) { RequireSuccess(ft, bad) })
	for _, want := range []string{"Expected:", "client exits 0", "Actual:", "exit code 1", "npm install", "boom"} {
		if !strings.Contains(msg, want) {
			t.Errorf("diagnostic lacks %q:\n%s", want, msg)
		}
	}
	expectFail(t, func(ft *fakeT) { RequireFailure(ft, ok) })
	expectFail(t, func(ft *fakeT) { RequireExitCode(ft, bad, 2) })
}

func TestCacheAssertionsExplainTheMismatch(t *testing.T) {
	r := run(0, []trace.Event{{Method: "GET", Path: "/foo", Status: 200, Cache: "MISS"}}, nil)
	expectPass(t, func(ft *fakeT) { RequireCacheMiss(ft, r, trace.GET("/foo")) })
	msg := expectFail(t, func(ft *fakeT) { RequireCacheHit(ft, r, trace.GET("/foo")) })
	for _, want := range []string{"GET /foo cache=HIT", "GET /foo -> 200 cache=MISS"} {
		if !strings.Contains(msg, want) {
			t.Errorf("diagnostic lacks %q:\n%s", want, msg)
		}
	}
	msg = expectFail(t, func(ft *fakeT) { RequireCacheHit(ft, r, trace.GET("/bar")) })
	if !strings.Contains(msg, "no proxy request for that path") {
		t.Errorf("missing-path diagnostic:\n%s", msg)
	}
}

func TestRequestPresenceCountAndOrder(t *testing.T) {
	proxy := []trace.Event{{Method: "GET", Path: "/a"}, {Method: "GET", Path: "/b"}, {Method: "GET", Path: "/b"}}
	up := []trace.Event{{Method: "GET", Path: "/a"}}
	r := run(0, proxy, up)
	expectPass(t, func(ft *fakeT) {
		RequireProxyRequest(ft, r, trace.GET("/a"))
		RequireNoProxyRequest(ft, r, trace.GET("/c"))
		RequireRequestCount(ft, r, trace.GET("/b"), 2)
		RequireUpstreamRequest(ft, r, trace.GET("/a"))
		RequireNoUpstreamRequest(ft, r, trace.GET("/b"))
		RequireUpstreamCount(ft, r, trace.GET("/a"), 1)
		RequireRequestOrder(ft, r, trace.GET("/a"), trace.GET("/b"))
	})
	expectFail(t, func(ft *fakeT) { RequireProxyRequest(ft, r, trace.GET("/c")) })
	expectFail(t, func(ft *fakeT) { RequireNoProxyRequest(ft, r, trace.GET("/a")) })
	expectFail(t, func(ft *fakeT) { RequireRequestCount(ft, r, trace.GET("/b"), 1) })
	expectFail(t, func(ft *fakeT) { RequireNoUpstreamRequest(ft, r) })
	msg := expectFail(t, func(ft *fakeT) { RequireRequestOrder(ft, r, trace.GET("/b"), trace.GET("/a")) })
	if !strings.Contains(msg, "step 2") {
		t.Errorf("order diagnostic:\n%s", msg)
	}
}

func TestDiagnosticsRedactNothingTheyShouldKeepButSecretsAreMaskedByRunner(t *testing.T) {
	redact.Reset()
	redact.Register("kurra_secret_token")
	rec := &recorder{}
	rec.Errorf("token %s leaked", "kurra_secret_token")
	if strings.Contains(strings.Join(rec.errs, ""), "kurra_secret_token") {
		t.Fatal("recorder stored a registered secret")
	}
	rec.Logf("also %s", "kurra_secret_token")
	if strings.Contains(strings.Join(rec.logs, ""), "kurra_secret_token") {
		t.Fatal("recorder logged a registered secret")
	}
	if !rec.failed {
		t.Fatal("Errorf must mark the recorder failed")
	}
}

func TestRecorderFailNowPanicsWithSentinel(t *testing.T) {
	defer func() {
		if _, ok := recover().(failNow); !ok {
			t.Fatal("FailNow must panic with failNow")
		}
	}()
	(&recorder{}).FailNow()
}

type stubAdapter struct {
	name string
	caps map[Capability]bool
	cl   []ClientSpec
}

func (s stubAdapter) Name() string                      { return s.name }
func (s stubAdapter) Clients() []ClientSpec             { return s.cl }
func (stubAdapter) Mirror() (string, string)            { return "x", "x:pull" }
func (stubAdapter) Prefix(slug string) string           { return "/x/" + slug }
func (stubAdapter) FixtureMode() string                 { return "x" }
func (stubAdapter) DirectHosts() []string               { return nil }
func (s stubAdapter) Supports(c Capability) bool        { return s.caps[c] }
func (stubAdapter) Fixture(Fixture, string) (Ref, bool) { return Ref{}, false }
func (stubAdapter) Setup(ClientEnv) ClientSetup         { return ClientSetup{} }
func (stubAdapter) Command(Op, Ref) Command             { return Command{} }
func (stubAdapter) DirectCommand(Op, Ref) Command       { return Command{} }
func (stubAdapter) Probe(Ref) Command                   { return Command{} }
func (stubAdapter) Version() Command                    { return Command{} }
func (stubAdapter) ProjectFiles() []string              { return nil }

func TestMatrixFilterAndSkips(t *testing.T) {
	a := stubAdapter{name: "npm", caps: map[Capability]bool{CapAuth: true}, cl: []ClientSpec{
		{Ecosystem: "npm", Client: "npm", Version: "10"},
		{Ecosystem: "npm", Client: "npm", Version: "11"},
		{Ecosystem: "npm", Client: "pnpm", Version: "10"},
	}}
	b := stubAdapter{name: "go", cl: []ClientSpec{{Ecosystem: "go", Client: "go", Version: "1.25"}}}
	scs := []*Scenario{
		{Name: "install", Category: "install"},
		{Name: "auth", Category: "auth", Needs: []Capability{CapAuth}},
		{Name: "scoped", Category: "install", Needs: []Capability{CapScoped}},
	}

	all := Matrix([]Adapter{a, b}, scs, Filter{})
	if len(all) != (3+1)*3 {
		t.Fatalf("full matrix = %d cells, want 12", len(all))
	}
	if all[0].ID() != "npm/npm@10/install" || all[1].ID() != "npm/npm@10/auth" {
		t.Fatalf("cell order: %s, %s", all[0].ID(), all[1].ID())
	}

	got := Matrix([]Adapter{a, b}, scs, Filter{Ecosystems: []string{"npm"}, Versions: []string{"11"}})
	if len(got) != 3 {
		t.Fatalf("npm 11 = %d cells, want 3", len(got))
	}
	got = Matrix([]Adapter{a, b}, scs, Filter{Clients: []string{"pnpm"}, Scenarios: []string{"install", "auth"}})
	if len(got) != 2 {
		t.Fatalf("pnpm install+auth = %d cells, want 2", len(got))
	}
	got = Matrix([]Adapter{a, b}, scs, Filter{Categories: []string{"auth"}, Ecosystems: []string{"npm", "go"}})
	if len(got) != 4 {
		t.Fatalf("auth category = %d cells, want 4", len(got))
	}

	for _, c := range all {
		switch {
		case c.Scenario.Name == "scoped" && c.Skip == "":
			t.Errorf("%s should be skipped: client lacks scoped", c.ID())
		case c.Scenario.Name == "auth" && c.Client.Ecosystem == "npm" && c.Skip != "":
			t.Errorf("%s should run: %s", c.ID(), c.Skip)
		case c.Scenario.Name == "auth" && c.Client.Ecosystem == "go" && c.Skip == "":
			t.Errorf("%s should be skipped: go has no auth capability", c.ID())
		}
	}
	if !strings.Contains(all[2].Skip, "scoped") {
		t.Errorf("skip reason = %q", all[2].Skip)
	}
}

func TestClientSpecID(t *testing.T) {
	if got := (ClientSpec{Client: "npm", Version: "11"}).ID(); got != "npm/11" {
		t.Fatalf("ID = %q", got)
	}
}

func TestRunDescribeShowsEvidence(t *testing.T) {
	r := run(1, []trace.Event{{Method: "GET", Path: "/p", Status: 503}}, nil)
	r.Canary = []trace.Event{{Method: "GET", Host: "registry.npmjs.org", Path: "/lodash"}}
	d := r.Describe()
	for _, want := range []string{"exit code: 1", "GET /p -> 503", "DIRECT (canary) requests", "registry.npmjs.org/lodash", "(none)"} {
		if !strings.Contains(d, want) {
			t.Errorf("Describe lacks %q:\n%s", want, d)
		}
	}
}
