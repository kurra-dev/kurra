package app

import (
	"context"
	"fmt"
	"net/http"

	"github.com/uptrace/bun"
	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/api"
	apkpackagepg "github.com/kurra-dev/kurra/internal/apkpackage/postgres"
	aptpackagepg "github.com/kurra-dev/kurra/internal/aptpackage/postgres"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/cache"
	cargopackagepg "github.com/kurra-dev/kurra/internal/cargopackage/postgres"
	"github.com/kurra-dev/kurra/internal/catalog"
	composerpackagepg "github.com/kurra-dev/kurra/internal/composerpackage/postgres"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/entitlement"
	gomodpackagepg "github.com/kurra-dev/kurra/internal/gomodpackage/postgres"
	helmhostedpg "github.com/kurra-dev/kurra/internal/helmhosted/postgres"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	mavenpackagepg "github.com/kurra-dev/kurra/internal/mavenpackage/postgres"
	npmpackagepg "github.com/kurra-dev/kurra/internal/npmpackage/postgres"
	nugetpackagepg "github.com/kurra-dev/kurra/internal/nugetpackage/postgres"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	ociregistrypg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
	pypipackagepg "github.com/kurra-dev/kurra/internal/pypipackage/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	rpmpackagepg "github.com/kurra-dev/kurra/internal/rpmpackage/postgres"
	rubygemspackagepg "github.com/kurra-dev/kurra/internal/rubygemspackage/postgres"
	terraformpackagepg "github.com/kurra-dev/kurra/internal/terraformpackage/postgres"
	"github.com/kurra-dev/kurra/internal/usage"
)

// hostedStores are the Postgres stores the hosted ecosystems share with the
// registry purge hooks.
type hostedStores struct {
	NPM                *npmpackagepg.Store
	PyPI               *pypipackagepg.Store
	Cargo              *cargopackagepg.Store
	RubyGems           *rubygemspackagepg.Store
	Go                 *gomodpackagepg.Store
	Composer           *composerpackagepg.Store
	NuGet              *nugetpackagepg.Store
	Maven              *mavenpackagepg.Store
	RPM                *rpmpackagepg.Store
	Apt                *aptpackagepg.Store
	Apk                *apkpackagepg.Store
	TerraformModules   *terraformpackagepg.Store
	TerraformProviders *terraformpackagepg.ProviderStore
	OCIMeta            *ociregistrypg.Store
	HelmCharts         *helmhostedpg.Store
}

func newHostedStores(database *bun.DB) hostedStores {
	return hostedStores{
		NPM:                npmpackagepg.New(database),
		PyPI:               pypipackagepg.New(database),
		Cargo:              cargopackagepg.New(database),
		RubyGems:           rubygemspackagepg.New(database),
		Go:                 gomodpackagepg.New(database),
		Composer:           composerpackagepg.New(database),
		NuGet:              nugetpackagepg.New(database),
		Maven:              mavenpackagepg.New(database),
		RPM:                rpmpackagepg.New(database),
		Apt:                aptpackagepg.New(database),
		Apk:                apkpackagepg.New(database),
		TerraformModules:   terraformpackagepg.New(database),
		TerraformProviders: terraformpackagepg.NewProviders(database),
		OCIMeta:            ociregistrypg.New(database),
		HelmCharts:         helmhostedpg.New(database),
	}
}

// hostedEnv is what the hosted ecosystems are wired from: the components run
// has built by the time it reaches them. wireEcosystems works on a copy.
type hostedEnv struct {
	Cfg            *config.Config
	Database       *bun.DB
	Gateway        *cache.Gateway
	Registries     registries.Store
	Catalog        catalog.PrefixChecker
	Usage          usage.Store
	Entitlement    entitlement.Checker
	Audit          *audit.Logger
	Reservations   reservations.Store
	EverHosted     reservations.EverHostedStore
	MirrorDenier   *reservations.Denier
	UpstreamClient *http.Client
	Jobs           *jobqueue.Registry
	Meter          metric.MeterProvider
	PublicBaseURL  string
	Ext            *Extensions
	Stores         hostedStores
	// Governance is the one governance every hosted handler audits, meters
	// and asks through.
	Governance hosted.Governance

	// Set by wireEcosystems and read by the wireX functions.
	guardrail  *reservations.Guardrail
	helmPurged func(context.Context, registries.Registry, []ociregistry.RepoManifest)
}

// governance is the hosted governance every ecosystem publishes through.
func (e *hostedEnv) governance() hosted.Governance {
	return e.Governance
}

// hostedWiring is one ecosystem as wireEcosystems collects it.
type hostedWiring struct {
	Eco     ecosystem.Ecosystem
	Handler hostedHandler
	// Prober is the shadow guardrail's prober for the ecosystem.
	Prober reservations.Prober
	// Routes adds the ecosystem's admin routes; nil when it has none.
	Routes RouteFunc
	// Attach sets the ecosystem's typed field on api.Deps.
	Attach func(*api.Deps)
}

