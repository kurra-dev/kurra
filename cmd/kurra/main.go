// Command kurra runs the kurra API server. See the architecture doc.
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
// @tag.description			Unauthenticated liveness probe. The only endpoint safe to point a load balancer or uptime check at.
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
// @tag.name					advisory-quarantine
// @tag.description			Automatic quarantine verdicts for packages with known advisories.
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
// @tag.name					osv-sync
// @tag.description			Proactive, per-ecosystem OSV advisory sync.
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
// @tag.name					composer
// @tag.description			Composer/Packagist protocol: `packages.json`, the v2 `p2/{vendor}/{package}.json` provider index, and dist downloads (often third-party, e.g. GitHub) proxied from a configured, tenant-specific Composer upstream.
// @tag.name					rpm
// @tag.description			yum/dnf repository layout: `repodata/repomd.xml` and its indexed files, plus `.rpm` downloads, proxied from a configured, tenant-specific RPM upstream.
// @tag.name					rubygems
// @tag.description			RubyGems compact-index protocol under `/rubygems/{slug}/`: `versions`, `names`, per-gem `info/{name}` and `.gem` downloads, served by a mirror of rubygems.org or a hosted registry, plus `gem push`, yank and un-yank on hosted registries.
// @tag.name					helm-classic
// @tag.description			The classic chart repository of a hosted Helm registry under `/helm/{slug}/`: `index.yaml`, chart and provenance downloads, and the ChartMuseum-style upload and delete. `helm push` and `helm pull oci://` use the OCI routes on the registry's hostname instead.
// @tag.name					oci-distribution-spec
// @tag.description			OCI Distribution Spec: hosted and mirror Docker and Helm registries, served on their registry hostname (`<slug>.<registry base domain>`), plus pull-through Helm mirrors on per-tenant hostnames. Never on kurra's own host.
// @tag.name					terraform
// @tag.description			Terraform registry protocol: service discovery, module and provider version listings and downloads, and the login OAuth flow `terraform login` drives. Registries are addressed by hostname, `<slug>.<registry base domain>`: the registry protocol routes are served on that host, and only the login endpoints stay on the API host.
// @x-tagGroups				[{"name":"Sign-in and status","tags":["auth","oauth","health"]},{"name":"Kurra API","tags":["me","organizations","tenants","users","tokens","upstreams","credentials","storage","artifacts","security","audit","permissions"]},{"name":"Kurra Enterprise API","tags":["sso","custom-roles","memberships","governance","provenance","license-policy","advisory-quarantine","sbom","network-allowlist","access-control","billing","publish","osv-sync","audit-export"]},{"name":"Package ecosystem endpoints","tags":["npm","pypi","maven","nuget","go","cargo","apt","composer","rpm","rubygems","helm-classic","oci-distribution-spec","terraform"]}]
//
// @securityDefinitions.basic	BasicAuth
//
// @securityDefinitions.apikey	BearerAuth
// @in							header
// @name						Authorization
// @description				`Bearer <token>`, kurra's own API token, minted via the admin API.
package main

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

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/gin-gonic/gin"
	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/metric"

	"github.com/uptrace/bun/extra/bunotel"

	"riverqueue.com/riverui"

	"github.com/kurra-dev/kurra/internal/advisory"
	advisorypg "github.com/kurra-dev/kurra/internal/advisory/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/apthosted"
	"github.com/kurra-dev/kurra/internal/aptpackage"
	aptpackagepg "github.com/kurra-dev/kurra/internal/aptpackage/postgres"
	aptupstreampg "github.com/kurra-dev/kurra/internal/aptupstream/postgres"
	"github.com/kurra-dev/kurra/internal/audit"
	auditpg "github.com/kurra-dev/kurra/internal/audit/postgres"
	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/bucket"
	bucketpg "github.com/kurra-dev/kurra/internal/bucket/postgres"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/cargohosted"
	"github.com/kurra-dev/kurra/internal/cargopackage"
	cargopackagepg "github.com/kurra-dev/kurra/internal/cargopackage/postgres"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/composerhosted"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	composerpackagepg "github.com/kurra-dev/kurra/internal/composerpackage/postgres"
	composerupstreampg "github.com/kurra-dev/kurra/internal/composerupstream/postgres"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/credential"
	credentialpg "github.com/kurra-dev/kurra/internal/credential/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/gomodhosted"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	gomodpackagepg "github.com/kurra-dev/kurra/internal/gomodpackage/postgres"
	"github.com/kurra-dev/kurra/internal/helmhosted"
	helmhostedpg "github.com/kurra-dev/kurra/internal/helmhosted/postgres"
	"github.com/kurra-dev/kurra/internal/hosted"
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
	"github.com/kurra-dev/kurra/internal/observability"
	"github.com/kurra-dev/kurra/internal/ocihosted"
	ociimagepg "github.com/kurra-dev/kurra/internal/ociimage/postgres"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	ociregistrypg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
	"github.com/kurra-dev/kurra/internal/org"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	osvpg "github.com/kurra-dev/kurra/internal/osv/postgres"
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
	rpmupstreampg "github.com/kurra-dev/kurra/internal/rpmupstream/postgres"
	"github.com/kurra-dev/kurra/internal/rubygemshosted"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	rubygemspackagepg "github.com/kurra-dev/kurra/internal/rubygemspackage/postgres"
	"github.com/kurra-dev/kurra/internal/session"
	signingkeyspg "github.com/kurra-dev/kurra/internal/signingkeys/postgres"
	"github.com/kurra-dev/kurra/internal/storage"
	storages3 "github.com/kurra-dev/kurra/internal/storage/s3"
	"github.com/kurra-dev/kurra/internal/telemetry"
	telemetrypg "github.com/kurra-dev/kurra/internal/telemetry/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/terraformhosted"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	terraformpackagepg "github.com/kurra-dev/kurra/internal/terraformpackage/postgres"
	terraformreaper "github.com/kurra-dev/kurra/internal/terraformpackage/reaper"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
	upstreampg "github.com/kurra-dev/kurra/internal/upstream/postgres"
	upstreamcredpg "github.com/kurra-dev/kurra/internal/upstreamcred/postgres"
	usagepg "github.com/kurra-dev/kurra/internal/usage/postgres"
	"github.com/kurra-dev/kurra/web"
	webnew "github.com/kurra-dev/kurra/web-new"
)

// shutdownTimeout bounds how long a SIGINT/SIGTERM waits for in-flight
// requests to drain before the listener is forced closed. Comfortably
// above any single upstream fetch kurra itself is likely to be
// mid-way through (see internal/cache's rate limiter/timeouts), short
// enough that an orchestrator's own termination grace period (Kubernetes'
// default is 30s) doesn't get eaten entirely by kurra waiting on its
// own drain.
const shutdownTimeout = 20 * time.Second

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

