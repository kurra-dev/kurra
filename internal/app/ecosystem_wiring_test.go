package app

import (
	"reflect"
	"slices"
	"testing"

	"go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/registries"
)

// newTestHostedEnv is a hostedEnv with no database behind it. Every store is
// nil: the constructors and job registrations wireEcosystems makes only keep
// the pointers they are given.
func newTestHostedEnv() hostedEnv {
	return hostedEnv{
		Cfg:           &config.Config{},
		Gateway:       cache.New(nil),
		Registries:    fakeRegistries{},
		Entitlement:   entitlement.Static{},
		Jobs:          jobqueue.NewRegistry(),
		Meter:         noop.NewMeterProvider(),
		PublicBaseURL: "http://kurra.test",
		Ext:           &Extensions{},
		Governance:    hosted.NewDefault(nil, nil, nil),
	}
}

// depsFieldOf is the api.Deps field each ecosystem's handler is attached to.
var depsFieldOf = map[ecosystem.Ecosystem]string{
	registries.NPM:       "NpmHosted",
	registries.PyPI:      "PyPIHosted",
	registries.Maven:     "MavenHosted",
	registries.NuGet:     "NuGetHosted",
	registries.Go:        "GoModuleHosted",
	registries.Cargo:     "CargoHosted",
	registries.RubyGems:  "RubyGemsHosted",
	registries.Composer:  "ComposerHosted",
	registries.Terraform: "TerraformHosted",
	registries.Apt:       "AptHosted",
	registries.RPM:       "RPMHosted",
	registries.Apk:       "ApkHosted",
	registries.Docker:    "OCIHosted",
	registries.Helm:      "HelmHosted",
}

// Every ecosystem a registry can have is wired: a handler, a guardrail prober,
// both reservation lookups and one typed api.Deps field of its own.
func TestEveryEcosystemIsWired(t *testing.T) {
	wired, err := wireEcosystems(newTestHostedEnv())
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, w := range wired.Wirings {
		got = append(got, string(w.Eco))
	}
	slices.Sort(got)
	want := slices.Sorted(slices.Values(ecosystem.Names()))
	if !slices.Equal(got, want) {
		t.Fatalf("wired ecosystems = %v, want %v", got, want)
	}

	if err := verifyHosted(wired.Hosted, wired.Guardrail); err != nil {
		t.Errorf("verifyHosted: %v", err)
	}

	fieldsSeen := map[string]string{}
	for _, w := range wired.Wirings {
		if w.Handler == nil {
			t.Errorf("%s: nil handler", w.Eco)
		}
		if w.Handler != nil && !w.Handler.Governed() {
			t.Errorf("%s: handler built without governance", w.Eco)
		}
		if w.Prober == nil {
			t.Errorf("%s: nil prober", w.Eco)
		}
		if wired.Guardrail.Probers[w.Eco] != w.Prober {
			t.Errorf("%s: guardrail prober is not the wiring's", w.Eco)
		}
		if w.Attach == nil {
			t.Errorf("%s: nil Attach", w.Eco)
			continue
		}

		var d api.Deps
		w.Attach(&d)
		var set []string
		dv := reflect.ValueOf(d)
		for i := range dv.NumField() {
			if !dv.Field(i).IsZero() {
				set = append(set, dv.Type().Field(i).Name)
			}
		}
		if len(set) != 1 {
			t.Errorf("%s: Attach set %v, want exactly one Deps field", w.Eco, set)
			continue
		}
		if set[0] != depsFieldOf[w.Eco] {
			t.Errorf("%s: Attach set %s, want %s", w.Eco, set[0], depsFieldOf[w.Eco])
		}
		if other, dup := fieldsSeen[set[0]]; dup {
			t.Errorf("%s and %s attach the same Deps field %s", w.Eco, other, set[0])
		}
		fieldsSeen[set[0]] = string(w.Eco)
		if dv.FieldByName(set[0]).Interface() != any(w.Handler) {
			t.Errorf("%s: Deps.%s is not the wiring's handler", w.Eco, set[0])
		}

		if _, ok := wired.Hosted.purge[w.Eco]; !ok {
			t.Errorf("%s: not in the purge lookup", w.Eco)
		}
		if _, ok := wired.Hosted.names[w.Eco]; !ok {
			t.Errorf("%s: not in the hosted-name lookup", w.Eco)
		}
	}
	if len(fieldsSeen) != len(registries.Ecosystems) {
		t.Errorf("%d distinct Deps fields attached, want %d", len(fieldsSeen), len(registries.Ecosystems))
	}
}

// Wiring registers one River kind per reaper, plus Docker garbage collection.
// The kinds are stored in River's tables, so the list must not drift.
func TestWireEcosystemsRegistersTheHostedJobs(t *testing.T) {
	env := newTestHostedEnv()
	if _, err := wireEcosystems(env); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, k := range env.Jobs.Kinds() {
		kinds = append(kinds, k.Kind)
	}
	want := []string{
		"apk.pool_reaper", "apt.pool_reaper", "cargo.pending_reaper", "composer.pending_reaper",
		"go.pending_reaper", "maven.pending_reaper", "npm.pending_reaper", "nuget.pending_reaper",
		"oci.garbage_collection", "pypi.pending_reaper", "rpm.pending_reaper", "rubygems.pending_reaper",
		"terraform.pending_reaper",
	}
	if !slices.Equal(kinds, want) {
		t.Errorf("registered kinds = %v, want %v", kinds, want)
	}
	if got := len(env.Jobs.Periodic()); got != len(want) {
		t.Errorf("%d periodic jobs, want %d", got, len(want))
	}
}

// Routes are registered in the order the router has always used, which is not
// the order the handlers are wired in.
func TestWireEcosystemsRouteOrder(t *testing.T) {
	wired, err := wireEcosystems(newTestHostedEnv())
	if err != nil {
		t.Fatal(err)
	}
	var got []ecosystem.Ecosystem
	for _, r := range wired.Routes {
		got = append(got, r.Eco)
	}
	want := []ecosystem.Ecosystem{
		registries.Helm, registries.Maven, registries.PyPI, registries.Cargo, registries.NuGet,
		registries.RubyGems, registries.Go, registries.Terraform, registries.Docker, registries.Composer,
		registries.RPM, registries.Apt, registries.Apk,
	}
	if !slices.Equal(got, want) {
		t.Errorf("route order = %v, want %v", got, want)
	}
	if len(wired.RouteFuncs()) != 13 {
		t.Errorf("%d route funcs, want 13 (npm has none)", len(wired.RouteFuncs()))
	}
}
