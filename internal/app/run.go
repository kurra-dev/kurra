// Package app is the kurra server: Run builds every store, the gateway and
// the routes, and serves them. An Edition decides which optional features
// are wired in. See the architecture doc.
//
// Everything below is swag's general API info — `make openapi-gen` turns it
// into docs/openapi/swagger.{json,yaml}, which both /docs and the Redocly
// build (see redocly.yaml) render. Order is load-bearing: an apikey
// security-definition block swallows every annotation after it until the
// next security definition, so it goes last and the tag metadata comes
// before it. Prose in this block is load-bearing too — swag reads any line
// that starts with an annotation, so don't begin one with an "at" keyword.
//
// The overview lives in docs/openapi/api.md rather than in description
// lines here: it's the reference's leading sidebar sections (how to
// authenticate, the response and error conventions), far too long to carry
// in a doc comment. The description.markdown annotation loads it, which is
// why openapi-gen passes --markdownFiles docs/openapi. HTTP Basic is
// documented there too, because swag drops a description on a basic
// security definition and the stray lines silently overwrite the API
// description instead — exactly what used to happen here.
//
// @title						kurra API
// @version					1.0
// @description.markdown
// @BasePath					/
//
// Sidebar order: x-tagGroups groups the tags, and Redoc hides any tag that
// isn't in a group — a new @Tags value needs a line here too.
//
// @tag.name					auth
// @tag.description			Browser sign-in and sign-out. Establishes the `kurra_session` cookie the web console authenticates with; scripted callers use a token instead.
// @tag.name					oauth
// @tag.description			The rest of the GitHub OAuth journey: onboarding a brand-new user, and choosing (or creating) the organization a sign-in resolves to.
// @tag.name					health
// @tag.description			Unauthenticated liveness and readiness probes. The only endpoints safe to point a load balancer or uptime check at.
// @tag.name					me
// @tag.description			The signed-in caller's own account: identity, personal API tokens, active sessions, recent activity, and starting a new organization.
// @tag.name					organizations
// @tag.description			Organization CRUD, member listing, settings, entitlements, and the org-wide activity feed.
// @tag.name					tenants
// @tag.description			Tenant CRUD, settings, usage, and switching a session between tenants.
// @tag.name					users
// @tag.description			Tenant users, GitHub invites, and forcing a user's sessions to end.
// @tag.name					tokens
// @tag.description			Tenant-scoped API token issuance and revocation.
// @tag.name					service-principals
// @tag.description			Tenant-owned machine identities whose tokens belong to no person, bounded by a registry-only role.
// @tag.name					upstreams
// @tag.description			Upstream mirror and APT upstream configuration.
// @tag.name					credentials
// @tag.description			Upstream credentials used to authenticate kurra's outbound fetches.
// @tag.name					storage
// @tag.description			A tenant's S3-compatible bucket, and the deployment's default blob store.
// @tag.name					artifacts
// @tag.description			Searching, inspecting and downloading cached packages, plus OCI image/manifest metadata.
// @tag.name					security
// @tag.description			Cached packages with known vulnerability advisories.
// @tag.name					audit
// @tag.description			Durable, tamper-evident audit trails for a tenant or an organization.
// @tag.name					permissions
// @tag.description			The static permission catalog roles are built from.
// @tag.name					sso
// @tag.description			SSO connections used for organization sign-in.
// @tag.name					custom-roles
// @tag.description			Tenant-defined roles carrying a custom permission bundle.
// @tag.name					memberships
// @tag.description			Org-level membership management, independent of any one tenant.
// @tag.name					governance
// @tag.description			Denylisting, isolating, or explicitly allowing specific cached artifacts.
// @tag.name					provenance
// @tag.description			Build-provenance bundle submission and verification history.
// @tag.name					license-policy
// @tag.description			The SPDX license allow/deny policy enforced on a tenant's cached packages.
// @tag.name					advisory-verdicts
// @tag.description			Automatic block verdicts for packages with known advisories.
// @tag.name					sbom
// @tag.description			Generated SBOM status, download and retry.
// @tag.name					network-allowlist
// @tag.description			Org-scoped allowlist permitting upstreams that resolve to private/internal networks.
// @tag.name					access-control
// @tag.description			Per-upstream IP allowlists and token scoping.
// @tag.name					billing
// @tag.description			Plans, checkout, and an organization's active subscription.
// @tag.name					publish
// @tag.description			Self-hosted publish endpoints for ecosystems that need one: Go modules, Maven, PyPI and Terraform.
// @tag.name					audit-export
// @tag.description			Bulk export of audit-trail and activity-feed data.
// @tag.name					enterprise
// @tag.description			Control-plane operations that exist only in the enterprise build and need a license entitling the feature. Most also carry a more specific tag above; this one just marks that a license and the enterprise build are required. Not mounted at all on an OSS deployment.
// @tag.name					npm
// @tag.description			npm registry protocol: packument reads plus publish, unpublish and dist-tag writes. Point `npm` at it with an `.npmrc` `_authToken`.
// @tag.name					pypi
// @tag.description			PyPI protocol: PEP 503 simple index, file downloads, and the legacy upload endpoint `twine` posts to. `pip` authenticates with HTTP Basic.
// @tag.name					maven
// @tag.description			Maven 2 repository layout under `/maven/{slug}/`: `GET` and `HEAD` to resolve from a mirror of Maven Central or a hosted registry, `PUT` to deploy to a hosted registry. Path shaped `group/artifact/version/file`, HTTP Basic from `settings.xml`.
// @tag.name					nuget
// @tag.description			NuGet V3 under `/nuget/{slug}/`: service index, flat container, registration, search and autocomplete, served by a mirror of nuget.org or a hosted registry, plus `nuget push`, unlist and relist on hosted registries.
// @tag.name					go
// @tag.description			Go module proxy protocol (GOPROXY): version list, `.info`, `.mod` and `.zip` under one module path.
// @tag.name					cargo
// @tag.description			Cargo registry protocol: sparse index and downloads, publish, yank and unyank, and crate owner management.
// @tag.name					apt
// @tag.description			Debian/Ubuntu APT archive layout: `InRelease`, `Packages` indexes and `.deb` downloads, either proxied from a mirror registry's upstream or served from a hosted registry, which holds the `.deb` files a tenant uploaded and the indexes and Release files generated from them (signed by the tenant, never by kurra).
// @tag.name					apk
// @tag.description			Alpine Linux apk repository layout: `APKINDEX.tar.gz` and `.apk` downloads under `{branch}/{repository}/{architecture}/`, proxied from a mirror registry's upstream or served from a hosted registry.
// @tag.name					composer
// @tag.description			Composer/Packagist protocol: `packages.json`, the v2 `p2/{vendor}/{package}.json` provider index, and dist downloads (often third-party, e.g. GitHub) proxied from a mirror registry's upstream or served from a hosted registry.
// @tag.name					rpm
// @tag.description			yum/dnf repository layout: `repodata/repomd.xml` and its indexed files, plus `.rpm` downloads, proxied from a mirror registry's upstream or served from a hosted registry.
// @tag.name					rubygems
// @tag.description			RubyGems compact-index protocol under `/rubygems/{slug}/`: `versions`, `names`, per-gem `info/{name}` and `.gem` downloads, served by a mirror of rubygems.org or a hosted registry, plus `gem push`, yank and un-yank on hosted registries.
// @tag.name					helm-classic
// @tag.description			The classic chart repository of a hosted Helm registry under `/helm/{slug}/`: `index.yaml`, chart and provenance downloads, and the ChartMuseum-style upload and delete. `helm push` and `helm pull oci://` use the OCI routes on the registry's hostname instead.
// @tag.name					oci-distribution-spec
// @tag.description			OCI Distribution Spec: hosted and mirror Docker and Helm registries, served on their registry hostname (`<slug>.<registry base domain>`), plus pull-through Helm mirrors on per-tenant hostnames. Never on kurra's own host.
// @tag.name					terraform
// @tag.description			Terraform registry protocol: service discovery, module and provider version listings and downloads, and the login OAuth flow `terraform login` drives. Registries are addressed by hostname, `<slug>.<registry base domain>`: the registry protocol routes are served on that host, and only the login endpoints stay on the API host.
// @x-tagGroups				[{"name":"Sign-in and status","tags":["auth","oauth","health"]},{"name":"Kurra API","tags":["me","organizations","tenants","users","tokens","service-principals","upstreams","credentials","storage","artifacts","security","audit","permissions"]},{"name":"Kurra Enterprise API","tags":["sso","custom-roles","memberships","governance","provenance","license-policy","advisory-verdicts","sbom","network-allowlist","access-control","billing","publish","audit-export"]},{"name":"Package ecosystem endpoints","tags":["npm","pypi","maven","nuget","go","cargo","apt","apk","composer","rpm","rubygems","helm-classic","oci-distribution-spec","terraform"]}]
//
// @securityDefinitions.basic	BasicAuth
//
// @securityDefinitions.apikey	BearerAuth
// @in							header
// @name						Authorization
// @description				`Bearer <token>`, kurra's own API token, minted via the admin API.
package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/metric"

	"github.com/uptrace/bun/extra/bunotel"

	"riverqueue.com/riverui"

	"github.com/kurra-dev/kurra/internal/advisory"
	advisorypg "github.com/kurra-dev/kurra/internal/advisory/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/apkhosted"
	"github.com/kurra-dev/kurra/internal/apkpackage"
	apkpackagepg "github.com/kurra-dev/kurra/internal/apkpackage/postgres"
	"github.com/kurra-dev/kurra/internal/apthosted"
	"github.com/kurra-dev/kurra/internal/aptpackage"
	aptpackagepg "github.com/kurra-dev/kurra/internal/aptpackage/postgres"
	"github.com/kurra-dev/kurra/internal/audit"
	auditpg "github.com/kurra-dev/kurra/internal/audit/postgres"
	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/blockindex"
	blockindexpg "github.com/kurra-dev/kurra/internal/blockindex/postgres"
	"github.com/kurra-dev/kurra/internal/bucket"
	bucketpg "github.com/kurra-dev/kurra/internal/bucket/postgres"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/cargohosted"
	"github.com/kurra-dev/kurra/internal/cargopackage"
	cargopackagepg "github.com/kurra-dev/kurra/internal/cargopackage/postgres"
	"github.com/kurra-dev/kurra/internal/catalog"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/composerhosted"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	composerpackagepg "github.com/kurra-dev/kurra/internal/composerpackage/postgres"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/gomodhosted"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	gomodpackagepg "github.com/kurra-dev/kurra/internal/gomodpackage/postgres"
	"github.com/kurra-dev/kurra/internal/helmhosted"
	helmhostedpg "github.com/kurra-dev/kurra/internal/helmhosted/postgres"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/invalidation"
	"github.com/kurra-dev/kurra/internal/jobadmin"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/mavenhosted"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	mavenpackagepg "github.com/kurra-dev/kurra/internal/mavenpackage/postgres"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	npmpackagepg "github.com/kurra-dev/kurra/internal/npmpackage/postgres"
	"github.com/kurra-dev/kurra/internal/nugethosted"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	nugetpackagepg "github.com/kurra-dev/kurra/internal/nugetpackage/postgres"
	oauthcodepg "github.com/kurra-dev/kurra/internal/oauthcode/postgres"
	"github.com/kurra-dev/kurra/internal/observability"
	"github.com/kurra-dev/kurra/internal/ocihosted"
	ociimagehostedpg "github.com/kurra-dev/kurra/internal/ociimage/hostedpg"
	ociimagepg "github.com/kurra-dev/kurra/internal/ociimage/postgres"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	ociregistrypg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
	"github.com/kurra-dev/kurra/internal/org"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	orgaccesspg "github.com/kurra-dev/kurra/internal/orgaccess/postgres"
	osvpg "github.com/kurra-dev/kurra/internal/osv/postgres"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/pypihosted"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	pypipackagepg "github.com/kurra-dev/kurra/internal/pypipackage/postgres"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registries/hostlistener"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/cargo"
	"github.com/kurra-dev/kurra/internal/registry/gomod"
	"github.com/kurra-dev/kurra/internal/registry/maven"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/registry/nuget"
	"github.com/kurra-dev/kurra/internal/registry/pypi"
	"github.com/kurra-dev/kurra/internal/registry/rubygems"
	"github.com/kurra-dev/kurra/internal/registry/terraform"
	terraformpg "github.com/kurra-dev/kurra/internal/registry/terraform/postgres"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/rpmhosted"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	rpmpackagepg "github.com/kurra-dev/kurra/internal/rpmpackage/postgres"
	"github.com/kurra-dev/kurra/internal/rubygemshosted"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	rubygemspackagepg "github.com/kurra-dev/kurra/internal/rubygemspackage/postgres"
	"github.com/kurra-dev/kurra/internal/safego"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/signature"
	signaturepg "github.com/kurra-dev/kurra/internal/signature/postgres"
	signingkeyspg "github.com/kurra-dev/kurra/internal/signingkeys/postgres"
	"github.com/kurra-dev/kurra/internal/telemetry"
	telemetrypg "github.com/kurra-dev/kurra/internal/telemetry/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/terraformhosted"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	terraformpackagepg "github.com/kurra-dev/kurra/internal/terraformpackage/postgres"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
	upstreamcredpg "github.com/kurra-dev/kurra/internal/upstreamcred/postgres"
	usagepg "github.com/kurra-dev/kurra/internal/usage/postgres"
	"github.com/kurra-dev/kurra/web"
)