func main() {
	cfg := config.Load()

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

	// auditLogger only wraps logger — no DB or other dependency — so it's
	// built this early specifically to give the license check below a
	// durable record of every license decision kurra makes, not just a
	// startup log line an operator may never look at. See
	// the licensing design's "Defensive mechanisms" section. Originally
	// constructed much later in this function (see
	// the session auth design D10 for why it exists at all); moving
	// it up cost nothing.
	//
	// Constructed with a nil audit.Store here: there is no database
	// connection yet at this point in main, so newEntitlementChecker's
	// license.reject/license.verify events below can only go to stdout —
	// unavoidable, since Postgres itself doesn't exist yet to write a
	// durable record into. auditLogger is reassigned below, once
	// database is connected and migrated, to a Logger that does write
	// through to audit_events — every later use (verifyLicensePostDB
	// onward) gets the durable sink.
	auditLogger := audit.NewLogger(logger, nil)

	// License verification is one of the very first things this process
	// does — before observability, before the database, before anything
	// a bad license would otherwise leave half-initialized. entitlement.Static{}
	// in the OSS build (nothing to check, never fails); in the enterprise
	// build, a *configured* license that's missing/corrupt/expired/
	// unverifiable exits here rather than degrading — see
	// newEntitlementChecker's _oss.go/_enterprise.go twins and
	// the licensing design. The two checks that need a real database
	// (clock-rollback detection, cached revocation status) can't run this
	// early — see verifyLicensePostDB, called right after db.Migrate below.
	entitlementChecker := newEntitlementChecker(ctx, cfg, auditLogger)

	// Tracing/metrics providers — both genuine no-ops (see
	// observability.Setup) unless KURRA_TRACING_ENABLED/KURRA_METRICS_ADDR
	// are set, so every instrumented call site everywhere below is
	// unconditional and free in that case. Built before db.Connect so the
	// bunotel query hook just below can use it immediately.
	providers, shutdownObservability, err := observability.Setup(ctx, observability.Config{
		ServiceName:    "kurra",
		ServiceVersion: "dev", // no ldflags version-stamping in make/Makefile.build.mk yet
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
		if err := shutdownObservability(context.Background()); err != nil {
			slog.Error("shut down observability providers", "err", err)
		}
	}()

	database, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect database: %v", err)
	}
	defer func() { _ = database.Close() }()

	// internal/jobqueue (River) gets its own pgx pool rather than reusing
	// database's *sql.DB above — see db.ConnectPGX's doc for why.
	jobqueuePool, err := db.ConnectPGX(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect job queue database: %v", err)
	}
	defer jobqueuePool.Close()
	// bunotel is bun's own OTel integration (same maintainers) — every
	// query gets a span + duration histogram, and (via its Init hook)
	// connection-pool stats. A genuine no-op when tracing/metrics are
	// both disabled, same posture as everything else built on providers.
	database.AddQueryHook(bunotel.NewQueryHook(
		bunotel.WithDBName("kurra"),
		bunotel.WithTracerProvider(providers.TracerProvider),
		bunotel.WithMeterProvider(providers.MeterProvider),
	))

	registerEnterpriseMigrations()
	registerSaaSMigrations()
	if err := db.Migrate(ctx, database); err != nil {
		log.Fatalf("migrate database: %v", err)
	}

	// Now that audit_events exists, upgrade auditLogger (built nil-store
	// near the top of main, before database was connected) to one that
	// durably persists every subsequent Record call — see that
	// construction's own comment for why it couldn't just start this way.
	auditLogger = audit.NewLogger(logger, auditpg.New(database))

	// The two license checks that need a real database — clock-rollback
	// detection and the cached revocation status — run here, right after
	// the schema they depend on (license_state) exists. A no-op in the
	// OSS build and whenever entitlementChecker has no license loaded.
	// Exits the process on failure, same as the pre-DB check above. See
	// verifyLicensePostDB's doc and the licensing design.
	verifyLicensePostDB(ctx, database, entitlementChecker, auditLogger)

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

	// The deployment-default blob store: always S3-compatible (local
	// rustfs, or a single self-hosted bucket) — KURRA_S3_BUCKET is
	// required. A tenant with their own bucket configured (see
	// internal/bucket) uses that instead, resolved per request; this is
	// only what's used when a tenant hasn't configured one, or as the
	// whole deployment's blob store when no tenant buckets exist at all
	// (the self-hosted/VPC case — see the product scope doc's portability
	// commitment).
	if cfg.S3Bucket == "" {
		log.Fatalf("KURRA_S3_BUCKET is required — kurra has no local-disk storage backend")
	}
	s3Store, err := storages3.New(ctx, storages3.Config{
		Bucket:          cfg.S3Bucket,
		Region:          cfg.S3Region,
		Endpoint:        cfg.S3Endpoint,
		PublicEndpoint:  cfg.S3PublicEndpoint,
		ForcePathStyle:  cfg.S3ForcePathStyle,
		AccessKeyID:     cfg.S3AccessKeyID,
		SecretAccessKey: cfg.S3SecretAccessKey,
		PresignTTL:      cfg.S3PresignTTL,
	})
	if err != nil {
		log.Fatalf("init S3 storage: %v", err)
	}
	defaultStorageInfo := api.DefaultStorageInfo{Kind: "s3", Bucket: cfg.S3Bucket, Endpoint: cfg.S3Endpoint, Region: cfg.S3Region}
	slog.Info("blob storage is S3-compatible", "bucket", cfg.S3Bucket, "endpoint", cfg.S3Endpoint)
	// Wraps the store via the Store interface boundary. Only the shared
	// default store; a tenant's own STS-resolved bucket (internal/bucket)
	// is not instrumented in this pass — see the architecture doc.
	store := storage.NewInstrumentedStore(s3Store, providers.TracerProvider, providers.MeterProvider)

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
	registerEnterpriseFeatures(reg)
	// Docker/OCI + Helm are NOT registered here — a tenant defines its own
	// registries via the admin API, dispatched by hostname at request time
	// (the registry hostname listener for Docker; internal/api's
	// NewHostRouter for Helm), not a fixed set an operator configures at
	// startup.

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
			"may point at loopback/link-local/private addresses; never set this in a real " +
			"multi-tenant deployment (see api.IsSafeUpstreamHost's doc)")
	}

	orgStore := orgpg.New(database)
	// rbacStore is constructed before tenancyStore/tokenStore below: both
	// need it to resolve a `role` request field to a role_id (a system
	// role, or since Phase 4 one of the tenant's own custom roles — see
	// rbac.Store.ResolveRoleForTenant's doc), on top of backing
	// permissionResolver's cache — see the RBAC model review.
	//
	// rbacStore/tokenStore/credentialStore are wrapped in an OpenTelemetry
	// span (rbac.NewInstrumentedStore/auth.NewInstrumentedTokenStore/
	// credential.NewInstrumentedStore) right at construction, same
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
	tokenStore := auth.NewInstrumentedTokenStore(authpg.New(database, rbacStore), providers.TracerProvider, auditLogger)
	usageStore := usagepg.New(database)
	upstreamStore := upstreampg.New(database)
	aptUpstreamStore := aptupstreampg.New(database)
	composerUpstreamStore := composerupstreampg.New(database)
	rpmUpstreamStore := rpmupstreampg.New(database)
	credentialStore := credential.NewInstrumentedStore(credentialpg.New(database), providers.TracerProvider)
	bucketStore := bucketpg.New(database)
	// Set below, only when cfg.AWSAssumerRoleARN is configured — see
	// that block's own comment and bucket.Tester's doc.
	var bucketTester bucket.Tester
	catalogStore := catalogpg.New(database)
	ociImageStore := ociimagepg.New(database)
	permissionResolver := api.NewPermissionResolver(rbacStore, providers.TracerProvider)

	// Run before newGitHubAuthExtension below: on a first run against an
	// empty database, this is what creates the tenant that resolveDefaultTenant
	// (cmd/kurra/github_auth.go) auto-defaults GitHub login to, so it has
	// to exist before that lookup happens rather than after.
	if err := bootstrap(ctx, orgStore, tenancyStore, tokenStore, cfg.BootstrapTokenFile, cfg.BootstrapTokenTTL); err != nil {
		log.Fatalf("bootstrap: %v", err)
	}

	// Gives every existing tenant (the bootstrap one included) its default
	// mirror registries. Idempotent and best-effort, so it runs in the
	// background and a failure never blocks startup.
	go func() {
		created, failed, err := registries.BackfillSeedMirrors(ctx, registryStore)
		if err != nil {
			slog.Error("default registry backfill stopped", "created", created, "failed_tenants", failed, "error", err)
			return
		}
		slog.Info("default registry backfill done", "created", created, "failed_tenants", failed)
	}()

	// auditLogger was already built near the top of main, ahead of the
	// license checks — see the comment there.

	// Product-usage telemetry + (on an enterprise build with a license
	// loaded) revocation checking — one report/response cycle, gated by
	// KURRA_TELEMETRY alone (default enabled). See
	// newTelemetryLicenseHooks's _oss.go/_enterprise.go twins (the only
	// piece that differs by build) and the telemetry design. Never
	// blocks startup or a request on a failed check-in.
	// telemetryCounters is also handed to gateway below, so ecosystem
	// activity recorded on the fetch path reaches this same Reporter.
	telemetryCounters := telemetry.NewInMemoryCounters()
	telemetryLicenseSource, telemetryOnRevocation := newTelemetryLicenseHooks(entitlementChecker, database, auditLogger, logger)
	// A non-nil LicenseSource only ever comes from the enterprise twin —
	// the OSS twin always returns (nil, nil) — so its presence alone
	// tells us which build this is, without a separate build-tag
	// signal of its own.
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
			KurraVersion:   "dev", // no ldflags version-stamping in make/Makefile.build.mk yet
			DeploymentKind: telemetryDeploymentKind,
		}
		go telemetryReporter.Run(ctx)
	}

	// Rate limiting, quota tracking, and session storage: in-process/
	// Postgres by default; HA/shared-state across replicas (Valkey-
	// backed, all three sharing one connection) is an enterprise
	// capability — see newRateLimitBackends's _oss.go/_enterprise.go
	// twins, the session auth design D2, and the architecture doc's
	// "Extending kurra" section.
	rl := newRateLimitBackends(cfg, database)
	defer rl.Close()
	// Wrapped here rather than inside newRateLimitBackends's own
	// Postgres/Valkey twins — one wrap point covers whichever backend
	// KURRA_VALKEY_ADDR selected, and keeps observability wiring out of a
	// function whose signature is deliberately shared verbatim between
	// its OSS/enterprise twins (see newRateLimitBackends's doc comment).
	sessionStore := session.NewInstrumentedStore(rl.SessionStore, providers.TracerProvider)

	gateway := cache.New(reg, store, rl.UpstreamOption, cache.WithObservability(providers.TracerProvider, providers.MeterProvider), cache.WithEntitlement(entitlementChecker))
	gateway.Credentials = credentialStore
	gateway.UpstreamCredentials = upstreamCredStore
	gateway.Counters = telemetryCounters
	gateway.Quota = rl.Quota
	gateway.QuotaDistributed = rl.QuotaDistributed
	gateway.Health = rl.Health
	gateway.HealthDistributed = rl.HealthDistributed
	gateway.Catalog = catalogStore
	// FetchMode (cache_first vs. direct) is resolved per tenant/ecosystem
	// from EffectiveSettings — see cache.ResolveFetchMode and
	// the architecture doc. Set here (rather than nearer SBOM's own wiring,
	// where this used to live) since newProvenanceExtension below also
	// needs it, and runs before the hosted npm handler is built.
	gateway.Settings = tenancy.NewCachedEffectiveSettings(tenancyStore, orgStore)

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

	// Automatic, npm-advisory-driven quarantine/block verdicts are an
	// enterprise-only capability — nil in the OSS build, same
	// degrade-gracefully posture as the checkers built further down.
	// advisoryQuarantineChecker is threaded into newArtifactGovernanceChecker
	// below (Part 3's composite BlocklistChecker); advisoryQuarantineOnChange
	// is wired into advisoryResolver.OnChange right here.
	//
	// MUST be built and wired BEFORE newAdvisorySweepExtension below: that
	// call starts the sweep's job queue client (client.Start), spinning up
	// worker goroutines that can immediately call advisoryResolver.Resolve
	// — and thus read advisoryResolver.OnChange — with no happens-before
	// relationship to a later write on this goroutine. Setting OnChange
	// after Start would be a genuine data race, not just a wiring-order
	// nicety. Do not move this below the sweep extension call.
	//
	// advisoryResolver is threaded straight into
	// newAdvisoryQuarantineExtension too — Checker.checkFirstPull's
	// compute-on-miss branch (see its doc) shares this exact same
	// Resolver instance, never a second one, so a first-pull check that
	// happens to already be cached is a pure cache read.
	advisoryQuarantineChecker, advisoryQuarantineOnChange, extendAdvisoryQuarantineRoutes := newAdvisoryQuarantineExtension(database, entitlementChecker, catalogStore, tenancyStore, orgStore, auditLogger, advisoryResolver, osvStore, cfg.AdvisorySyncCheckTimeout, logger)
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
	advisoryResolver.OnChange = asyncAdvisoryOnChange(advisoryQuarantineOnChange, logger)

	// kurra's first periodic background job: a recurring sweep that
	// re-resolves advisories for every npm (package, version) ever
	// cached, across every tenant — see newAdvisorySweepExtension's doc
	// and internal/advisory/sweep.go's package doc. OSS-core and
	// unconditional, unlike the enterprise extensions below — reuses this
	// same advisoryResolver instance (never a second Resolver) and
	// catalogStore built above.
	//
	// Must run AFTER advisoryResolver.OnChange is wired above (see the
	// comment there) — this is what actually starts the worker goroutines
	// that can race a later OnChange assignment.
	stopAdvisorySweep, err := newAdvisorySweepExtension(ctx, jobqueuePool, catalogStore, advisoryResolver, cfg.AdvisorySweepInterval, providers.TracerProvider, logger)
	if err != nil {
		log.Fatalf("wire advisory sweep: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopAdvisorySweep(stopCtx); err != nil {
			slog.Error("advisory sweep job queue client stop timed out", "err", err)
		}
	}()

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
	terraformModules := terraformpackagepg.New(database)
	terraformProviders := terraformpackagepg.NewProviders(database)
	ociMeta := ociregistrypg.New(database)
	helmCharts := helmhostedpg.New(database)
	registryPurgeHooks := []registries.PurgeHook{
		ociregistry.NewPurgeHook(ociMeta), helmhosted.NewPurgeHook(helmCharts, ociMeta),
		npmpackage.NewPurgeHook(npmPackages), pypipackage.NewPurgeHook(pypiPackages),
		cargopackage.NewPurgeHook(cargoPackages), rubygemspackage.NewPurgeHook(rubygemsPackages),
		gomodpackage.NewPurgeHook(gomodPackages), composerpackage.NewPurgeHook(composerPackages),
		nugetpackage.NewPurgeHook(nugetPackages), mavenpackage.NewPurgeHook(mavenPackages),
		rpmpackage.NewPurgeHook(rpmPackages), aptpackage.NewPurgeHook(aptPackages),
		terraformpackage.NewPurgeHook(terraformModules, terraformProviders),
	}
	stopRegistryRetention, err := newRegistryRetentionExtension(ctx, jobqueuePool, registryStore, gateway.TenantStorage, registryResolver, registryPurgeHooks, auditLogger, cfg.RegistryRetentionInterval, providers.TracerProvider, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire registry retention: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopRegistryRetention(stopCtx); err != nil {
			slog.Error("registry retention job queue client stop timed out", "err", err)
		}
	}()

	// Evicts cached files of mirror registries nobody has fetched for a
	// while, so a mirror's cache does not grow without bound. A mirror
	// fetches an evicted file again, so there is no entitlement check.
	stopMirrorCachePrune, err := newMirrorCachePruneExtension(ctx, jobqueuePool, catalogStore, gateway.TenantStorage,
		aptCachePruneRules(cfg.AptByHashIdle, cfg.AptCacheIdle), cfg.MirrorCachePruneInterval, providers.TracerProvider, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire mirror cache prune: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopMirrorCachePrune(stopCtx); err != nil {
			slog.Error("mirror cache prune job queue client stop timed out", "err", err)
		}
	}()

	// Removes pending hosted-npm versions that crashed publishes left
	// behind. No entitlement check.
	stopNpmReaper, err := newNpmReaperExtension(ctx, jobqueuePool, npmPackages, gateway.TenantStorage, auditLogger, cfg.NpmPendingGrace, cfg.NpmReaperInterval, providers.TracerProvider, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire npm pending reaper: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopNpmReaper(stopCtx); err != nil {
			slog.Error("npm pending reaper job queue client stop timed out", "err", err)
		}
	}()

	// Removes pending hosted-PyPI file rows that crashed uploads left
	// behind. No entitlement check.
	stopPyPIReaper, err := newPyPIReaperExtension(ctx, jobqueuePool, pypiPackages, gateway.TenantStorage, auditLogger, cfg.PyPIPendingGrace, cfg.PyPIReaperInterval, providers.TracerProvider, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire pypi pending reaper: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopPyPIReaper(stopCtx); err != nil {
			slog.Error("pypi pending reaper job queue client stop timed out", "err", err)
		}
	}()

	// Removes pending hosted-Cargo version rows that crashed publishes left
	// behind. No entitlement check.
	stopCargoReaper, err := newCargoReaperExtension(ctx, jobqueuePool, cargoPackages, gateway.TenantStorage, auditLogger, cfg.CargoPendingGrace, cfg.CargoReaperInterval, providers.TracerProvider, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire cargo pending reaper: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopCargoReaper(stopCtx); err != nil {
			slog.Error("cargo pending reaper job queue client stop timed out", "err", err)
		}
	}()

	// The proactive twin of advisoryQuarantineChecker's own compute-on-
	// miss path: a periodic sweep that re-evaluates every cached
	// cargo/go/maven/nuget (name, version) against kurra's own OSV.dev
	// sync, catching an artifact cached before its OSV advisory existed
	// — see enterprise/advisoryquarantine/sweep.go's package doc.
	// Enterprise-only, like advisoryQuarantineChecker itself — nil/no-op
	// in the OSS build. No wiring-order dependency on
	// advisoryResolver.OnChange above (unlike newAdvisorySweepExtension):
	// this sweep evaluates directly against osvStore, with no OnChange
	// signal of its own to race.
	stopOSVQuarantineSweep, err := newOSVQuarantineSweepExtension(ctx, jobqueuePool, database, catalogStore, tenancyStore, orgStore, osvStore, entitlementChecker, auditLogger, cfg.OSVQuarantineSweepInterval, providers.TracerProvider, logger)
	if err != nil {
		log.Fatalf("wire osv quarantine sweep: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopOSVQuarantineSweep(stopCtx); err != nil {
			slog.Error("osv quarantine sweep job queue client stop timed out", "err", err)
		}
	}()

	// Typo-squatting / name-abuse detection is an enterprise-only
	// capability — nil in the OSS build. See newTyposquatChecker's
	// _oss.go/_enterprise.go twins and the typosquatting design.
	gateway.Reputation = newTyposquatChecker(entitlementChecker)

	// SLSA/in-toto build-provenance verification for a tenant's
	// self-produced artifacts is an enterprise-only capability — nil in
	// the OSS build, same degrade-gracefully posture as the checkers
	// above. See newProvenanceExtension's _oss.go/_enterprise.go twins
	// and the SLSA attestation design. Needs gateway.Settings (set
	// above) already set. Runs before the hosted npm handler below: its
	// ingester is threaded in so a publish can recognize a real `npm
	// publish --provenance` bundle inline.
	// reader (its third return value) backs Deps.Provenance below, so
	// GET .../artifacts/lookup can report back whatever this ingested.
	extendProvenanceRoutes, provenanceIngester, provenanceReader := newProvenanceExtension(database, gateway, entitlementChecker)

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
		Provenance:      npmProvenanceIngester(provenanceIngester),
		MaxPublishBytes: cfg.PublishLimits.Npm,
	}
	// Each ecosystem with hosted content registers how it answers "is every
	// version of this name purged" and "does this name exist in another
	// hosted registry".
	everHostedPurgeCheck := reservations.PurgeCheckers{registries.NPM: npmHosted}
	hostedNameFinders := reservations.HostedNameFinders{registries.NPM: npmHosted}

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
		Provenance:     mavenProvenanceIngester(provenanceIngester),
		MaxDeployBytes: cfg.PublishLimits.Maven,
	}
	everHostedPurgeCheck[registries.Maven] = mavenHosted
	hostedNameFinders[registries.Maven] = mavenHosted

	// Removes pending hosted-Maven file claims that crashed deploys left
	// behind. No entitlement check.
	stopMavenReaper, err := newMavenReaperExtension(ctx, jobqueuePool, mavenPackages, gateway.TenantStorage, auditLogger, cfg.MavenPendingGrace, cfg.MavenReaperInterval, providers.TracerProvider, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire maven pending reaper: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopMavenReaper(stopCtx); err != nil {
			slog.Error("maven pending reaper job queue client stop timed out", "err", err)
		}
	}()
	extendMavenRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		mavenHosted.RegisterRoutes(admin, d.Registries)
	}

	// Removes pending hosted-RubyGems version rows that crashed pushes left
	// behind. No entitlement check.
	stopRubyGemsReaper, err := newRubyGemsReaperExtension(ctx, jobqueuePool, rubygemsPackages, gateway.TenantStorage, auditLogger, cfg.RubyGemsPendingGrace, cfg.RubyGemsReaperInterval, providers.TracerProvider, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire rubygems pending reaper: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopRubyGemsReaper(stopCtx); err != nil {
			slog.Error("rubygems pending reaper job queue client stop timed out", "err", err)
		}
	}()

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
	everHostedPurgeCheck[registries.NuGet] = nugetHosted
	hostedNameFinders[registries.NuGet] = nugetHosted

	// Removes pending hosted-NuGet version rows that crashed pushes left
	// behind. No entitlement check.
	stopNuGetReaper, err := newNuGetReaperExtension(ctx, jobqueuePool, nugetPackages, gateway.TenantStorage, auditLogger, cfg.NuGetPendingGrace, cfg.NuGetReaperInterval, providers.TracerProvider, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire nuget pending reaper: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopNuGetReaper(stopCtx); err != nil {
			slog.Error("nuget pending reaper job queue client stop timed out", "err", err)
		}
	}()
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
	everHostedPurgeCheck[registries.Cargo] = cargoHosted
	hostedNameFinders[registries.Cargo] = cargoHosted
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
		Provenance:     pypiProvenanceIngester(provenanceIngester),
		MaxUploadBytes: cfg.PublishLimits.PyPI,
		BaseURL:        publicBaseURL,
	}
	everHostedPurgeCheck[registries.PyPI] = pypiHosted
	hostedNameFinders[registries.PyPI] = pypiHosted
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
	everHostedPurgeCheck[registries.Go] = goModuleHosted
	hostedNameFinders[registries.Go] = goModuleHosted
	extendGoModuleRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		goModuleHosted.RegisterRoutes(admin, d.Registries)
	}

	// Removes pending hosted-Go version rows that crashed uploads left behind.
	// No entitlement check.
	stopGoReaper, err := newGoReaperExtension(ctx, jobqueuePool, gomodPackages, gateway.TenantStorage, auditLogger, cfg.GoPendingGrace, cfg.GoReaperInterval, providers.TracerProvider, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire go pending reaper: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopGoReaper(stopCtx); err != nil {
			slog.Error("go pending reaper job queue client stop timed out", "err", err)
		}
	}()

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
	})
	everHostedPurgeCheck[registries.Docker] = ociHosted
	hostedNameFinders[registries.Docker] = ociHosted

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
	})
	everHostedPurgeCheck[registries.Helm] = helmHosted
	hostedNameFinders[registries.Helm] = helmHosted
	extendHelmRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, _ api.Deps) {
		helmHosted.RegisterRoutes(admin)
	}
	everHostedPurgeCheck[registries.Terraform] = terraformHosted
	hostedNameFinders[registries.Terraform] = terraformHosted

	// Housekeeping of hosted Docker registries: upload sessions, retention
	// purges, untagged cleanup and blob collection. No entitlement check.
	stopOCIGC, err := newOCIGarbageCollectionExtension(ctx, jobqueuePool, ociMeta, ociMeta, gateway.TenantStorage, auditLogger, helmHosted.Purged,
		cfg.OCIGCInterval, providers.TracerProvider, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire oci garbage collection: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopOCIGC(stopCtx); err != nil {
			slog.Error("oci garbage collection job queue client stop timed out", "err", err)
		}
	}()
	extendOCIRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		ociHosted.RegisterRoutes(admin, d.Registries)
	}

	// Removes pending hosted-Terraform version rows that crashed uploads left
	// behind. No entitlement check.
	stopTerraformReaper, err := newTerraformReaperExtension(ctx, jobqueuePool,
		[]terraformreaper.Source{{Kind: "module", Store: terraformModules}, {Kind: "provider", Store: terraformProviders}},
		gateway.TenantStorage, auditLogger, cfg.TerraformPendingGrace, cfg.TerraformReaperInterval, providers.TracerProvider, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire terraform pending reaper: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopTerraformReaper(stopCtx); err != nil {
			slog.Error("terraform pending reaper job queue client stop timed out", "err", err)
		}
	}()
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
	everHostedPurgeCheck[registries.Composer] = composerHosted
	hostedNameFinders[registries.Composer] = composerHosted
	extendComposerRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		composerHosted.RegisterRoutes(admin, d.Registries)
	}

	// Removes pending hosted-Composer version rows that crashed uploads left
	// behind. No entitlement check.
	stopComposerReaper, err := newComposerReaperExtension(ctx, jobqueuePool, composerPackages, gateway.TenantStorage, auditLogger, cfg.ComposerPendingGrace, cfg.ComposerReaperInterval, providers.TracerProvider, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire composer pending reaper: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopComposerReaper(stopCtx); err != nil {
			slog.Error("composer pending reaper job queue client stop timed out", "err", err)
		}
	}()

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
	everHostedPurgeCheck[registries.RPM] = rpmHosted
	hostedNameFinders[registries.RPM] = rpmHosted

	// Removes pending hosted-RPM package rows that crashed uploads left
	// behind. No entitlement check.
	stopRPMReaper, err := newRPMReaperExtension(ctx, jobqueuePool, rpmPackages, gateway.TenantStorage, auditLogger, cfg.RPMPendingGrace, cfg.RPMReaperInterval, providers.TracerProvider, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire rpm pending reaper: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopRPMReaper(stopCtx); err != nil {
			slog.Error("rpm pending reaper job queue client stop timed out", "err", err)
		}
	}()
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
	everHostedPurgeCheck[registries.Apt] = aptHosted
	hostedNameFinders[registries.Apt] = aptHosted

	// Deletes the .deb files of hosted apt registries that no package
	// references. No entitlement check.
	stopAptReaper, err := newAptReaperExtension(ctx, jobqueuePool, aptPackages, gateway.TenantStorage, auditLogger, cfg.AptPoolGrace, cfg.AptReaperInterval, providers.TracerProvider, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire apt pool reaper: %v", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := stopAptReaper(stopCtx); err != nil {
			slog.Error("apt pool reaper job queue client stop timed out", "err", err)
		}
	}()
	extendAptRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		aptHosted.RegisterRoutes(admin, d.Registries)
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
	everHostedPurgeCheck[registries.RubyGems] = rubygemsHosted
	hostedNameFinders[registries.RubyGems] = rubygemsHosted
	extendRubyGemsRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		rubygemsHosted.RegisterRoutes(admin, d.Registries)
	}

	// entitlementChecker (what this deployment is actually licensed for)
	// was already resolved and verified at the very top of main — see the
	// comment there and the licensing design.

	// Org-level RBAC and per-upstream RBAC/IP allowlisting are both
	// enterprise-only capabilities — nil in the OSS build. Each
	// degrades gracefully to OSS-equivalent behavior on its own
	// whenever entitlementChecker doesn't report the relevant feature,
	// so both are wired in unconditionally rather than gated here. See
	// their _oss.go/_enterprise.go twins.
	orgAccessCheckerRaw, extendOrgAccessRoutes := newOrgAccessChecker(database, entitlementChecker)
	orgAccessChecker := api.NewInstrumentedOrgAccessChecker(orgAccessCheckerRaw, providers.TracerProvider)
	upstreamAccessChecker, extendUpstreamAccessRoutes := newUpstreamAccessChecker(database, entitlementChecker)

	// An organization's private-network SSRF allowlist is likewise an
	// enterprise-only capability — nil in the OSS build. Unlike the two
	// checkers above, it has no Deps field of its own: it registers a
	// package-level resolver directly into internal/netguard (consulted
	// by internal/registry/transport.go's dial-time/redirect-time
	// checks), so only its admin-route registration needs wiring here.
	// See newNetAllowlistExtension's _oss.go/_enterprise.go twins and
	// the private network allowlist design.
	extendNetAllowlistRoutes := newNetAllowlistExtension(database, entitlementChecker, auditLogger)

	// Hoisted above Deps.Profile's own construction below (~line 947) so
	// newAuditExportExtension can share the exact same resolver — an
	// export row's actor enrichment (email/login/display name) needs to
	// resolve the same GitHub-login-or-enterprise-SSO profile the console
	// itself shows, not a second lookup path. See api.ProfileResolvers's
	// doc for why chaining rather than either/or is correct here.
	profileResolver := api.ProfileResolvers{
		newGitHubProfileResolver(database),
		newSSOProfileResolver(database),
	}

	// Bulk CSV/NDJSON audit-trail export/download is likewise an
	// enterprise-only capability (entitlement.FeatureAuditExport) — nil
	// in the OSS build. The paginated JSON read path (GET
	// .../audit-events) stays OSS-core and unaffected either way — see
	// newAuditExportExtension's _oss.go/_enterprise.go twins and
	// enterprise/auditexport's own doc. auditpg.New(database) here is a
	// second, independent lightweight wrapper — same "cheap, stateless,
	// fine to construct more than once" posture as Deps.AuditStore's own
	// below.
	extendAuditExportRoutes := newAuditExportExtension(auditpg.New(database), auditLogger, entitlementChecker, orgAccessChecker, tenancyStore, orgStore, profileResolver)

	// Manual artifact block/quarantine overrides ("denylist"/"isolate")
	// are an enterprise-only capability — nil in the OSS build, same
	// degrade-gracefully posture as the two checkers above. Wired into
	// gateway.Blocklist below (must run before deps.Blocklist is set
	// from it further down) and into ExtendRoutes here. Composes in
	// advisoryQuarantineChecker (built above, alongside advisoryResolver)
	// so a manual override always wins over an automated verdict, in
	// either direction — see compositeBlocklistChecker's doc.
	//
	// gateway.Blocklist is wrapped in cache.NewCachedBlocklistChecker
	// rather than set directly to artifactGovernanceChecker — see
	// the 2026-09-22 performance audit Finding 1: an uncached
	// Gateway.Blocklist pays a real Postgres round trip on every single
	// fetch, hit or miss. The cache is then threaded back into
	// buildExtendArtifactGovernanceRoutes as the admin routes'
	// invalidator, so a manual SetOverride/ClearOverride takes effect on
	// the very next fetch instead of waiting out the cache's TTL — see
	// newArtifactGovernanceChecker's doc for why this is two-phase.
	// artifactGovernanceChecker is nil in the OSS build (or if this
	// extension wasn't wired), so both gateway.Blocklist and
	// extendArtifactGovernanceRoutes stay nil too — same "unset means
	// off" contract Gateway.checkBlocklist already relies on.
	// Per-tenant SPDX license allow/deny enforcement (Phase A: npm only)
	// is an enterprise-only capability — nil in the OSS build, same
	// degrade-gracefully posture as advisoryQuarantineChecker above.
	// Composed in below as a second automated layer alongside
	// advisoryQuarantineChecker — see compositeBlocklistChecker's doc for
	// the aggregation rule across multiple automated checkers. See
	// newLicenseComplianceExtension's _oss.go/_enterprise.go twins and
	// the SPDX license compliance design.
	licenseComplianceChecker, extendLicenseComplianceRoutes := newLicenseComplianceExtension(database, entitlementChecker, gateway, npmAdapter, 0)

	artifactGovernanceChecker, buildExtendArtifactGovernanceRoutes := newArtifactGovernanceChecker(database, entitlementChecker, advisoryQuarantineChecker, licenseComplianceChecker)
	var extendArtifactGovernanceRoutes func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)
	if artifactGovernanceChecker != nil {
		cachedBlocklistChecker := cache.NewCachedBlocklistChecker(artifactGovernanceChecker)
		gateway.Blocklist = cachedBlocklistChecker
		extendArtifactGovernanceRoutes = buildExtendArtifactGovernanceRoutes(cachedBlocklistChecker)
	}

	// Phase 4's tenant-custom-role admin API — see
	// the RBAC model review. No store of its own (CRUDs
	// directly against rbacStore, constructed above); nil in the OSS
	// build, same posture as the checkers above.
	extendCustomRolesRoutes := newCustomRolesExtension(rbacStore, entitlementChecker)

	// kurra-dev's own SaaS deployment's billing webhook — nil outside the
	// saas build (entitlementChecker isn't a *saas.Checker there, so
	// there's nothing to keep current).
	extendSaaSBillingRoutes := newSaaSBillingExtension(database, entitlementChecker, auditLogger)
	extendTelemetryIngestRoutes := newTelemetryIngestExtension(database)

	// baseURL is needed by any login flow that has to register a fixed
	// redirect_uri/callback ahead of time with a third party — GitHub's
	// OAuth App below, and an enterprise SSO connection's IdP. See
	// config.Config.BaseURL's doc and resolveBaseURL.
	baseURL, baseURLDefaulted := resolveBaseURL(cfg.BaseURL)
	if baseURLDefaulted {
		slog.Warn("KURRA_BASE_URL not set — GitHub/SSO login redirect URLs will use a default; a real deployment offering either must set this to its own externally-reachable base URL",
			"default", baseURL)
	}

	// "Sign in with GitHub" is kurra's OSS-baseline human login — always
	// compiled in (no _oss.go/_enterprise.go split, unlike everything
	// else wired in this section), nil until
	// KURRA_GITHUB_CLIENT_ID/_SECRET are set. KURRA_GITHUB_DEFAULT_TENANT_ID
	// is optional — left unset, it defaults to the seeded tenant in a
	// single-tenant (OSS) deployment; see resolveDefaultTenant and
	// newGitHubAuthExtension.
	githubAuth := newGitHubAuthExtension(ctx, cfg, baseURL, database, sessionStore, tenancyStore, orgStore, auditLogger, providers.TracerProvider)
	if githubAuth != nil {
		githubAuth.SeedRegistries = func(ctx context.Context, tenantID string) {
			if _, err := registries.EnsureSeedMirrors(ctx, registryStore, tenantID); err != nil {
				slog.ErrorContext(ctx, "seed default registries for new tenant", "tenant_id", tenantID, "error", err)
			}
		}
	}

	// The static-credential dev-only login endpoint (Playwright e2e) is
	// physically absent unless this binary was built with `-tags
	// devlogin` — see newDevLoginExtension's _enabled.go/_disabled.go
	// twins and internal/devlogin's package doc. nil in every other
	// build, same degrade-gracefully posture as the extensions below.
	devLoginHandler := newDevLoginExtension(ctx, sessionStore, tenancyStore, auditLogger, providers.TracerProvider, cfg.SessionMaxLifetime, cfg.SessionIdleTimeout)

	// Arbitrary non-GitHub IdP SSO (SAML/OIDC) is an enterprise-only
	// capability — nil in the OSS build. See newSSOExtension's
	// _oss.go/_enterprise.go twins.
	extendSSORoutes := newSSOExtension(cfg, database, sessionStore, tenancyStore, orgStore, entitlementChecker, auditLogger, baseURL, rbacStore, providers.TracerProvider)

	// CI workload-identity token exchange (a GitHub Actions workflow
	// trading its GitHub-issued OIDC id_token for a short-lived,
	// trust-policy-scoped kurra token) is likewise enterprise-only — nil
	// in the OSS build. See newWorkloadIdentityExtension's
	// _oss.go/_enterprise.go twins and the workload identity design.
	extendWorkloadIdentityRoutes := newWorkloadIdentityExtension(ctx, database, tokenStore, orgStore, tenancyStore, entitlementChecker, auditLogger, baseURL, cfg.GitLabCIIssuer)

	// Gateway.Scanner/Gateway.Policy are left unset: no real scan.Scanner
	// ships yet (Phase 2, see the product scope doc), so this is the seam only
	// — the gate is a no-op until one is wired in.

	// Automatic SBOM generation for docker/helm artifacts is an
	// enterprise-only capability — nil in the OSS build, same
	// degrade-gracefully posture as the other checkers above. See
	// newSBOMExtension's _oss.go/_enterprise.go twins and
	// the SBOM design. Needs gateway.Settings (just above) already
	// set, and must run before deps.ExtendRoutes is composed below.
	sbomTrigger, stopSBOM, extendSBOMRoutes, err := newSBOMExtension(ctx, database, jobqueuePool, gateway, ociImageStore, registries.DockerUpstreams{Store: upstreamStore, Registries: registryStore}, entitlementChecker, providers.TracerProvider, logger)
	if err != nil {
		log.Fatalf("wire sbom generation: %v", err)
	}
	gateway.Jobs = sbomTrigger
	if stopSBOM != nil {
		defer func() {
			stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
			defer cancel()
			if err := stopSBOM(stopCtx); err != nil {
				slog.Error("sbom job queue client stop timed out", "err", err)
			}
		}()
	}

	// The proactive OSV background sync engine is an enterprise-only
	// capability — nil in the OSS build, same degrade-gracefully posture
	// as the checkers above. See newOSVIngestExtension's _oss.go/
	// _enterprise.go twins and the OSV ingestion design.
	extendOSVIngestRoutes, stopOSVIngest, err := newOSVIngestExtension(ctx, jobqueuePool, osvStore, entitlementChecker, providers.TracerProvider, logger)
	if err != nil {
		log.Fatalf("wire osv ingest: %v", err)
	}
	if stopOSVIngest != nil {
		defer func() {
			stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
			defer cancel()
			if err := stopOSVIngest(stopCtx); err != nil {
				slog.Error("osv ingest job queue client stop timed out", "err", err)
			}
		}()
	}

	// A tenant's own S3-compatible bucket (internal/bucket) is only
	// resolved — and only then required, no falling back to the shared
	// store constructed above — when KURRA_TENANT_BUCKETS_REQUIRED is
	// set. An STS client is built either way it's needed: auth_mode
	// "static" (any S3-compatible endpoint, a long-lived access key, no
	// AWS account needed) never touches it, so building one costs
	// nothing even on a deployment with no AWS presence at all;
	// auth_mode "assume_role" additionally needs
	// KURRA_AWS_ASSUMER_ROLE_ARN configured (validated in
	// internal/api/bucket.go's putBucketHandler, not here — a tenant
	// picking that mode without it configured gets a 422, not a startup
	// failure for every other tenant on a static-only deployment).
	if cfg.TenantBucketsRequired {
		awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(cfg.AWSRegion))
		if err != nil {
			log.Fatalf("load default AWS config for STS: %v", err)
		}
		stsClient := sts.NewFromConfig(awsCfg)
		clients := bucket.NewClientCache(stsClient, cfg.TenantBucketPresignTTL)
		gateway.Buckets = bucket.NewResolver(bucketStore, clients)
		// Deliberately its own Tester, not a reuse of clients above — see
		// bucket.Tester's own doc on why a connectivity probe must never
		// share ClientCache's per-tenant cached client.
		bucketTester = bucket.NewTester(stsClient, cfg.TenantBucketPresignTTL)
		slog.Info("tenant-owned buckets required", "assumer_role_arn", cfg.AWSAssumerRoleARN)
	}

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

	// The web console ships dark by default — see config.Config.WebUIEnabled's
	// doc and the frontend plan §9. web.Dist is
	// rooted at "dist" (the directory the //go:embed directive names);
	// api.Deps.WebUI wants it rooted at dist's own contents instead, so
	// this fs.Sub's the one level down.
	var webUI fs.FS
	if cfg.WebUIEnabled {
		sub, err := fs.Sub(web.Dist, "dist")
		if err != nil {
			log.Fatalf("mount web console assets: %v", err)
		}
		webUI = sub
		slog.Info("web console enabled", "path", "/dashboard/")
	}

	// The new console is always served (no flag); it shares /dashboard/'s session.
	webNewUI, err := fs.Sub(webnew.Dist, "dist-app")
	if err != nil {
		log.Fatalf("mount new web console assets: %v", err)
	}

	deps := api.Deps{
		Registry:              reg,
		UpstreamHTTPClient:    upstreamHTTPClient,
		Gateway:               gateway,
		Tokens:                tokenStore,
		Tenancy:               tenancyStore,
		Org:                   orgStore,
		Upstreams:             upstreamStore,
		AptUpstreams:          aptUpstreamStore,
		ComposerUpstreams:     composerUpstreamStore,
		RPMUpstreams:          rpmUpstreamStore,
		Credentials:           credentialStore,
		UpstreamCredentials:   upstreamCredStore,
		Registries:            registryStore,
		RegistryInvalidator:   registryResolver,
		RegistryResolver:      registryResolver,
		BaseURL:               publicBaseURL,
		Reservations:          reservationStore,
		EverHosted:            everHostedStore,
		EverHostedPurgeCheck:  everHostedPurgeCheck,
		ShadowOverrides:       shadowOverrideStore,
		Guardrail:             guardrail,
		HostedNameFinders:     hostedNameFinders,
		DenyInvalidator:       mirrorDenier,
		MirrorDenier:          mirrorDenier,
		SigningKeys:           signingkeyspg.New(database),
		Tombstones:            tombstonespg.New(database),
		RegistryContent:       gateway.TenantStorage,
		RegistryPurgeHooks:    registryPurgeHooks,
		Usage:                 usageStore,
		Catalog:               catalogStore,
		OCIImages:             ociImageStore,
		Advisory:              advisoryResolver,
		OSV:                   osvStore,
		TerraformAttestations: terraformAttestationStore,
		Provenance:            provenanceReader,

		TerraformAttestationRecorder: terraformAttestationStore,

		// RBAC/PermissionResolver back the fine-grained permission
		// engine — see the RBAC model review (Phase 2).
		RBAC:               rbacStore,
		PermissionResolver: permissionResolver,

		DefaultStorage: defaultStorageInfo,
		// Blocklist is the same nil-until-licensed governance checker
		// wired into gateway.Blocklist below — reused here for the
		// detail endpoint's read-only status display rather than a
		// second enterprise-specific interface.
		Blocklist: gateway.Blocklist,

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
		RubyGemsHosted:   rubygemsHosted,
		RubyGemsVersions: api.NewRubyGemsVersionsCache(2*time.Minute, 32),
		GitHubAuth:       githubAuth,
		Sessions:         sessionStore,
		Audit:            auditLogger,
		AuditStore:       auditpg.New(database),
		DevLoginHandler:  devLoginHandler,

		// createTenantSessionHandler's defaults for a switched-to
		// session — the same values githubauth.Handler.signIn already
		// uses, sourced from cfg directly since that handler isn't a
		// githubauth.Handler method.
		SessionMaxLifetime: cfg.SessionMaxLifetime,
		SessionIdleTimeout: cfg.SessionIdleTimeout,

		// Constructed above, shared with newAuditExportExtension.
		Profile:  profileResolver,
		WebUI:    webUI,
		WebNewUI: webNewUI,
		ExtendRoutes: composeExtendRoutes(
			extendHelmRoutes,
			extendOrgAccessRoutes,
			extendUpstreamAccessRoutes,
			extendArtifactGovernanceRoutes,
			extendAdvisoryQuarantineRoutes,
			extendLicenseComplianceRoutes,
			extendSSORoutes,
			extendSBOMRoutes,
			extendProvenanceRoutes,
			extendCustomRolesRoutes,
			extendSaaSBillingRoutes,
			extendTelemetryIngestRoutes,
			extendOSVIngestRoutes,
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
			extendNetAllowlistRoutes,
			extendAuditExportRoutes,
			extendWorkloadIdentityRoutes,
		),

		Buckets:           bucketStore,
		BucketTester:      bucketTester,
		AWSAssumerRoleARN: cfg.AWSAssumerRoleARN,
		PresignTTL:        cfg.TenantBucketPresignTTL,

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

		Entitlement:    entitlementChecker,
		OrgAccess:      orgAccessChecker,
		UpstreamAccess: upstreamAccessChecker,

		TracerProvider: providers.TracerProvider,
		MeterProvider:  providers.MeterProvider,
	}

	// NewHostRouter dispatches by Host header ahead of the main mux: a
	// request whose Host matches a tenant-configured OCI upstream is
	// served the distribution-spec API directly; everything else falls
	// through to api.NewRouter. One listener, one TLS cert — except when
	// KURRA_OCI_ADDR is set (see Config.OCIAddr's doc comment): then
	// OCI dispatch belongs solely to the dedicated ociServer built below,
	// and this listener must skip it entirely. NewHostRouter matches on
	// Host header alone, port stripped — if this listener kept applying
	// it too, a Host that happens to match a registered OCI upstream
	// (e.g. "localhost", exactly what local dev registers) would get
	// diverted away from the general API on *this* port as well,
	// defeating the whole reason for a second port.
	router := api.NewRouter(deps)
	if cfg.OCIAddr == "" {
		router = api.NewHostRouter(deps, api.NewRouter(deps))
	}

	tlsEnabled := cfg.TLSCertFile != "" && cfg.TLSKeyFile != ""
	server := &http.Server{Addr: cfg.Addr, Handler: router, ReadHeaderTimeout: readHeaderTimeout}
	serveErr := startServer(server, "kurra", cfg.Environment, tlsEnabled, cfg.TLSCertFile, cfg.TLSKeyFile)

	// ociServer/ociServeErr stay nil unless KURRA_OCI_ADDR is set — see
	// Config.OCIAddr's doc comment. No non-OCI fallback: this listener's
	// only job is the distribution-spec API, always plain HTTP.
	var ociServer *http.Server
	var ociServeErr chan error
	if cfg.OCIAddr != "" {
		ociRouter := api.NewHostRouter(deps, http.NotFoundHandler())
		ociServer = &http.Server{Addr: cfg.OCIAddr, Handler: ociRouter, ReadHeaderTimeout: readHeaderTimeout}
		ociServeErr = startServer(ociServer, "kurra-oci", cfg.Environment, false, "", "")
	}

	// registryServer/registryServeErr stay nil unless
	// KURRA_REGISTRY_LISTEN_ADDR is set: the listener for hostname-addressed
	// registries (<slug>.<KURRA_REGISTRY_BASE_DOMAIN>).
	var registryServer *http.Server
	var registryServeErr chan error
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
		registryServer, err = hostlistener.New(registryCfg)
		if err != nil {
			log.Fatalf("registry listener: %v", err)
		}
		registryServeErr = startServer(registryServer, "kurra-registry", cfg.Environment, registryCfg.TLS(), registryCfg.TLSCertFile, registryCfg.TLSKeyFile)
	}

	// metricsServer/metricsServeErr stay nil unless KURRA_METRICS_ADDR is
	// set — see Config.MetricsAddr's doc comment. Same off-by-default,
	// mirrored-http.Server pattern as ociServer above; unlike it, this one
	// always serves the same handler (observability.NewDebugMux) regardless
	// of Host, since it's not multiplexing anything Host-based.
	var metricsServer *http.Server
	var metricsServeErr chan error
	if cfg.MetricsAddr != "" {
		metricsServer = &http.Server{Addr: cfg.MetricsAddr, Handler: observability.NewDebugMux(providers), ReadHeaderTimeout: readHeaderTimeout}
		metricsServeErr = startServer(metricsServer, "kurra-metrics", cfg.Environment, false, "", "")
	}

	// riverUIServer/riverUIServeErr stay nil unless KURRA_RIVERUI_ADDR is
	// set — see Config.RiverUIAddr's doc comment. Deliberately no auth
	// wrapper: local-testing scaffolding, revisit before this goes
	// anywhere near a shared/production deployment (see
	// the SBOM design).
	var riverUIServer *http.Server
	var riverUIServeErr chan error
	if cfg.RiverUIAddr != "" {
		riverUIClient, err := jobqueue.New(jobqueuePool, river.NewWorkers(), nil, providers.TracerProvider, logger, nil)
		if err != nil {
			log.Fatalf("build job queue client for riverui: %v", err)
		}
		riverUIHandler, err := riverui.NewHandler(&riverui.HandlerOpts{
			Endpoints: riverui.NewEndpoints(riverUIClient, nil),
			Logger:    logger,
		})
		if err != nil {
			log.Fatalf("build riverui handler: %v", err)
		}
		if err := riverUIHandler.Start(ctx); err != nil {
			log.Fatalf("start riverui handler: %v", err)
		}
		riverUIServer = &http.Server{Addr: cfg.RiverUIAddr, Handler: riverUIHandler, ReadHeaderTimeout: readHeaderTimeout}
		riverUIServeErr = startServer(riverUIServer, "kurra-riverui", cfg.Environment, false, "", "")
	}

	select {
	case err := <-serveErr:
		if err != nil {
			log.Fatalf("serve: %v", err)
		}
	case err := <-ociServeErr: // nil channel when ociServer isn't running — this case never fires
		if err != nil {
			log.Fatalf("serve (oci): %v", err)
		}
	case err := <-registryServeErr: // nil channel when registryServer isn't running — this case never fires
		if err != nil {
			log.Fatalf("serve (registry): %v", err)
		}
	case err := <-metricsServeErr: // nil channel when metricsServer isn't running — this case never fires
		if err != nil {
			log.Fatalf("serve (metrics): %v", err)
		}
	case err := <-riverUIServeErr: // nil channel when riverUIServer isn't running — this case never fires
		if err != nil {
			log.Fatalf("serve (riverui): %v", err)
		}
	case <-ctx.Done():
		stop() // restore default signal handling — a second SIGINT/SIGTERM forces an immediate exit rather than waiting out the drain below.
		slog.Info("shutdown signal received, draining in-flight requests", "timeout", shutdownTimeout)

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			slog.Error("graceful shutdown timed out, forcing remaining connections closed", "err", err)
			_ = server.Close()
		} else {
			slog.Info("kurra stopped cleanly")
		}
		<-serveErr // wait for the ListenAndServe(TLS) goroutine to actually return

		if ociServer != nil {
			if err := ociServer.Shutdown(shutdownCtx); err != nil {
				slog.Error("oci listener shutdown timed out, forcing remaining connections closed", "err", err)
				_ = ociServer.Close()
			}
			<-ociServeErr
		}

		if registryServer != nil {
			if err := registryServer.Shutdown(shutdownCtx); err != nil {
				slog.Error("registry listener shutdown timed out, forcing remaining connections closed", "err", err)
				_ = registryServer.Close()
			}
			<-registryServeErr
		}

		if metricsServer != nil {
			if err := metricsServer.Shutdown(shutdownCtx); err != nil {
				slog.Error("metrics listener shutdown timed out, forcing remaining connections closed", "err", err)
				_ = metricsServer.Close()
			}
			<-metricsServeErr
		}

		if riverUIServer != nil {
			if err := riverUIServer.Shutdown(shutdownCtx); err != nil {
				slog.Error("riverui listener shutdown timed out, forcing remaining connections closed", "err", err)
				_ = riverUIServer.Close()
			}
			<-riverUIServeErr
		}
	}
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
// first run — resolveDefaultTenant (cmd/kurra/github_auth.go) looks it up
// by this slug to auto-default GitHub login's tenant in a single-tenant
// (OSS) deployment, without an operator having to configure
// KURRA_GITHUB_DEFAULT_TENANT_ID to a generated id.
const seededTenantSlug = "default"

// bootstrap creates a default organization/tenant/admin token on first run
// against an empty database. See the architecture doc.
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

	organization, err := orgStore.CreateOrganization(ctx, "Default")
	if err != nil {
		return err
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Default", seededTenantSlug)
	if err != nil {
		return err
	}

	expiresAt := time.Now().Add(ttl)
	var token auth.Token
	if expirer, ok := tokenStore.(auth.TokenExpirer); ok {
		token, err = expirer.CreateTokenWithExpiry(ctx, tenant.ID, auth.BootstrapTokenName, tenancy.RoleAdmin, "", expiresAt)
	} else {
		token, err = tokenStore.CreateToken(ctx, tenant.ID, auth.BootstrapTokenName, tenancy.RoleAdmin, "")
	}
	if err != nil {
		return err
	}

	if err := os.WriteFile(tokenFile, []byte(token.Plaintext), 0o600); err != nil {
		return fmt.Errorf("bootstrap: write admin token to %s: %w", tokenFile, err)
	}

	slog.Info("bootstrapped default organization/tenant — one-time admin token written to disk, expires if unused",
		"organization_id", organization.ID,
		"tenant_id", tenant.ID,
		"token_file", tokenFile,
		"expires_at", expiresAt,
	)
	return nil
}