// ecosystemRoute is one ecosystem's admin routes, named for the tests.
type ecosystemRoute struct {
	Eco  ecosystem.Ecosystem
	Func RouteFunc
}

// wiredEcosystems is what run takes from wireEcosystems.
type wiredEcosystems struct {
	Wirings         []hostedWiring
	Hosted          *hostedRegistry
	Guardrail       *reservations.Guardrail
	ShadowOverrides reservations.OverrideStore
	Routes          []ecosystemRoute
}

// HostedDeps returns an api.Deps with only the typed hosted handlers set.
func (w wiredEcosystems) HostedDeps() api.Deps {
	var d api.Deps
	for _, hw := range w.Wirings {
		hw.Attach(&d)
	}
	return d
}

// RouteFuncs returns the ecosystems' route functions in registration order.
func (w wiredEcosystems) RouteFuncs() []RouteFunc {
	fns := make([]RouteFunc, len(w.Routes))
	for i, r := range w.Routes {
		fns[i] = r.Func
	}
	return fns
}

// routeOrder is the order the ecosystems' admin routes are registered in. It
// is not the order they are wired in, and registering routes in another order
// can make gin panic on a conflict, so it is spelled out.
var routeOrder = []ecosystem.Ecosystem{
	registries.Helm, registries.Maven, registries.PyPI, registries.Cargo, registries.NuGet,
	registries.RubyGems, registries.Go, registries.Terraform, registries.Docker, registries.Composer,
	registries.RPM, registries.Apt, registries.Apk,
}

// wireEcosystems builds the handler of every hosted ecosystem and registers its
// background jobs on env.Jobs, then checks that no ecosystem was left out of
// the reservation lookups or the shadow guardrail.
func wireEcosystems(env hostedEnv) (wiredEcosystems, error) {
	e := &env
	overrides := reservationspg.NewOverrides(e.Database)
	e.guardrail = &reservations.Guardrail{Overrides: overrides, EverHosted: e.EverHosted}

	// The handlers are built in this order.
	wirings := []hostedWiring{
		wireNPM(e),
		wireMaven(e),
		wireNuGet(e),
		wireCargo(e),
		wirePyPI(e),
		wireGoModule(e),
		wireTerraform(e),
		wireOCI(e),
		wireHelm(e),
		wireComposer(e),
		wireRPM(e),
		wireApt(e),
		wireApk(e),
		wireRubyGems(e),
	}
	if e.helmPurged == nil {
		return wiredEcosystems{}, fmt.Errorf("hosted wiring: the helm handler did not provide its purge hook")
	}
	// Housekeeping of hosted Docker registries: upload sessions, retention
	// purges, untagged cleanup and blob collection. No entitlement check.
	newOCIGarbageCollectionExtension(e.Jobs, e.Stores.OCIMeta, e.Stores.OCIMeta, e.Gateway.TenantStorage, e.Audit, e.helmPurged,
		e.Cfg.OCIGCInterval, e.Meter)

	// Each ecosystem with hosted content registers how it answers "is every
	// version of this name purged" and "does this name exist in another hosted
	// registry", and the shadow guardrail gets its prober. The guardrail asks
	// the tenant's mirrors' upstreams whether a name is already public before
	// it is published or reserved.
	hostedReg := newHostedRegistry()
	e.guardrail.Probers = make(map[ecosystem.Ecosystem]reservations.Prober, len(wirings))
	byEco := make(map[ecosystem.Ecosystem]hostedWiring, len(wirings))
	for _, w := range wirings {
		hostedReg.add(w.Eco, w.Handler)
		e.guardrail.Probers[w.Eco] = w.Prober
		byEco[w.Eco] = w
	}
	// A hosted ecosystem left out of the lookups or the guardrail would be
	// silently skipped by both; refuse to serve instead.
	if err := verifyHosted(hostedReg, e.guardrail); err != nil {
		return wiredEcosystems{}, err
	}

	routes := make([]ecosystemRoute, 0, len(routeOrder))
	for _, eco := range routeOrder {
		w, ok := byEco[eco]
		if !ok || w.Routes == nil {
			return wiredEcosystems{}, fmt.Errorf("hosted wiring: %s has no admin routes but routeOrder lists it", eco)
		}
		routes = append(routes, ecosystemRoute{Eco: eco, Func: w.Routes})
		delete(byEco, eco)
	}
	for eco, w := range byEco {
		if w.Routes != nil {
			return wiredEcosystems{}, fmt.Errorf("hosted wiring: %s has admin routes but routeOrder omits it", eco)
		}
	}
	return wiredEcosystems{
		Wirings: wirings, Hosted: hostedReg, Guardrail: e.guardrail, ShadowOverrides: overrides, Routes: routes,
	}, nil
}