// readHeaderTimeout bounds how long a connection can take sending request
// headers before the server drops it — the standard Slowloris mitigation
// for a bare http.Server.
const readHeaderTimeout = 10 * time.Second

// advisoryOnChangeAsyncTimeout bounds one asyncAdvisoryOnChange dispatch
// — see its doc. Generous relative to config.AdvisorySyncCheckTimeout's
// single-pair-fetch budget: this fans out to every tenant currently
// caching the changed version (paginated, unbounded count), not just
// one. Unmeasured starting default, same posture as the Advisory*
// config knobs in internal/config/config.go.
const advisoryOnChangeAsyncTimeout = 30 * time.Second

// Run starts the server for ed and returns once it has shut down. version is
// the release version stamped into the binary. A failure after startup exits
// with a non-zero status once the deferred cleanup in run has finished.
func Run(version string, ed Edition) {
	if code := run(version, ed); code != 0 {
		os.Exit(code)
	}
}

// run is Run's body. It returns the process exit code instead of exiting, so
// its deferred shutdown steps run on a failure too.
func run(version string, ed Edition) int {
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		log.Fatalf("invalid configuration: %v", err)
	}
	if _, err := githubauth.ParseJoinPolicy(cfg.GitHubJoinAny, cfg.GitHubJoinOrgs, cfg.GitHubJoinEmailDomains, cfg.GitHubJoinUsers); err != nil {
		log.Fatalf("invalid configuration: %v", err)
	}

	// KURRA_LICENSE_TELEMETRY/KURRA_LICENSE_TELEMETRY_ENDPOINT are
	// retired (superseded by KURRA_TELEMETRY — see
	// the telemetry design's env var table) and deliberately not
	// kept as silent aliases: an operator who copied either into a
	// config template should see a loud failure, not believe a
	// no-longer-read setting is still in effect.
	if os.Getenv("KURRA_LICENSE_TELEMETRY") != "" || os.Getenv("KURRA_LICENSE_TELEMETRY_ENDPOINT") != "" {
		log.Fatal("KURRA_LICENSE_TELEMETRY/KURRA_LICENSE_TELEMETRY_ENDPOINT are retired — use KURRA_TELEMETRY instead (see the telemetry design)")
	}

	slogOpts := slog.HandlerOptions{AddSource: true}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slogOpts))
	slog.SetDefault(logger)

	// ctx is canceled on SIGINT/SIGTERM — covers startup (a slow migration
	// can be interrupted too, not just the server loop below) through to
	// the graceful-shutdown trigger.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// clock fixes the one shutdown deadline every step below draws on; it
	// starts when the first shutdown step asks for it.
	clock := newShutdownClock(cfg.ShutdownTimeout)

	// auditLogger only wraps logger — no DB or other dependency — so it's
	// built this early specifically to give the license check below a
	// durable record of every license decision kurra makes, not just a
	// startup log line an operator may never look at. See
	// the licensing design's "Defensive mechanisms" section.
	//
	// Constructed with a nil audit.Store here: there is no database
	// connection yet at this point in Run, so the edition's license.reject/
	// license.verify events below can only go to stdout — unavoidable,
	// since Postgres itself doesn't exist yet to write a durable record
	// into. auditLogger is reassigned below, once database is connected and
	// migrated, to a Logger that does write through to audit_events —
	// every later use (Edition.AfterMigrate onward) gets the durable sink.
	auditLogger := audit.NewLogger(logger, nil)

	// License verification is one of the very first things this process
	// does — before observability, before the database, before anything
	// a bad license would otherwise leave half-initialized. entitlement.Static{}
	// in the OSS edition (nothing to check, never fails); in the enterprise
	// edition, a *configured* license that's missing/corrupt/expired/
	// unverifiable exits here rather than degrading — see
	// Edition.Entitlement and the licensing design. The two checks that
	// need a real database (clock-rollback detection, cached revocation
	// status) can't run this early — see Edition.AfterMigrate, called right
	// after db.Migrate below.
	entitlementChecker := ed.Entitlement(ctx, cfg, auditLogger)

	// Tracing/metrics providers — both genuine no-ops (see
	// observability.Setup) unless KURRA_TRACING_ENABLED/KURRA_METRICS_ADDR
	// are set, so every instrumented call site everywhere below is
	// unconditional and free in that case. Built before db.Connect so the
	// bunotel query hook just below can use it immediately.
	providers, shutdownObservability, err := observability.Setup(ctx, observability.Config{
		ServiceName:    "kurra",
		ServiceVersion: version,
		Environment:    cfg.Environment,
		TracingEnabled: cfg.TracingEnabled,
		OTLPEndpoint:   cfg.OTelExporterEndpoint,
		SampleRatio:    cfg.TraceSampleRatio,
		MetricsEnabled: cfg.MetricsAddr != "",
	})
	if err != nil {
		log.Fatalf("set up observability: %v", err)
	}
	defer func() {
		// Outside the budget, so a slow exporter cannot eat the steps before it.
		obsCtx, cancel := context.WithTimeout(context.Background(), observabilityTimeout)
		defer cancel()
		if err := shutdownObservability(obsCtx); err != nil {
			slog.Error("shut down observability providers", "err", err)
		}
	}()

	database, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect database: %v", err)
	}
	defer func() {
		closeCtx, cancel := clock.Share(1, flushFloor)
		defer cancel()
		closeWithin(closeCtx, "database", database.Close)
	}()

	// internal/jobqueue (River) gets its own pgx pool rather than reusing
	// database's *sql.DB above — see db.ConnectPGX's doc for why.
	jobqueuePool, err := db.ConnectPGX(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect job queue database: %v", err)
	}
	defer func() {
		// Half the time left, so a pool held open by a job that outlived Stop
		// cannot take the database's whole window.
		closeCtx, cancel := clock.Share(2, flushFloor)
		defer cancel()
		closeWithin(closeCtx, "job queue pool", func() error { jobqueuePool.Close(); return nil })
	}()
	// bunotel is bun's own OTel integration (same maintainers) — every
	// query gets a span + duration histogram, and (via its Init hook)
	// connection-pool stats. A genuine no-op when tracing/metrics are
	// both disabled, same posture as everything else built on providers.
	database.AddQueryHook(bunotel.NewQueryHook(
		bunotel.WithDBName("kurra"),
		bunotel.WithTracerProvider(providers.TracerProvider),
		bunotel.WithMeterProvider(providers.MeterProvider),
	))

	ed.RegisterMigrations()
	if err := db.Migrate(ctx, database); err != nil {
		log.Fatalf("migrate database: %v", err)
	}

	// Now that audit_events exists, upgrade auditLogger (built nil-store
	// near the top of Run, before database was connected) to one that
	// durably persists every subsequent Record call — see that
	// construction's own comment for why it couldn't just start this way.
	auditLogger = audit.NewLogger(logger, auditpg.New(database))

	// The two license checks that need a real database — clock-rollback
	// detection and the cached revocation status — run here, right after
	// the schema they depend on (license_state) exists. A no-op in the
	// OSS edition and whenever entitlementChecker has no license loaded.
	// Exits the process on failure, same as the pre-DB check above. See
	// Edition.AfterMigrate and the licensing design.
	ed.AfterMigrate(ctx, database, entitlementChecker, auditLogger)

	// internal/jobqueue's own schema (river_job, river_leader, ...) — a
	// second, disjoint migrator against the same database; see
	// jobqueue.Migrate's doc. Unconditional, like db.Migrate above, even
	// though nothing enqueues onto it yet in an OSS build: it's core
	// infrastructure, not a feature toggle, so it gets no
	// "only if some feature needs it" gate any other kurra table doesn't
	// already get.
	if err := jobqueue.Migrate(ctx, jobqueuePool); err != nil {
		log.Fatalf("migrate job queue: %v", err)
	}

	reg := registry.NewManager()
	// upstreamHTTPClient replaces every adapter's own http.DefaultClient
	// (MaxIdleConnsPerHost=2) — see the 2026-09-22 performance audit
	// Finding 2 and registry.NewUpstreamHTTPClient's doc. One shared
	// instance: a *http.Transport's connection pool only helps if it's
	// actually reused across every adapter's requests, not rebuilt per
	// adapter.
	upstreamHTTPClient := registry.NewUpstreamHTTPClient()
	npmAdapter := npm.New()
	npmAdapter.Client = upstreamHTTPClient
	reg.Register(npmAdapter)
	pypiAdapter := pypi.New()
	pypiAdapter.Client = upstreamHTTPClient
	reg.Register(pypiAdapter)
	nugetAdapter := nuget.New()
	nugetAdapter.Client = upstreamHTTPClient
	reg.Register(nugetAdapter)
	rubygemsAdapter := rubygems.New()
	rubygemsAdapter.Client = upstreamHTTPClient
	reg.Register(rubygemsAdapter)
	gomodAdapter := gomod.New()
	gomodAdapter.Client = upstreamHTTPClient
	reg.Register(gomodAdapter)
	cargoAdapter := cargo.New()
	cargoAdapter.Client = upstreamHTTPClient
	reg.Register(cargoAdapter)
	mavenAdapter := maven.New()
	mavenAdapter.Client = upstreamHTTPClient
	reg.Register(mavenAdapter)
	terraformAdapter := terraform.New()
	terraformAdapter.Client = upstreamHTTPClient
	terraformAttestationStore := terraformpg.New(database)
	terraformAdapter.Attestations = terraformAttestationStore
	reg.Register(terraformAdapter)
	// Docker/OCI + Helm are NOT registered here — a tenant defines its own
	// registries via the admin API, dispatched by hostname at request time
	// (the registry hostname listener), not a fixed set an operator
	// configures at startup.

	if cfg.URLSigningKey != "" {
		// Normalize to a fixed-length key regardless of what the operator
		// configured; also lets multiple instances share one value.
		key := sha256.Sum256([]byte(cfg.URLSigningKey))
		terraform.SetSigningKey(key[:])

		// Domain-separated from the archive-URL key above (different
		// sha256 input) so `terraform login`'s authorization codes and
		// archive URLs never share key material, even though both trace
		// back to the same operator-configured secret. See
		// api.SetTerraformOAuthSigningKey's doc.
		oauthKey := sha256.Sum256([]byte(cfg.URLSigningKey + ":terraform-oauth"))
		api.SetTerraformOAuthSigningKey(oauthKey[:])

		// Same domain-separation reasoning, for the onboarding/
		// select-organization tokens the GitHub OAuth callback mints —
		// see githubauth.SetOnboardingSigningKey's doc.
		onboardingKey := sha256.Sum256([]byte(cfg.URLSigningKey + ":github-onboarding"))
		githubauth.SetOnboardingSigningKey(onboardingKey[:])
	} else {
		slog.Warn("KURRA_URL_SIGNING_KEY not set — using a random per-process key; " +
			"fine for a single instance, but multiple instances behind a load balancer " +
			"won't be able to verify URLs issued by each other")
	}

	if cfg.CredentialEncryptionKey != "" {
		key := sha256.Sum256([]byte(cfg.CredentialEncryptionKey))
		credential.SetEncryptionKey(key[:])
	} else {
		slog.Warn("KURRA_CREDENTIAL_ENCRYPTION_KEY not set — using a random per-process key; " +
			"fine for a single instance, but multiple instances behind a load balancer " +
			"won't be able to decrypt each other's stored upstream credentials")
	}

	registryBaseDomain, err := registries.ParseBaseDomain(cfg.RegistryBaseDomain)
	if err != nil {
		log.Fatalf("KURRA_REGISTRY_BASE_DOMAIN: %v", err)
	}

	registryStore := registriespg.New(database, registryBaseDomain)
	registryResolver := registries.NewResolver(registryStore)
	reservationStore := reservationspg.New(database)
	everHostedStore := reservationspg.NewEverHosted(database)
	mirrorDenier := reservations.NewDenier(reservationStore, everHostedStore)
	upstreamCredStore := upstreamcredpg.New(database)

	api.SetAllowPrivateUpstreams(cfg.AllowPrivateUpstreams)
	if cfg.AllowPrivateUpstreams {
		slog.Warn("KURRA_ALLOW_PRIVATE_UPSTREAMS is set — tenant-configured upstream hosts " +
			"may point at loopback/private addresses (cloud metadata addresses stay refused); never set this in a real " +
			"multi-tenant deployment (see api.IsSafeUpstreamHost's doc)")
	}

	orgStore := orgpg.New(database)
	// rbacStore is constructed before tenancyStore/tokenStore below: both
	// need it to resolve a `role` request field to a role_id (a system
	// role, or one of the tenant's own custom roles — see
	// rbac.Store.ResolveRoleForTenant's doc), on top of backing
	// permissionResolver's cache.
	//
	// rbacStore/tokenStore are wrapped in an OpenTelemetry
	// span (rbac.NewInstrumentedStore/auth.NewInstrumentedTokenStore)
	// right at construction, same
	// "wrap once, right after building the real thing" spot storage's own
	// NewInstrumentedStore call gets a few lines below — every caller that
	// closes over rbacStore (tenancyStore, tokenStore, permissionResolver)
	// gets the spans for free since they only ever see the rbac.Store
	// interface, not the concrete *rbacpg.Store.
	rbacStore := rbac.NewInstrumentedStore(rbacpg.New(database), providers.TracerProvider)
	tenancyStore := tenancypg.New(database, rbacStore)
	// auditLogger here is already the durable-sink version reassigned
	// above at db.Migrate — safe, since this construction happens after
	// that reassignment, not before it. Every invalid/expired/revoked
	// bearer token across every ecosystem this process serves records an
	// ActionAuthFailure event through it — see instrumented.go's
	// VerifyToken doc.
	authStore := authpg.New(database, rbacStore)
	tokenStore := auth.NewInstrumentedTokenStore(authStore, providers.TracerProvider, auditLogger)
	usageStore := usagepg.New(database)
	bucketStore := bucketpg.New(database)
	// Storage is always the tenant's own bucket: kurra has none of its own
	// and starts without any. The STS client for auth_mode "assume_role" is
	// built on first use, so a deployment with no AWS presence never loads
	// AWS configuration; such a tenant also needs KURRA_AWS_ASSUMER_ROLE_ARN
	// (validated by PUT .../bucket, not here).
	stsSource := &bucket.LazySTS{Region: cfg.AWSRegion}
	bucketResolver := bucket.NewResolver(bucketStore, bucket.NewClientCache(stsSource, cfg.PresignTTL))
	// Its own Tester, not a reuse of the resolver's clients: a connectivity
	// probe must never share the cached per-tenant client.
	bucketTester := bucket.NewTester(stsSource, cfg.PresignTTL)
	catalogStore := catalogpg.New(database)
	// Cache hits are counted in memory and written together, so a download
	// from the cache never waits on the database to record itself.
	accessBatcher := catalog.NewAccessBatcher(catalogStore, 5*time.Second)
	accessBatcher.Start()
	defer func() {
		closeCtx, cancel := clock.Ctx(flushFloor)
		defer cancel()
		accessBatcher.Close(closeCtx)
	}()
	ociImageStore := ociimagepg.New(database)
	// Organization memberships are the only source of org-scoped
	// permissions, in every build; see internal/orgaccess.
	orgMembershipStore := orgaccesspg.New(database)
	permissionResolver := api.NewPermissionResolver(rbacStore, providers.TracerProvider, api.WithOrgMemberships(orgMembershipStore))

	// Run before newGitHubAuthExtension below: on a first run against an
	// empty database, this is what creates the tenant that resolveDefaultTenant
	// (github_auth.go) picks for GitHub accounts a join rule admits, so it has
	// to exist before that lookup happens rather than after.
	if err := bootstrap(ctx, orgStore, tenancyStore, tokenStore, cfg.BootstrapTokenFile, cfg.BootstrapTokenTTL); err != nil {
		log.Fatalf("bootstrap: %v", err)
	}

	// Work that outlives its caller runs on one of two groups, so a panic in
	// it is logged and counted instead of ending the process. detached holds
	// work a request or job leaves behind, and is waited for at shutdown (see
	// the Wait defer below). background holds one-shot work and supervised
	// loops, which end with ctx.
	goroutinePanics, err := safego.PanicCounter(providers.MeterProvider)
	if err != nil {
		log.Fatalf("build goroutine panic counter: %v", err)
	}
	detached := safego.NewGroup(logger, goroutinePanics)
	background := safego.NewGroup(logger, goroutinePanics)

	// Gives every existing tenant (the bootstrap one included) its default
	// mirror registries. Idempotent and best-effort, so it runs in the
	// background and a failure never blocks startup.
	background.Go(ctx, "registries.seed_backfill", func(ctx context.Context) {
		created, failed, err := registries.BackfillSeedMirrors(ctx, registryStore)
		if err != nil {
			slog.Error("default registry backfill stopped", "created", created, "failed_tenants", failed, "error", err)
			return
		}
		slog.Info("default registry backfill done", "created", created, "failed_tenants", failed)
	})

	// auditLogger was already built near the top of Run, ahead of the
	// license checks — see the comment there.

	// Product-usage telemetry + (on an enterprise edition with a license
	// loaded) revocation checking — one report/response cycle, gated by
	// KURRA_TELEMETRY alone (default enabled). See Edition.Telemetry (the
	// only piece that differs by edition) and the telemetry design.
	// Never blocks startup or a request on a failed check-in.
	// telemetryCounters is also handed to gateway below, so ecosystem
	// activity recorded on the fetch path reaches this same Reporter.
	telemetryCounters := telemetry.NewInMemoryCounters()
	telemetryLicenseSource, telemetryOnRevocation := ed.Telemetry(entitlementChecker, database, auditLogger, logger)
	// A non-nil LicenseSource only ever comes from an edition with a
	// license — the OSS edition always returns (nil, nil) — so its
	// presence alone tells us which kind of deployment this is.
	telemetryDeploymentKind := "oss"
	if telemetryLicenseSource != nil {
		telemetryDeploymentKind = "enterprise"
	}
	if cfg.TelemetryEnabled {
		telemetryReporter := &telemetry.Reporter{
			States:         telemetrypg.New(database),
			Counters:       telemetryCounters,
			CountsSource:   telemetrypg.NewCountsSource(database, tenancyStore),
			License:        telemetryLicenseSource,
			OnRevocation:   telemetryOnRevocation,
			Logger:         logger,
			KurraVersion:   version,
			DeploymentKind: telemetryDeploymentKind,
		}
		go background.Supervise(ctx, "telemetry.reporter", telemetryReporter.Run)
	}

	// Rate limiting, quota tracking, and session storage: in-process/
	// Postgres by default; HA/shared-state across replicas (Valkey-
	// backed, all three sharing one connection) is an enterprise
	// capability — see Edition.RateLimit and the architecture doc's
	// "Extending kurra" section.
	rl := ed.RateLimit(cfg, database)
	defer rl.Close()
	// Wrapped here rather than inside each edition's own Postgres/Valkey
	// constructor — one wrap point covers whichever backend
	// KURRA_VALKEY_ADDR selected, and keeps observability wiring out of
	// the editions (see RateLimitBackends's doc comment).
	sessionStore := session.NewInstrumentedStore(rl.SessionStore, providers.TracerProvider)

	gateway := cache.New(reg, bucketResolver, rl.UpstreamOption, cache.WithObservability(providers.TracerProvider, providers.MeterProvider), cache.WithEntitlement(entitlementChecker), cache.WithGoroutines(detached))
	gateway.UpstreamCredentials = upstreamCredStore
	gateway.Delivery = cache.DeliveryConfig{RedirectMinBytes: cfg.RedirectMinBytes, PresignTTL: cfg.PresignTTL}
	gateway.Counters = telemetryCounters
	gateway.Leaser = rl.FetchLeaser
	gateway.Quota = rl.Quota
	gateway.QuotaDistributed = rl.QuotaDistributed
	gateway.Health = rl.Health
	gateway.HealthDistributed = rl.HealthDistributed
	gateway.Catalog = accessBatcher
	// FetchMode (cache_first vs. direct) is resolved per tenant/ecosystem
	// from EffectiveSettings — see cache.ResolveFetchMode and
	// the architecture doc. Set here (rather than nearer SBOM's own wiring,
	// where this used to live) since newProvenanceExtension below also
	// needs it, and runs before the hosted npm handler is built.
	tenancy.SetSettingsCacheTTL(cfg.SettingsCacheTTL)
	// One cache of effective settings for the whole process: the gateway and
	// the advisory block extensions read through it, and a settings write
	// evicts from it (through invalidationHub) so a change applies at once
	// instead of when each reader's own copy expires.
	settingsCache := tenancy.NewCachedEffectiveSettings(tenancyStore, orgStore)
	// The gateway needs the organization's own view to keep a registry's
	// forced fetch mode below an organization pin.
	var _ cache.OrgSettingsResolver = settingsCache
	gateway.Settings = settingsCache
	// Cache invalidations are applied here and, when KURRA_VALKEY_ADDR is
	// configured (enterprise), on every other instance too.
	invalidationHub := invalidation.NewHub(rl.InvalidationBus, logger)
	invalidationHub.SetSettings(settingsCache)
	// Its own context, ended by a defer registered here so that it runs before
	// rl.Close (deferred above) and the database closes: the hub only touches
	// in-process caches and the bus rl owns.
	hubCtx, stopHub := context.WithCancel(context.Background())
	defer stopHub()
	go background.Supervise(hubCtx, "invalidation.hub", invalidationHub.Run)

	// The shared, non-tenant-scoped npm advisory cache in front of
	// proxyNpmSecurity's advisories/bulk and audits/quick handling — see
	// internal/advisory's package doc and docs/npm/README.md. OSS-core,
	// unconditionally wired (like catalogStore above), not gated on
	// entitlementChecker — every tier benefits from cheaper npm audit
	// calls, same as caching a tarball.
	advisoryStore := advisorypg.New(database)
	advisoryResolver := advisory.NewResolver(advisoryStore, cfg.AdvisoryCacheTTL, newNpmAdvisoryFetchBatch(gateway, npmAdapter))

	// The generic, ecosystem-agnostic OSV (https://osv.dev) data store —
	// OSS-core and unconditional, like advisoryStore just above, even
	// though the proactive background engine that populates it
	// (newOSVIngestExtension, wired further down) is enterprise-only. See
	// internal/osv's package doc and the OSV ingestion design.
	osvStore := osvpg.New(database)

	// Every job extension registers on jobRegistry; one shared client is
	// built and started after the last of them. The worker goroutines
	// that can race an OnChange assignment only start then, which is
	// after advisoryResolver.OnChange is wired below.
	jobRegistry := jobqueue.NewRegistry()

	// Every edition verifies a cached file's registry signature and keeps
	// the result; only an edition with a signature policy acts on it.
	gateway.Signatures = signature.New(signaturepg.New(database))

	// baseURL is needed by any login flow that has to register a fixed
	// redirect_uri/callback ahead of time with a third party — GitHub's
	// OAuth App below, and an enterprise SSO connection's IdP. See
	// config.Config.BaseURL's doc and resolveBaseURL.
	baseURL, baseURLDefaulted := resolveBaseURL(cfg.BaseURL)
	if baseURLDefaulted {
		slog.Warn("KURRA_BASE_URL not set — GitHub/SSO login redirect URLs will use a default; a real deployment offering either must set this to its own externally-reachable base URL",
			"default", baseURL)
	}

	// The edition's optional features: governance and policy checkers,
	// provenance, SSO, SBOM and the like. The OSS edition returns the zero
	// Extensions, and every control it leaves out is nil — "unset means off"
	// — which verifyControls below checks against what the edition declared
	// it requires.
	//
	// Wired BEFORE the OSS job extensions below, and its AdvisoryOnChange
	// assigned right after: the job client only starts after the last
	// extension registers, and its worker goroutines can immediately call
	// advisoryResolver.Resolve — and thus read advisoryResolver.OnChange —
	// with no happens-before relationship to a later write on this
	// goroutine. Setting OnChange after Start would be a genuine data race,
	// not just a wiring-order nicety.
	githubProfileResolver := newGitHubProfileResolver(database)
	ext, err := ed.Wire(ctx, &Core{
		Config:             cfg,
		Logger:             logger,
		Database:           database,
		Audit:              auditLogger,
		Entitlement:        entitlementChecker,
		TracerProvider:     providers.TracerProvider,
		Jobs:               jobRegistry,
		Gateway:            gateway,
		NPMAdapter:         npmAdapter,
		UpstreamHTTPClient: upstreamHTTPClient,
		Catalog:            catalogStore,
		Tenancy:            tenancyStore,
		Orgs:               orgStore,
		RBAC:               rbacStore,
		Sessions:           sessionStore,
		Settings:           settingsCache,
		Floors:             settingsCache,
		Advisory:           advisoryResolver,
		OSV:                osvStore,
		Invalidation:       invalidationHub,
		OCIImages:          ociImageStore,
		Registries:         registryStore,
		BaseURL:            baseURL,
		GitHubProfile:      githubProfileResolver,
	})
	if err != nil {
		log.Fatalf("wire %s edition: %v", ed.Name(), err)
	}
	gateway.Reputation = ext.Reputation
	gateway.Age = ext.Age
	gateway.Signature = ext.Signature
	gateway.Attestation = ext.Attestation
	gateway.Jobs = ext.SBOMTrigger
	// Resolver.Resolve calls OnChange synchronously, inline, before
	// returning — including from Checker.checkFirstPull's own
	// request-path call (see its doc). Left synchronous, one tenant's
	// first pull of a popular package would block on re-evaluating every
	// *other* tenant already caching that version — unbounded latency on
	// a single HTTP request. asyncAdvisoryOnChange detaches the actual
	// fan-out onto its own goroutine/context so every Resolve caller
	// (this checker, a live npm audit request, a sweep tick) only ever
	// waits on its own fetch. See the architecture doc and
	// the first-pull advisory gate design.
	advisoryResolver.OnChange = asyncAdvisoryOnChange(ext.AdvisoryOnChange, logger, detached)

	// kurra's first periodic background job: a recurring sweep that
	// re-resolves advisories for every npm (package, version) ever
	// cached, across every tenant — see newAdvisorySweepExtension's doc
	// and internal/advisory/sweep.go's package doc. OSS-core and
	// unconditional — reuses this same advisoryResolver instance (never a
	// second Resolver) and catalogStore built above.
	newAdvisorySweepExtension(jobRegistry, catalogStore, advisoryResolver, cfg.AdvisorySweepInterval)
	newAdvisoryOSVIndexExtension(jobRegistry, catalogStore, osvStore, advisoryStore, cfg.OSVIndexInterval, logger)

	// Purges removed registries once their retention period ends. No
	// entitlement check: it must keep running under a license lapse.
	// Purging a registry also deletes its hosted package rows (hooks).
	npmPackages := npmpackagepg.New(database)
	pypiPackages := pypipackagepg.New(database)
	cargoPackages := cargopackagepg.New(database)
	rubygemsPackages := rubygemspackagepg.New(database)
	gomodPackages := gomodpackagepg.New(database)
	composerPackages := composerpackagepg.New(database)
	nugetPackages := nugetpackagepg.New(database)
	mavenPackages := mavenpackagepg.New(database)
	rpmPackages := rpmpackagepg.New(database)
	aptPackages := aptpackagepg.New(database)
	apkPackages := apkpackagepg.New(database)
	terraformModules := terraformpackagepg.New(database)
	terraformProviders := terraformpackagepg.NewProviders(database)
	ociMeta := ociregistrypg.New(database)
	helmCharts := helmhostedpg.New(database)
	registryPurgeHooks := []registries.PurgeHook{
		ociregistry.NewPurgeHook(ociMeta, catalogStore), helmhosted.NewPurgeHook(helmCharts, ociMeta, catalogStore),
		npmpackage.NewPurgeHook(npmPackages), pypipackage.NewPurgeHook(pypiPackages),
		cargopackage.NewPurgeHook(cargoPackages), rubygemspackage.NewPurgeHook(rubygemsPackages),
		gomodpackage.NewPurgeHook(gomodPackages), composerpackage.NewPurgeHook(composerPackages),
		nugetpackage.NewPurgeHook(nugetPackages), mavenpackage.NewPurgeHook(mavenPackages),
		rpmpackage.NewPurgeHook(rpmPackages), aptpackage.NewPurgeHook(aptPackages),
		apkpackage.NewPurgeHook(apkPackages),
		terraformpackage.NewPurgeHook(terraformModules, terraformProviders),
	}
	newRegistryRetentionExtension(jobRegistry, registryStore, gateway.TenantStorage, registryResolver, registryPurgeHooks, auditLogger, cfg.RegistryRetentionInterval, providers.MeterProvider)

	// Finishes tenant purges: an admin's request only marks the tenant, this
	// deletes its stored objects and the tenant. No entitlement check.
	tenantPurgeStart := newTenantPurgeExtension(jobRegistry, tenancyStore, registryStore, gateway.TenantStorage,
		registryResolver.InvalidateTenant, auditLogger)

	// Removes files a crashed fetch left staged. They are invisible to
	// clients; this only keeps them from accumulating in the bucket.
	newStagingSweepExtension(jobRegistry, registryStore, registryStore, gateway, providers.MeterProvider)

	// Evicts cached files of mirror registries nobody has fetched for a
	// while, so a mirror's cache does not grow without bound. A mirror
	// fetches an evicted file again, so there is no entitlement check.
	newMirrorCachePruneExtension(jobRegistry, catalogStore, gateway.TenantStorage,
		append(aptCachePruneRules(cfg.AptByHashIdle, cfg.AptCacheIdle), apkCachePruneRules(cfg.ApkIndexCacheIdle, cfg.ApkPackageCacheIdle)...), cfg.MirrorCachePruneInterval, providers.MeterProvider)

	// Removes pending hosted-npm versions that crashed publishes left
	// behind. No entitlement check.
	registerPendingReaper(jobRegistry, npmReaperArgs{}, npmReaperSpec, []pendingreaper.Source{npmReaperSource(npmPackages)},
		gateway.TenantStorage, auditLogger, cfg.NpmPendingGrace, cfg.NpmReaperInterval, providers.MeterProvider)

	// Removes pending hosted-PyPI file rows that crashed uploads left
	// behind. No entitlement check.
	registerPendingReaper(jobRegistry, pypiReaperArgs{}, pypiReaperSpec, []pendingreaper.Source{pypiReaperSource(pypiPackages)},
		gateway.TenantStorage, auditLogger, cfg.PyPIPendingGrace, cfg.PyPIReaperInterval, providers.MeterProvider)

	// Removes pending hosted-Cargo version rows that crashed publishes left
	// behind. No entitlement check.
	registerPendingReaper(jobRegistry, cargoReaperArgs{}, cargoReaperSpec, []pendingreaper.Source{cargoReaperSource(cargoPackages)},
		gateway.TenantStorage, auditLogger, cfg.CargoPendingGrace, cfg.CargoReaperInterval, providers.MeterProvider)

	// The public base URL generated registry URLs are built on.
	publicBaseURL, _ := resolveBaseURL(cfg.BaseURL)

	// Hosted npm registries. Writes check the hosted-registry
	// entitlement per request; provenance recognition is skipped when no
	// ingester is wired.
	//
	// The guardrail asks the tenant's mirrors' upstreams whether a name is
	// already public before it is published or reserved; each ecosystem
	// adds its own prober here.
	shadowOverrideStore := reservationspg.NewOverrides(database)
	guardrail := &reservations.Guardrail{
		Probers: map[string]reservations.Prober{
			registries.NPM:      &npmhosted.Prober{Registries: registryStore, Gateway: gateway, Client: upstreamHTTPClient, Cache: catalogStore},
			registries.PyPI:     &pypihosted.Prober{Registries: registryStore, Gateway: gateway, Client: upstreamHTTPClient, Cache: catalogStore},
			registries.Cargo:    &cargohosted.Prober{Registries: registryStore, Gateway: gateway, Client: upstreamHTTPClient, Cache: catalogStore},
			registries.RubyGems: &rubygemshosted.Prober{Registries: registryStore, Gateway: gateway, Client: upstreamHTTPClient, Cache: catalogStore},
			registries.Go:       &gomodhosted.Prober{Registries: registryStore, Gateway: gateway, Client: upstreamHTTPClient, Cache: catalogStore},
			registries.Composer: &composerhosted.Prober{Registries: registryStore, Gateway: gateway, Client: upstreamHTTPClient, Cache: catalogStore},
			registries.NuGet:    &nugethosted.Prober{Registries: registryStore, Gateway: gateway, Client: upstreamHTTPClient, Cache: catalogStore},
			registries.Maven:    &mavenhosted.Prober{Registries: registryStore, Gateway: gateway, Client: upstreamHTTPClient, Cache: catalogStore},
			registries.RPM:      &rpmhosted.Prober{Registries: registryStore, Gateway: gateway, Client: upstreamHTTPClient},
			registries.Apt:      &apthosted.Prober{Registries: registryStore, Gateway: gateway, Client: upstreamHTTPClient},
			registries.Apk:      &apkhosted.Prober{Registries: registryStore, Gateway: gateway, Client: upstreamHTTPClient},
			// A Terraform address carries its registry's host, so there is no
			// name to ask a mirror about; reserving a namespace still warns.
			registries.Terraform: reservations.NoProbe{},
			// An image reference carries its registry's host too, and so does a
			// chart's OCI reference; a classic repository is addressed by its
			// repository URL, so there is no name to ask a mirror about either.
			registries.Docker: reservations.NoProbe{},
			registries.Helm:   reservations.NoProbe{},
		},
		Overrides:  shadowOverrideStore,
		EverHosted: everHostedStore,
	}
	npmHosted := &npmhosted.Handler{
		BaseURL:         publicBaseURL,
		Store:           npmPackages,
		Gateway:         gateway,
		Usage:           usageStore,
		Entitlement:     entitlementChecker,
		Governance:      hosted.NewDefault(auditLogger, usageStore, nil),
		Reservations:    reservationStore,
		EverHosted:      mirrorDenier,
		Guardrail:       guardrail,
		Provenance:      ext.NPMProvenance,
		MaxPublishBytes: cfg.PublishLimits.Npm,
	}
	// Each ecosystem with hosted content registers how it answers "is every
	// version of this name purged" and "does this name exist in another
	// hosted registry".
	hostedReg := newHostedRegistry()
	hostedReg.add(registries.NPM, npmHosted)

	// A tenant's own deployed Maven artifacts. Deploys check the
	// hosted-registry entitlement per request; the provenance ingester is
	// threaded through so a real Maven Central .sigstore.json sibling is
	// recognized inline, and the registry's signing keys verify .asc files.
	// The admin-API version removal, restore, purge and promotion are
	// registered unconditionally.
	mavenHosted := &mavenhosted.Handler{
		Store:          mavenPackages,
		Gateway:        gateway,
		Usage:          usageStore,
		Governance:     hosted.NewDefault(auditLogger, usageStore, nil),
		Entitlement:    entitlementChecker,
		SigningKeys:    signingkeyspg.New(database),
		Reservations:   reservationStore,
		EverHosted:     mirrorDenier,
		Guardrail:      guardrail,
		Provenance:     ext.MavenProvenance,
		MaxDeployBytes: cfg.PublishLimits.Maven,
	}
	hostedReg.add(registries.Maven, mavenHosted)

	// Removes pending hosted-Maven file claims that crashed deploys left
	// behind. No entitlement check.
	registerPendingReaper(jobRegistry, mavenReaperArgs{}, mavenReaperSpec, []pendingreaper.Source{mavenReaperSource(mavenPackages)},
		gateway.TenantStorage, auditLogger, cfg.MavenPendingGrace, cfg.MavenReaperInterval, providers.MeterProvider)
	extendMavenRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		mavenHosted.RegisterRoutes(admin, d.Registries)
	}

	// Removes pending hosted-RubyGems version rows that crashed pushes left
	// behind. No entitlement check.
	registerPendingReaper(jobRegistry, rubygemsReaperArgs{}, rubygemsReaperSpec, []pendingreaper.Source{rubygemsReaperSource(rubygemsPackages)},
		gateway.TenantStorage, auditLogger, cfg.RubyGemsPendingGrace, cfg.RubyGemsReaperInterval, providers.MeterProvider)

	// A tenant's own pushed NuGet packages. Pushes check the
	// hosted-registry entitlement per request; NuGet's wire protocol unlists
	// but does not remove; deprecation, removal, restore and purge have admin
	// routes.
	nugetHosted := &nugethosted.Handler{
		Store:        nugetPackages,
		Gateway:      gateway,
		Usage:        usageStore,
		Governance:   hosted.NewDefault(auditLogger, usageStore, nil),
		Entitlement:  entitlementChecker,
		Reservations: reservationStore,
		EverHosted:   mirrorDenier,
		Guardrail:    guardrail,
		MaxPushBytes: cfg.PublishLimits.NuGet,
	}
	hostedReg.add(registries.NuGet, nugetHosted)

	// Removes pending hosted-NuGet version rows that crashed pushes left
	// behind. No entitlement check.
	registerPendingReaper(jobRegistry, nugetReaperArgs{}, nugetReaperSpec, []pendingreaper.Source{nugetReaperSource(nugetPackages)},
		gateway.TenantStorage, auditLogger, cfg.NuGetPendingGrace, cfg.NuGetReaperInterval, providers.MeterProvider)
	extendNuGetRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		nugetHosted.RegisterRoutes(admin, d.Registries)
	}

	// A tenant's own published Cargo crates. Publishing checks the
	// hosted-registry entitlement per request.
	cargoHosted := &cargohosted.Handler{
		Store:           cargoPackages,
		Gateway:         gateway,
		Usage:           usageStore,
		Entitlement:     entitlementChecker,
		Governance:      hosted.NewDefault(auditLogger, usageStore, nil),
		Reservations:    reservationStore,
		EverHosted:      mirrorDenier,
		MirrorDenier:    mirrorDenier,
		Guardrail:       guardrail,
		MaxPublishBytes: cfg.PublishLimits.Cargo,
	}
	hostedReg.add(registries.Cargo, cargoHosted)
	extendCargoRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		cargoHosted.RegisterRoutes(admin, d.Registries)
	}

	// A tenant's own uploaded PyPI releases. Uploads check the
	// hosted-registry entitlement per request; the provenance verifier is
	// threaded through so a registry's attestation policy can be enforced
	// (nil in the OSS build). The admin-API release delete, yank and unyank
	// are registered unconditionally.
	pypiHosted := &pypihosted.Handler{
		Store:          pypiPackages,
		Gateway:        gateway,
		Usage:          usageStore,
		Entitlement:    entitlementChecker,
		Governance:     hosted.NewDefault(auditLogger, usageStore, nil),
		Reservations:   reservationStore,
		EverHosted:     mirrorDenier,
		Guardrail:      guardrail,
		Provenance:     ext.PyPIProvenance,
		MaxUploadBytes: cfg.PublishLimits.PyPI,
		BaseURL:        publicBaseURL,
	}
	hostedReg.add(registries.PyPI, pypiHosted)
	extendPyPIRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		pypiHosted.RegisterRoutes(admin, d.Registries)
	}

	// A tenant's own uploaded Go modules. Uploads check the
	// hosted-registry entitlement per request. GOPROXY has no public write
	// protocol, so the write side is an admin-API route.
	goModuleHosted := &gomodhosted.Handler{
		Store:          gomodPackages,
		Gateway:        gateway,
		Usage:          usageStore,
		Governance:     hosted.NewDefault(auditLogger, usageStore, nil),
		Entitlement:    entitlementChecker,
		Reservations:   reservationStore,
		EverHosted:     mirrorDenier,
		Guardrail:      guardrail,
		MaxUploadBytes: cfg.PublishLimits.Go,
	}
	hostedReg.add(registries.Go, goModuleHosted)
	extendGoModuleRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		goModuleHosted.RegisterRoutes(admin, d.Registries)
	}

	// Removes pending hosted-Go version rows that crashed uploads left behind.
	// No entitlement check.
	registerPendingReaper(jobRegistry, goReaperArgs{}, goReaperSpec, []pendingreaper.Source{goReaperSource(gomodPackages)},
		gateway.TenantStorage, auditLogger, cfg.GoPendingGrace, cfg.GoReaperInterval, providers.MeterProvider)

	// The modules and providers of hosted Terraform registries. Uploads check
	// the hosted-registry entitlement per request. The registry protocols have
	// no public write API, so the write side is admin-API routes.
	terraformHosted := &terraformhosted.Handler{
		Store:                   terraformModules,
		Providers:               terraformProviders,
		SigningKeys:             signingkeyspg.New(database),
		Gateway:                 gateway,
		Usage:                   usageStore,
		Governance:              hosted.NewDefault(auditLogger, usageStore, nil),
		Entitlement:             entitlementChecker,
		Reservations:            reservationStore,
		EverHosted:              mirrorDenier,
		MaxUploadBytes:          cfg.PublishLimits.TerraformModule,
		MaxProviderPackageBytes: cfg.PublishLimits.TerraformProvider,
	}
	// The Docker registries of kind hosted. Pushes check the hosted-registry
	// entitlement per request; reads never do.
	ociHosted := ocihosted.New(ocihosted.Handler{
		Meta:         ociMeta,
		Storage:      gateway.TenantStorage,
		Governance:   hosted.NewDefault(auditLogger, usageStore, nil),
		Entitlement:  entitlementChecker,
		Reservations: reservationStore,
		EverHosted:   mirrorDenier,
		Names:        ociMeta,
		MaxBlobBytes: cfg.PublishLimits.OCIBlob,
		Gateway:      gateway,
		Published:    ext.HostedOCIPublished,
	})
	hostedReg.add(registries.Docker, ociHosted)

	// The Helm registries of kind hosted: charts as OCI artifacts in the same
	// engine, listed by a classic chart repository under /helm/<slug>/.
	// Pushes and uploads check the hosted-registry entitlement per request;
	// reads, removals, restores and purges never do.
	helmHosted := helmhosted.New(helmhosted.Config{
		Meta:          ociMeta,
		Charts:        helmCharts,
		Tombstones:    tombstonespg.New(database),
		Storage:       gateway.TenantStorage,
		Governance:    hosted.NewDefault(auditLogger, usageStore, nil),
		Entitlement:   entitlementChecker,
		Reservations:  reservationStore,
		EverHosted:    mirrorDenier,
		Registries:    registryStore,
		MaxChartBytes: cfg.PublishLimits.HelmChart,
		Gateway:       gateway,
		Published:     ext.HostedOCIPublished,
		SigningKeys:   signingkeyspg.New(database),
	})
	hostedReg.add(registries.Helm, helmHosted)
	extendHelmRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, _ api.Deps) {
		helmHosted.RegisterRoutes(admin)
	}
	hostedReg.add(registries.Terraform, terraformHosted)

	// Housekeeping of hosted Docker registries: upload sessions, retention
	// purges, untagged cleanup and blob collection. No entitlement check.
	newOCIGarbageCollectionExtension(jobRegistry, ociMeta, ociMeta, gateway.TenantStorage, auditLogger, helmHosted.Purged,
		cfg.OCIGCInterval, providers.MeterProvider)
	extendOCIRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		ociHosted.RegisterRoutes(admin, d.Registries)
	}

	// Removes pending hosted-Terraform version rows that crashed uploads left
	// behind. No entitlement check.
	registerPendingReaper(jobRegistry, terraformReaperArgs{}, terraformReaperSpec,
		[]pendingreaper.Source{terraformReaperSource("module", terraformModules), terraformReaperSource("provider", terraformProviders)},
		gateway.TenantStorage, auditLogger, cfg.TerraformPendingGrace, cfg.TerraformReaperInterval, providers.MeterProvider)
	extendTerraformRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		terraformHosted.RegisterRoutes(admin, d.Registries)
	}

	// A tenant's own published Composer packages. The admin upload checks
	// the hosted-registry entitlement per request. Composer has no public
	// write protocol, so the write side is an admin-API route.
	composerHosted := &composerhosted.Handler{
		Store:          composerPackages,
		Gateway:        gateway,
		Usage:          usageStore,
		Governance:     hosted.NewDefault(auditLogger, usageStore, nil),
		Entitlement:    entitlementChecker,
		Reservations:   reservationStore,
		EverHosted:     mirrorDenier,
		Guardrail:      guardrail,
		MaxUploadBytes: cfg.PublishLimits.Composer,
		BaseURL:        publicBaseURL,
	}
	hostedReg.add(registries.Composer, composerHosted)
	extendComposerRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		composerHosted.RegisterRoutes(admin, d.Registries)
	}

	// Removes pending hosted-Composer version rows that crashed uploads left
	// behind. No entitlement check.
	registerPendingReaper(jobRegistry, composerReaperArgs{}, composerReaperSpec, []pendingreaper.Source{composerReaperSource(composerPackages)},
		gateway.TenantStorage, auditLogger, cfg.ComposerPendingGrace, cfg.ComposerReaperInterval, providers.MeterProvider)

	// A tenant's own hosted RPM registries. Uploads and signature
	// activation check the hosted-registry entitlement per request; reads
	// never do. yum and dnf have no public write protocol, so the write side
	// is an admin-API route.
	rpmHosted := &rpmhosted.Handler{
		Store:          rpmPackages,
		Gateway:        gateway,
		Usage:          usageStore,
		Keys:           signingkeyspg.New(database),
		Entitlement:    entitlementChecker,
		Governance:     hosted.NewDefault(auditLogger, usageStore, nil),
		Reservations:   reservationStore,
		EverHosted:     mirrorDenier,
		Guardrail:      guardrail,
		MaxUploadBytes: cfg.PublishLimits.RPM,
	}
	hostedReg.add(registries.RPM, rpmHosted)

	// Removes pending hosted-RPM package rows that crashed uploads left
	// behind. No entitlement check.
	registerPendingReaper(jobRegistry, rpmReaperArgs{}, rpmReaperSpec, []pendingreaper.Source{rpmReaperSource(rpmPackages)},
		gateway.TenantStorage, auditLogger, cfg.RPMPendingGrace, cfg.RPMReaperInterval, providers.MeterProvider)
	extendRPMRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		rpmHosted.RegisterRoutes(admin, d.Registries)
	}

	// A tenant's own hosted apt registries. Uploads and signature activation
	// check the hosted-registry entitlement per request; reads never do. apt
	// has no push protocol, so the write side is an admin-API route.
	aptHosted := &apthosted.Handler{
		Store:          aptPackages,
		Gateway:        gateway,
		Usage:          usageStore,
		Keys:           signingkeyspg.New(database),
		Entitlement:    entitlementChecker,
		Governance:     hosted.NewDefault(auditLogger, usageStore, nil),
		Reservations:   reservationStore,
		EverHosted:     mirrorDenier,
		Guardrail:      guardrail,
		MaxUploadBytes: cfg.PublishLimits.Apt,
	}
	hostedReg.add(registries.Apt, aptHosted)

	// Deletes the .deb files of hosted apt registries that no package
	// references. No entitlement check.
	newAptReaperExtension(jobRegistry, aptPackages, gateway.TenantStorage, auditLogger, cfg.AptPoolGrace, cfg.AptReaperInterval, providers.MeterProvider)
	extendAptRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		aptHosted.RegisterRoutes(admin, d.Registries)
	}

	// A tenant's own hosted apk registries. Uploads and signature activation
	// check the hosted-registry entitlement per request; reads never do. apk
	// has no push protocol, so the write side is an admin-API route.
	apkHosted := &apkhosted.Handler{
		Store:          apkPackages,
		Gateway:        gateway,
		Usage:          usageStore,
		Keys:           signingkeyspg.New(database),
		Entitlement:    entitlementChecker,
		Governance:     hosted.NewDefault(auditLogger, usageStore, nil),
		Reservations:   reservationStore,
		EverHosted:     mirrorDenier,
		Guardrail:      guardrail,
		MaxUploadBytes: cfg.PublishLimits.Apk,
	}
	hostedReg.add(registries.Apk, apkHosted)

	// Deletes the .apk files of hosted apk registries that no package
	// references. No entitlement check.
	newApkReaperExtension(jobRegistry, apkPackages, gateway.TenantStorage, auditLogger, cfg.ApkPoolGrace, cfg.ApkReaperInterval, providers.MeterProvider)
	extendApkRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		apkHosted.RegisterRoutes(admin, d.Registries)
	}

	// A tenant's own pushed gems. Pushes check the hosted-registry
	// entitlement per request. `gem push` is a real client protocol, so
	// there are no admin routes to extend.
	rubygemsHosted := &rubygemshosted.Handler{
		Store:        rubygemsPackages,
		Gateway:      gateway,
		Usage:        usageStore,
		Entitlement:  entitlementChecker,
		Governance:   hosted.NewDefault(auditLogger, usageStore, nil),
		Reservations: reservationStore,
		EverHosted:   mirrorDenier,
		Guardrail:    guardrail,
		MaxPushBytes: cfg.PublishLimits.RubyGems,
	}
	hostedReg.add(registries.RubyGems, rubygemsHosted)

	// A hosted ecosystem left out of the lookups or the guardrail would be
	// silently skipped by both; refuse to serve instead.
	if err := verifyHosted(hostedReg, guardrail); err != nil {
		log.Fatalf("%v", err)
	}
	extendRubyGemsRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		rubygemsHosted.RegisterRoutes(admin, d.Registries)
	}

	// entitlementChecker (what this deployment is actually licensed for)
	// was already resolved and verified at the very top of Run — see the
	// comment there and the licensing design.

	// The profile chain GitHub's resolver heads; the edition's own resolvers
	// (enterprise SSO's) follow. See api.ProfileResolvers's doc for why
	// chaining rather than either/or is correct here.
	profileResolver := api.ProfileResolvers{githubProfileResolver}
	profileResolver = append(profileResolver, ext.ProfileResolvers...)

	// The edition's governance checker is wrapped in
	// cache.NewCachedBlocklistChecker rather than set directly on the
	// gateway — see the 2026-09-22 performance audit Finding 1: an
	// uncached Gateway.Blocklist pays a real Postgres round trip on every
	// single fetch, hit or miss. The cache is then threaded back into the
	// edition's route builder as the admin routes' invalidator, so a manual
	// SetOverride/ClearOverride takes effect on the very next fetch instead
	// of waiting out the cache's TTL. A nil ext.Blocklist (the OSS edition)
	// leaves gateway.Blocklist and the routes unset — the "unset means off"
	// contract Gateway.checkBlocklist already relies on.
	var extendArtifactGovernanceRoutes RouteFunc
	if ext.Blocklist != nil {
		cachedBlocklistChecker := cache.NewCachedBlocklistChecker(ext.Blocklist)
		gateway.Blocklist = cachedBlocklistChecker
		invalidationHub.SetBlocklist(cachedBlocklistChecker)
		// Manual overrides invalidate through the hub as well, so they reach
		// every instance, not only the one that handled the admin request.
		if ext.BlocklistRoutes != nil {
			extendArtifactGovernanceRoutes = ext.BlocklistRoutes(invalidationHub)
		}
	}

	// Every gate refusal is indexed, since a refused pull never reaches the
	// catalog.
	blockedArtifacts := blockindexpg.New(database)
	refusalRecorder := blockindex.NewRecorder(blockedArtifacts, logger)
	gateway.Refusals = refusalRecorder
	// Not derived from the signal context: refusals recorded while the
	// listeners drain must be flushed after them, by the defer below.
	recorderCtx, stopRecorder := context.WithCancel(context.Background())
	recorderDone := make(chan struct{})
	go func() {
		defer close(recorderDone)
		refusalRecorder.Run(recorderCtx)
	}()
	defer func() {
		stopRecorder()
		flushCtx, cancel := clock.Ctx(flushFloor)
		defer cancel()
		closeWithin(flushCtx, "refusal recorder final flush", func() error { <-recorderDone; return nil })
	}()
	// Registered after the recorder's defer and before the job client's, so on
	// the way out the job client stops first (and starts no more detached work),
	// then the work still running is waited for, then the recorder flushes what
	// that work recorded.
	defer func() {
		drainCtx, cancel := clock.Ctx(flushFloor)
		defer cancel()
		_ = detached.Wait(drainCtx) // Wait logs the names of what it gave up on
	}()
	// The governance, reputation and signature checkers re-evaluate open
	// entries in an edition that has them; the OSS edition only resolves aged
	// entries and prunes.
	var recheckers blockindex.Recheckers
	for _, c := range []any{ext.Blocklist, gateway.Reputation, gateway.Signature, gateway.Attestation} {
		if rc, ok := c.(blockindex.Rechecker); ok {
			recheckers = append(recheckers, rc)
		}
	}
	var blockRechecker blockindex.Rechecker
	if len(recheckers) > 0 {
		blockRechecker = recheckers
	}
	newBlockIndexExtension(jobRegistry, blockedArtifacts, blockRechecker, tenancyStore, logger)

	// "Sign in with GitHub" is kurra's OSS-baseline human login — the same
	// in every edition, nil until
	// KURRA_GITHUB_CLIENT_ID/_SECRET are set. New accounts join only through
	// an invite or a KURRA_GITHUB_JOIN_* rule; KURRA_GITHUB_DEFAULT_TENANT_ID
	// is optional — left unset, a join rule uses the seeded tenant in a
	// single-tenant (OSS) deployment; see resolveDefaultTenant and
	// newGitHubAuthExtension.
	githubAuth := newGitHubAuthExtension(ctx, cfg, baseURL, database, sessionStore, tenancyStore, orgStore, auditLogger, providers.TracerProvider)
	if githubAuth != nil {
		githubAuth.SeedRegistries = func(ctx context.Context, tenantID string) {
			if _, err := registries.EnsureSeedMirrors(ctx, registryStore, tenantID); err != nil {
				slog.ErrorContext(ctx, "seed default registries for new tenant", "tenant_id", tenantID, "error", err)
			}
		}
		if ext.SSOProfile != nil {
			githubAuth.SSOLinked = func(ctx context.Context, userID string) (bool, error) {
				_, linked, err := ext.SSOProfile.ResolveProfile(ctx, userID)
				return linked, err
			}
		}
	}

	// The static-credential dev-only login endpoint (Playwright e2e) is
	// physically absent unless this binary was built with `-tags
	// devlogin` — see newDevLoginExtension's _enabled.go/_disabled.go
	// pair and internal/devlogin's package doc. nil in every other
	// build.
	devLoginRoutes := newDevLoginExtension(ctx, database, sessionStore, tenancyStore, auditLogger, providers.TracerProvider, cfg.SessionMaxLifetime, cfg.SessionIdleTimeout)

	// Gateway.Scanner/Gateway.Policy are left unset: no real scan.Scanner
	// ships yet (Phase 2, see the product scope doc), so this is the seam only
	// — the gate is a no-op until one is wired in.

	// Last job extension: build the one shared client every extension above
	// registered on, run the BeforeStart hooks, and start it.
	jobClient, err := jobRegistry.Build(ctx, jobqueuePool, providers.TracerProvider, logger, jobqueue.Options{
		CompletedJobRetention: cfg.JobsCompletedRetention,
		SoftStopTimeout:       softStopTimeout(cfg.ShutdownTimeout),
	})
	if err != nil {
		log.Fatalf("build job queue client: %v", err)
	}
	// Started just before the listeners (below), once everything a job can
	// reach is wired. Stop on a client that never started returns nil.
	defer func() {
		stopCtx, cancel := clock.CtxBefore(stopMargin, flushFloor)
		defer cancel()
		if err := jobClient.Stop(stopCtx); err != nil {
			slog.Error("job queue client stop timed out", "err", err)
		}
	}()

	// rateLimitRejections backs internal/api's checkTenantRateLimit — see
	// its doc. Instrument construction only errors on a malformed name/
	// unit, never at runtime, so a real error here is a programmer error,
	// not an operational one — same posture the rest of this file gives
	// startup failures.
	rateLimitRejections, err := providers.MeterProvider.Meter("kurra/api").Int64Counter(
		"ratelimit.rejections",
		metric.WithDescription("Requests rejected by tenant-inbound rate limiting"),
	)
	if err != nil {
		log.Fatalf("build ratelimit.rejections counter: %v", err)
	}

	// The web console is always served at /dashboard/. web.Dist is rooted
	// at "dist-app" (the directory the //go:embed directive names);
	// api.Deps.WebUI wants its contents, so this fs.Sub's one level down.
	webUI, err := fs.Sub(web.Dist, "dist-app")
	if err != nil {
		log.Fatalf("mount web console assets: %v", err)
	}

	// The admin routes the hosted ecosystems and the edition add. The
	// edition's billing routes replace the "not available" answer the OSS
	// edition gives.
	billingRoutes := ext.Billing
	if billingRoutes == nil {
		billingRoutes = func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			api.RegisterBillingNotAvailable(admin, d)
		}
	}
	extendRoutes := []RouteFunc{
		extendHelmRoutes,
		extendMavenRoutes,
		extendPyPIRoutes,
		extendCargoRoutes,
		extendNuGetRoutes,
		extendRubyGemsRoutes,
		extendGoModuleRoutes,
		extendTerraformRoutes,
		extendOCIRoutes,
		extendComposerRoutes,
		extendRPMRoutes,
		extendAptRoutes,
		extendApkRoutes,
		extendArtifactGovernanceRoutes,
		billingRoutes,
		ext.TelemetryIngest,
	}
	extendRoutes = append(extendRoutes, ext.Routes...)

	// ready backs GET /readyz; the shutdown branch below flips it first.
	ready := newReadiness(database)

	deps := api.Deps{
		Registry:              reg,
		UpstreamHTTPClient:    upstreamHTTPClient,
		Gateway:               gateway,
		Tokens:                tokenStore,
		ServicePrincipals:     authStore,
		Tenancy:               tenancyStore,
		Org:                   orgStore,
		UpstreamCredentials:   upstreamCredStore,
		Registries:            registryStore,
		RegistryInvalidator:   registryResolver,
		RegistryResolver:      registryResolver,
		BaseURL:               publicBaseURL,
		Reservations:          reservationStore,
		EverHosted:            everHostedStore,
		EverHostedPurgeCheck:  hostedReg.purge,
		ShadowOverrides:       shadowOverrideStore,
		Guardrail:             guardrail,
		HostedNameFinders:     hostedReg.names,
		DenyInvalidator:       mirrorDenier,
		MirrorDenier:          mirrorDenier,
		OAuthCodes:            oauthcodepg.New(database),
		SigningKeys:           signingkeyspg.New(database),
		OCILineage:            signaturepg.NewLineage(database),
		Tombstones:            tombstonespg.New(database),
		RegistryContent:       gateway.TenantStorage,
		RegistryPurgeHooks:    registryPurgeHooks,
		TenantPurgeStart:      tenantPurgeStart,
		Usage:                 usageStore,
		Catalog:               catalogStore,
		OCIImages:             ociImageStore,
		OCIHostedImages:       ociimagehostedpg.New(database, gateway.TenantStorage),
		Advisory:              advisoryResolver,
		OSV:                   osvStore,
		TerraformAttestations: terraformAttestationStore,
		Provenance:            ext.Provenance,

		TerraformAttestationRecorder: terraformAttestationStore,

		// RBAC/PermissionResolver back the fine-grained permission
		// engine — see internal/rbac.
		RBAC:               rbacStore,
		PermissionResolver: permissionResolver,

		// Blocklist is the same nil-until-licensed governance checker
		// wired into gateway.Blocklist below — reused here for the
		// detail endpoint's read-only status display rather than a
		// second enterprise-specific interface.
		Blocklist: gateway.Blocklist,
		// Settings and block-decision caches are told when settings are
		// written, here and on every other instance.
		SettingsInvalidator: invalidationHub,

		HelmHosted:       helmHosted,
		NpmHosted:        npmHosted,
		MavenHosted:      mavenHosted,
		NuGetHosted:      nugetHosted,
		CargoHosted:      cargoHosted,
		PyPIHosted:       pypiHosted,
		GoModuleHosted:   goModuleHosted,
		TerraformHosted:  terraformHosted,
		OCIHosted:        ociHosted,
		ComposerHosted:   composerHosted,
		RPMHosted:        rpmHosted,
		AptHosted:        aptHosted,
		ApkHosted:        apkHosted,
		RubyGemsHosted:   rubygemsHosted,
		RubyGemsVersions: api.NewRubyGemsVersionsCache(2*time.Minute, 32),
		GitHubAuth:       githubAuth,
		Sessions:         sessionStore,
		Audit:            auditLogger,
		AuditStore:       auditpg.New(database),
		DevLoginRoutes:   devLoginRoutes,

		// createTenantSessionHandler's defaults for a switched-to
		// session — the same values githubauth.Handler.signIn already
		// uses, sourced from cfg directly since that handler isn't a
		// githubauth.Handler method.
		SessionMaxLifetime: cfg.SessionMaxLifetime,
		TrustedProxies:     cfg.TrustedProxies,
		SessionIdleTimeout: cfg.SessionIdleTimeout,

		// Constructed above, shared with the edition's audit export.
		Profile:    profileResolver,
		SSOProfile: ext.SSOProfile,
		WebUI:      webUI,

		ExtendRoutes: composeExtendRoutes(extendRoutes...),

		Buckets:                 bucketStore,
		BucketCache:             bucketResolver,
		BucketTester:            bucketTester,
		TenantContent:           catalogStore,
		MirrorCache:             catalogStore,
		MirrorUpstreamChanged:   ext.MirrorUpstreamChanged,
		AWSAssumerRoleARN:       cfg.AWSAssumerRoleARN,
		PresignTTL:              cfg.PresignTTL,
		RedirectMinBytes:        cfg.RedirectMinBytes,
		AllowHTTPPublicEndpoint: cfg.AllowHTTPPublicEndpoint,
		RegistryBaseDomain:      string(registryBaseDomain),

		// Per-tenant inbound limiting — see internal/api's tenantRateLimit
		// and the architecture doc. Per-tenant policy comes from
		// gateway.Settings (set above); these are only the fallback for a
		// tenant with no override.
		RateLimitTokens:                 rl.TenantTokens,
		RateLimitConcurrency:            rl.TenantConcurrency,
		RateLimitTokensDistributed:      rl.TenantTokensDistributed,
		RateLimitConcurrencyDistributed: rl.TenantConcurrencyDistributed,
		RateLimitDefaultRPS:             cfg.TenantRateLimit,
		RateLimitDefaultBurst:           cfg.TenantRateBurst,
		RateLimitDefaultConcurrency:     cfg.TenantConcurrencyLimit,
		RateLimitRejections:             rateLimitRejections,

		Entitlement:      entitlementChecker,
		Edition:          ed.Name(),
		Jobs:             jobadmin.New(jobClient, jobRegistry, jobqueuePool, ed.Name() == api.EditionSaaS),
		BlockedArtifacts: blockedArtifacts,
		BlockRechecker:   blockRechecker,
		OrgMemberships:   orgMembershipStore,
		UpstreamAccess:   ext.UpstreamAccess,

		TenantRestoreHooks: ext.TenantRestoreHooks,

		TracerProvider: providers.TracerProvider,
		MeterProvider:  providers.MeterProvider,

		Readiness: ready,
	}

	// Every assignment to the gateway has been made by now. Refuse to serve if a
	// control this edition depends on was left out, rather than serve without it.
	requiredControls := append(append([]cache.Control{}, baseRequiredControls...), ext.RequiredControls...)
	if err := verifyControls(gateway, requiredControls); err != nil {
		log.Fatalf("%v", err)
	}
	// Refuse to serve if a dependency the API layer needs was left unset.
	if err := verifyDeps(deps); err != nil {
		log.Fatalf("%v", err)
	}

	// The client's workers can only run once advisoryResolver.OnChange is set
	// and the rest of the wiring above is done. Ending ctx begins a soft stop:
	// running jobs get SoftStopTimeout to finish, in parallel with the listener
	// drain below.
	if err := jobClient.Start(ctx); err != nil {
		slog.Error("start job queue client", "err", err)
		return 1
	}

	tlsEnabled := cfg.TLSCertFile != "" && cfg.TLSKeyFile != ""
	server := &http.Server{Addr: cfg.Addr, Handler: api.NewRouter(deps), ReadHeaderTimeout: readHeaderTimeout}
	serveErr := startServer(server, "kurra", cfg.Environment, tlsEnabled, cfg.TLSCertFile, cfg.TLSKeyFile)
	mainListener := &listener{srv: server, errc: serveErr, forcedMsg: "graceful shutdown timed out, forcing remaining connections closed"}
	listeners := []*listener{mainListener}

	// failServing logs why a serving process must stop, drains every listener
	// started so far and returns the exit code, so a failure never leaves a
	// listener serving while the deferred closes run. exited is the listener
	// whose error the caller already read, if any.
	failServing := func(msg string, err error, exited *listener) int {
		slog.Error(msg, "err", err)
		if exited != nil {
			exited.exited = true
		}
		clock.Deadline()
		stop() // begin the jobs' soft stop now, as a signal would
		listenCtx, cancel := clock.CtxBefore(flushReserve, flushFloor)
		defer cancel()
		shutdownListeners(listenCtx, listeners...)
		return 1
	}

	// registryListener stays nil unless KURRA_REGISTRY_LISTEN_ADDR is set: the
	// listener for hostname-addressed registries
	// (<slug>.<KURRA_REGISTRY_BASE_DOMAIN>).
	var registryListener *listener
	// Terraform, Docker and OCI Helm registries are addressed by hostname, so
	// the listener is the only way to reach them.
	hostlistener.RegisterHostnameHandler(registries.Terraform, func(hostlistener.Env) http.Handler {
		return api.NewTerraformHostHandler(deps)
	})
	hostlistener.RegisterHostnameHandler(registries.Docker, func(hostlistener.Env) http.Handler {
		return api.NewOCIHostHandler(deps)
	})
	hostlistener.RegisterHostnameHandler(registries.Helm, func(hostlistener.Env) http.Handler {
		return api.NewOCIHostHandler(deps)
	})
	if cfg.RegistryListenAddr != "" {
		registryCfg := hostlistener.Config{
			Addr: cfg.RegistryListenAddr, BaseDomain: registryBaseDomain, Resolver: registryResolver,
			TLSCertFile: cfg.RegistryTLSCertFile, TLSKeyFile: cfg.RegistryTLSKeyFile,
		}
		registryServer, err := hostlistener.New(registryCfg)
		if err != nil {
			return failServing("registry listener", err, nil)
		}
		registryListener = &listener{
			srv:       registryServer,
			errc:      startServer(registryServer, "kurra-registry", cfg.Environment, registryCfg.TLS(), registryCfg.TLSCertFile, registryCfg.TLSKeyFile),
			forcedMsg: "registry listener shutdown timed out, forcing remaining connections closed",
		}
		listeners = append(listeners, registryListener)
	}

	// metricsListener stays nil unless KURRA_METRICS_ADDR is set — see
	// Config.MetricsAddr's doc comment. Same off-by-default, the same
	// optional-listener pattern as the registry listener above; this one always
	// serves the same handler (observability.NewDebugMux) regardless of Host,
	// since it's not multiplexing anything Host-based.
	var metricsListener *listener
	if cfg.MetricsAddr != "" {
		warnIfExposed("metrics", cfg.MetricsAddr)
		metricsServer := &http.Server{Addr: cfg.MetricsAddr, Handler: observability.NewDebugMux(providers), ReadHeaderTimeout: readHeaderTimeout}
		metricsListener = &listener{
			srv:       metricsServer,
			errc:      startServer(metricsServer, "kurra-metrics", cfg.Environment, false, "", ""),
			forcedMsg: "metrics listener shutdown timed out, forcing remaining connections closed",
		}
		listeners = append(listeners, metricsListener)
	}

	// riverUIListener stays nil unless KURRA_RIVERUI_ADDR is set — see
	// Config.RiverUIAddr's doc comment. Deliberately no auth wrapper:
	// local-testing scaffolding, revisit before this goes anywhere near a
	// shared/production deployment (see the SBOM design).
	var riverUIListener *listener
	if cfg.RiverUIAddr != "" {
		warnIfExposed("riverui", cfg.RiverUIAddr)
		riverUIClient, err := jobqueue.New(jobqueuePool, river.NewWorkers(), nil, providers.TracerProvider, logger, nil)
		if err != nil {
			return failServing("build job queue client for riverui", err, nil)
		}
		riverUIHandler, err := riverui.NewHandler(&riverui.HandlerOpts{
			Endpoints: riverui.NewEndpoints(riverUIClient, nil),
			Logger:    logger,
		})
		if err != nil {
			return failServing("build riverui handler", err, nil)
		}
		if err := riverUIHandler.Start(ctx); err != nil {
			return failServing("start riverui handler", err, nil)
		}
		riverUIServer := &http.Server{Addr: cfg.RiverUIAddr, Handler: riverUIHandler, ReadHeaderTimeout: readHeaderTimeout}
		riverUIListener = &listener{
			srv:       riverUIServer,
			errc:      startServer(riverUIServer, "kurra-riverui", cfg.Environment, false, "", ""),
			forcedMsg: "riverui listener shutdown timed out, forcing remaining connections closed",
		}
		listeners = append(listeners, riverUIListener)
	}

	recordLifecycle(ctx, auditLogger, audit.ActionSystemStart, version)

	select {
	case err := <-mainListener.done():
		if err != nil {
			return failServing("serve", err, mainListener)
		}
	case err := <-registryListener.done(): // nil channel when the registry listener isn't running — this case never fires
		if err != nil {
			return failServing("serve (registry)", err, registryListener)
		}
	case err := <-metricsListener.done(): // nil channel when the metrics listener isn't running — this case never fires
		if err != nil {
			return failServing("serve (metrics)", err, metricsListener)
		}
	case err := <-riverUIListener.done(): // nil channel when the riverui listener isn't running — this case never fires
		if err != nil {
			return failServing("serve (riverui)", err, riverUIListener)
		}
	case <-ctx.Done():
		// /readyz answers 503 from here on, before any listener stops.
		ready.beginDrain()
		stop() // restore default signal handling — a second SIGINT/SIGTERM forces an immediate exit rather than waiting out the drain below.
		clock.Deadline()
		slog.Info("shutdown signal received, draining in-flight requests", "timeout", cfg.ShutdownTimeout)

		listenCtx, cancel := clock.CtxBefore(flushReserve, flushFloor)
		defer cancel()
		if shutdownListeners(listenCtx, listeners...) {
			slog.Info("kurra stopped cleanly")
		}

		recordLifecycle(ctx, auditLogger, audit.ActionSystemStop, version)
	}
	return 0
}

