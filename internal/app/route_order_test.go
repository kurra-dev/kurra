package app

import (
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/registries"
)

var update = flag.Bool("update", false, "rewrite testdata/ecosystem_routes.golden")

// minRouteCount is the number of admin routes the hosted ecosystems register.
// The golden file may only grow past it.
const minRouteCount = 76

// fakeRegistries is a non-nil registries.Store. The ecosystems' RegisterRoutes
// only capture it in handler closures, so no method is ever called.
type fakeRegistries struct{ registries.Store }

// namedRoute is one ecosystem's admin-route function.
type namedRoute struct {
	Eco  string
	Func RouteFunc
}

// recordRoutes registers every route function on one engine, in order, as the
// router does, and returns "# eco" headers each followed by the routes that
// function added, sorted.
func recordRoutes(t *testing.T, routes []namedRoute) (text string, total int) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	admin := engine.Group("/api/v1")
	deps := api.Deps{Registries: fakeRegistries{}}

	seen := map[string]bool{}
	var b strings.Builder
	for _, r := range routes {
		r.Func(engine, admin, deps)
		var added []string
		for _, ri := range engine.Routes() {
			key := ri.Method + " " + ri.Path
			if !seen[key] {
				seen[key] = true
				added = append(added, key)
			}
		}
		slices.Sort(added)
		fmt.Fprintf(&b, "# %s\n", r.Eco)
		for _, k := range added {
			b.WriteString(k + "\n")
		}
		total += len(added)
	}
	return b.String(), total
}

// TestEcosystemRouteOrder pins which admin routes the hosted ecosystems add
// and the order their route functions run in, against a golden file.
func TestEcosystemRouteOrder(t *testing.T) {
	got, total := recordRoutes(t, ecosystemRoutesUnderTest(t))
	if total < minRouteCount {
		t.Fatalf("registered %d routes, fewer than the %d recorded before", total, minRouteCount)
	}
	const golden = "testdata/ecosystem_routes.golden"
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s: %d routes", golden, total)
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run with -update to create it): %v", err)
	}
	if got != string(want) {
		t.Errorf("admin routes or their order changed.\n--- want\n%s\n--- got\n%s", want, got)
	}
}

// ecosystemRoutesUnderTest is what wireEcosystems hands run, in order.
func ecosystemRoutesUnderTest(t *testing.T) []namedRoute {
	t.Helper()
	wired, err := wireEcosystems(newTestHostedEnv())
	if err != nil {
		t.Fatal(err)
	}
	routes := make([]namedRoute, len(wired.Routes))
	for i, r := range wired.Routes {
		routes[i] = namedRoute{Eco: string(r.Eco), Func: r.Func}
	}
	return routes
}