// startServer runs server in a background goroutine — TLS if certFile/
// keyFile are both non-empty — and returns a channel that receives exactly
// once: nil after a clean Shutdown/Close, or the real listen error
// otherwise. name is only for the startup log line.
func startServer(server *http.Server, name, env string, tls bool, certFile, keyFile string) chan error {
	errCh := make(chan error, 1)
	go func() {
		slog.Info("starting "+name, "addr", server.Addr, "env", env, "tls", tls)
		var err error
		if tls {
			err = server.ListenAndServeTLS(certFile, keyFile)
		} else {
			err = server.ListenAndServe()
		}
		// ErrServerClosed is Shutdown's/Close's normal signal that the
		// listener is done, not a real failure.
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()
	return errCh
}

// seededTenantSlug is the slug bootstrap gives the tenant it creates on
// first run — resolveDefaultTenant (github_auth.go) looks it up
// by this slug to find the tenant GitHub join rules admit into in a
// single-tenant (OSS) deployment, without an operator having to configure
// KURRA_GITHUB_DEFAULT_TENANT_ID to a generated id.
const seededTenantSlug = "default"

// bootstrap creates a default organization/tenant/admin token on first run
// against an empty database. See the architecture doc.
//
// The organization starts with no owner, since no human exists yet. The
// bootstrap token's one org-level power is adding the first owner, only
// while there is none (see internal/api's createOrgMembershipHandler).
//
// The minted token is never logged — only its plaintext is written to
// tokenFile (mode 0600, mirroring cmd/devseed's own tokenFilePath
// convention), and it carries ttl as a hard expiry (via auth.TokenExpirer,
// falling back to a never-expiring token if tokenStore doesn't implement
// it — shouldn't happen for any real TokenStore, but bootstrap must not
// fail outright over it). The TTL is a backstop, not the primary
// lifecycle: internal/auth.instrumentedTokenStore's CreateToken/
// CreateTokenWithExpiry auto-revoke this token the moment a real,
// attributed admin token is created for the same tenant — see that
// file's own doc. An admin who only ever arrives via a membership grant
// (GitHub OAuth invite, never mints a token) doesn't trigger that
// earlier path, so the TTL is what eventually closes this credential in
// that case; see cmd/bootstrapreset for recovering if it lapses before a
// real admin exists.
func bootstrap(ctx context.Context, orgStore org.Store, tenancyStore tenancy.Store, tokenStore auth.TokenStore, tokenFile string, ttl time.Duration) error {
	count, err := tenancyStore.CountTenants(ctx)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	// The token's plaintext has one sink; prove it is writable before any row
	// that depends on that token exists.
	if err := auth.PrepareTokenFile(tokenFile); err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	}
	const recoveryHint = "the organization and tenant may exist; mint a new token with /bootstrapreset"

	organization, err := orgStore.CreateOrganization(ctx, "Default")
	if err != nil {
		return err
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Default", seededTenantSlug)
	if err != nil {
		return fmt.Errorf("bootstrap: create tenant: %w (%s)", err, recoveryHint)
	}

	expiresAt := time.Now().Add(ttl)
	var token auth.Token
	if expirer, ok := tokenStore.(auth.TokenExpirer); ok {
		token, err = expirer.CreateTokenWithExpiry(ctx, tenant.ID, auth.BootstrapTokenName, tenancy.RoleAdmin, "", expiresAt)
	} else {
		token, err = tokenStore.CreateToken(ctx, tenant.ID, auth.BootstrapTokenName, tenancy.RoleAdmin, "")
	}
	if err != nil {
		return fmt.Errorf("bootstrap: create admin token: %w (%s)", err, recoveryHint)
	}

	if err := os.WriteFile(tokenFile, []byte(token.Plaintext), 0o600); err != nil {
		return fmt.Errorf("bootstrap: write admin token to %s: %w (%s)", tokenFile, err, recoveryHint)
	}

	slog.Info("bootstrapped default organization/tenant — one-time admin token written to disk, expires if unused",
		"organization_id", organization.ID,
		"tenant_id", tenant.ID,
		"token_file", tokenFile,
		"expires_at", expiresAt,
	)
	return nil
}
