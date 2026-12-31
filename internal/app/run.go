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
// @x-tagGroups				[{"name":"Sign-in and status","tags":["auth","oauth","health"]},{"name":"Kurra API","tags":["me","organizations","tenants","users","tokens","service-principals","upstreams","credentials","storage","artifacts","security","audit","permissions","network-allowlist"]},{"name":"Kurra Enterprise API","tags":["sso","custom-roles","memberships","governance","provenance","license-policy","advisory-verdicts","sbom","access-control","billing","publish","audit-export"]},{"name":"Package ecosystem endpoints","tags":["npm","pypi","maven","nuget","go","cargo","apt","apk","composer","rpm","rubygems","helm-classic","oci-distribution-spec","terraform"]}]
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
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/uptrace/bun/extra/bunotel"

	"riverqueue.com/riverui"

	"github.com/kurra-dev/kurra/internal/advisory"
	advisorypg "github.com/kurra-dev/kurra/internal/advisory/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/apkpackage"
	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/audit"
	auditpg "github.com/kurra-dev/kurra/internal/audit/postgres"
	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/blockindex"
	blockindexpg "github.com/kurra-dev/kurra/internal/blockindex/postgres"
	"github.com/kurra-dev/kurra/internal/bucket"
	bucketpg "github.com/kurra-dev/kurra/internal/bucket/postgres"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/catalog"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	epsspg "github.com/kurra-dev/kurra/internal/epss/postgres"
	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/governance"
	"github.com/kurra-dev/kurra/internal/helmhosted"
	"github.com/kurra-dev/kurra/internal/homebrewpackage"
	homebrewpg "github.com/kurra-dev/kurra/internal/homebrewpackage/postgres"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/invalidation"
	"github.com/kurra-dev/kurra/internal/jobadmin"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	kevpg "github.com/kurra-dev/kurra/internal/kev/postgres"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	oauthcodepg "github.com/kurra-dev/kurra/internal/oauthcode/postgres"
	"github.com/kurra-dev/kurra/internal/observability"
	"github.com/kurra-dev/kurra/internal/ocibuild"
	ocibuildpg "github.com/kurra-dev/kurra/internal/ocibuild/postgres"
	ociimagehostedpg "github.com/kurra-dev/kurra/internal/ociimage/hostedpg"
	ociimagepg "github.com/kurra-dev/kurra/internal/ociimage/postgres"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/org"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	orgaccesspg "github.com/kurra-dev/kurra/internal/orgaccess/postgres"
	osvpg "github.com/kurra-dev/kurra/internal/osv/postgres"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registries/hostlistener"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/registry/terraform"
	terraformpg "github.com/kurra-dev/kurra/internal/registry/terraform/postgres"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	"github.com/kurra-dev/kurra/internal/safego"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/signature"
	signaturepg "github.com/kurra-dev/kurra/internal/signature/postgres"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	signingkeyspg "github.com/kurra-dev/kurra/internal/signingkeys/postgres"
	"github.com/kurra-dev/kurra/internal/telemetry"
	telemetrypg "github.com/kurra-dev/kurra/internal/telemetry/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
	upstreamcredpg "github.com/kurra-dev/kurra/internal/upstreamcred/postgres"
	"github.com/kurra-dev/kurra/internal/usage"
	usagepg "github.com/kurra-dev/kurra/internal/usage/postgres"
	"github.com/kurra-dev/kurra/web"
)

// jobRescueStuckAfter is how long a job may run before River re-runs it as
// stuck. It must exceed every worker's Timeout (jobqueue.Registry.Build
// checks), and slows crash recovery of any job to this long.
const jobRescueStuckAfter = 8 * time.Hour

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
	if code, done := runCommand(os.Args[1:], version, os.Stdout, os.Stderr); done {
		os.Exit(code)
	}
	if code := run(version, ed); code != 0 {
		os.Exit(code)
	}
}

// run is Run's body. It returns the process exit code instead of exiting, so
// its deferred shutdown steps run on a failure too.
func run(version string, ed Edition) int {
	cfg := config.Load()
	if err := validateConfig(cfg); err != nil {
		log.Fatalf("invalid configuration: %v", err)
	}

	// KURRA_LICENSE_TELEMETRY/KURRA_LICENSE_TELEMETRY_ENDPOINT are
	// retired (superseded by KURRA_TELEMETRY — see
	// the telemetry design's env var table) and deliberately not
	// kept as silent aliases: an operator who copied either into a
	// config template should see a loud failure, not believe a
	// no-longer-read setting is still in effect.
	if os.Getenv("KURRA_LICENSE_TELEMETRY") != "" || os.Getenv("KURRA_LICENSE_TELEMETRY_ENDPOINT") != "" {
		log.Fatal("KURRA_LICENSE_TELEMETRY/KURRA_LICENSE_TELEMETRY_ENDPOINT are retired — use KURRA_TELEMETRY instead (see docs/telemetry.md)")
	}

	slogOpts := slog.HandlerOptions{AddSource: true}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slogOpts))
	slog.SetDefault(logger)
	for _, w := range cfg.Warnings() {
		slog.Warn("configuration: " + w)
	}
	if files := cfg.ConfigFiles(); len(files) > 0 {
		slog.Info("configuration files read", "files", files)
	} else {
		slog.Info("no config file was read (" + config.FileEnv + " is unset): settings come from environment variables and built-in defaults")
	}
	configureMemoryLimit(cfg)
	warnIfDirsInMemory(cfg.SpoolDir)
	inflightTotal := upstreamInflightTotal(cfg)
	directMax := fillDirectMax(cfg)

	// ctx is canceled on SIGINT/SIGTERM — covers startup (a slow migration
	// can be interrupted too, not just the server loop below) through to
	// the graceful-shutdown trigger.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// clock fixes the one shutdown deadline every step below draws on; it
	// starts when the first shutdown step asks for it.
	clock := newShutdownClock(jobsBudget(cfg))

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

	database, err := db.ConnectPool(ctx, cfg.DatabaseURL, db.PoolConfig{
		MaxOpenConns:    cfg.DBMaxOpenConns,
		MaxIdleConns:    cfg.DBMaxIdleConns,
		ConnMaxIdleTime: cfg.DBConnMaxIdleTime,
	})
	if err != nil {
		log.Fatalf("connect database: %v%s", err, cfg.NoConfigFileHint())
	}
	defer func() {
		closeCtx, cancel := clock.Share(1, flushFloor)
		defer cancel()
		closeWithin(closeCtx, "database", database.Close)
	}()

	// Background ingestion gets its own bounded pool so bulk upserts cannot
	// take connections from request handling. Registered before the job
	// client's stop below, so it closes after the last worker has returned.
	ingestDatabase, err := db.ConnectBounded(ctx, cfg.DatabaseURL, db.DefaultBoundedPoolSize)
	if err != nil {
		log.Fatalf("connect ingestion database: %v", err)
	}
	defer func() { _ = ingestDatabase.Close() }()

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
	warnIfPoolsExceedServer(ctx, database, map[string]int{
		"requests":  cfg.DBMaxOpenConns,
		"ingestion": db.DefaultBoundedPoolSize,
		"job_queue": int(jobqueuePool.Config().MaxConns),
	})
	// bunotel is bun's own OTel integration (same maintainers) — every
	// query gets a span + duration histogram, and (via its Init hook)
	// connection-pool stats. A genuine no-op when tracing/metrics are
	// both disabled, same posture as everything else built on providers.
	database.AddQueryHook(bunotel.NewQueryHook(
		bunotel.WithDBName("kurra"),
		bunotel.WithTracerProvider(providers.TracerProvider),
		bunotel.WithMeterProvider(providers.MeterProvider),
	))
	// A distinct DB name keeps this pool's stats metrics from colliding with
	// the main pool's labels.
	ingestDatabase.AddQueryHook(bunotel.NewQueryHook(
		bunotel.WithDBName("kurra_ingest"),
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

	// upstreamHTTPClient replaces every adapter's own http.DefaultClient
	// (MaxIdleConnsPerHost=2) — see the 2026-09-22 performance audit
	// Finding 2 and registry.NewUpstreamHTTPClient's doc. One shared
	// instance: a *http.Transport's connection pool only helps if it's
	// actually reused across every adapter's requests, not rebuilt per
	// adapter.
	upstreamHTTPClient := registry.NewUpstreamHTTPClient()
	npmAdapter := npm.New()
	npmAdapter.Client = upstreamHTTPClient
	terraformAttestationStore := terraformpg.New(database)
	// Every other adapter is built per request from the mirror's own upstream,
	// not once at startup.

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
	if v := cfg.RegistryHostnameVerify; v != "cname" && v != "off" {
		log.Fatalf("KURRA_REGISTRY_HOSTNAME_VERIFY: %q is not cname or off", v)
	}

	// With cname verification every custom hostname outside the base domain is
	// proven before it is claimed, so the store stamps it and the recheck job
	// keeps it honest. The admin API's verifier asks for a pause between one
	// tenant's lookups; the job's does not.
	var hostnameStoreOpts []registriespg.Option
	var hostnameVerifier registries.HostnameClaimVerifier
	if cfg.RegistryHostnameVerify == "cname" {
		hostnameStoreOpts = append(hostnameStoreOpts, registriespg.WithVerifiedHostnames())
		hostnameVerifier = registries.NewDNSVerifier(nil, nil, hostnameVerifyCooldown)
	}
	registryStore := registriespg.New(database, registryBaseDomain, hostnameStoreOpts...)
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
	// Usage is metered in memory and written together, so a response never
	// waits on the database to meter itself. Its final flush is registered
	// after the cache hits' below, so it runs first, once the listeners and
	// detached work that meter have finished.
	usageStore := usage.NewBatcher(usagepg.New(database), cfg.UsageFlushInterval)
	usageStore.Start()
	bucketStore := bucketpg.New(database)
	// Storage is always the tenant's own bucket: kurra has none of its own
	// and starts without any. The STS client for auth_mode "assume_role" is
	// built on first use, so a deployment with no AWS presence never loads
	// AWS configuration; such a tenant also needs KURRA_AWS_ASSUMER_ROLE_ARN
	// (validated by PUT .../bucket, not here).
	stsSource := &bucket.LazySTS{Region: cfg.AWSRegion}
	storeClients := bucket.NewClientCache(stsSource, cfg.PresignTTL, bucket.WithInstrumentation(providers.TracerProvider, providers.MeterProvider),
		bucket.WithStorageReadIdleTimeout(cfg.StorageReadIdleTimeout), bucket.WithStoragePartSize(cfg.StoragePartSizeBytes))
	bucketResolver := bucket.NewResolver(bucketStore, storeClients)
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
	defer func() {
		closeCtx, cancel := clock.Ctx(flushFloor)
		defer cancel()
		usageStore.Close(closeCtx)
	}()
	ociImageStore := ociimagepg.New(database)
	ociBuildStore := ocibuildpg.New(database)
	// Organization memberships are the only source of org-scoped
	// permissions, in every build; see internal/orgaccess.
	orgMembershipStore := orgaccesspg.New(database)
	permissionResolver := api.NewPermissionResolver(rbacStore, providers.TracerProvider, api.WithOrgMemberships(orgMembershipStore))

	// Run before newGitHubAuthExtension below: on a first run against an
	// empty database, this is what creates the tenant that resolveDefaultTenant
	// (github_auth.go) picks for GitHub accounts a join rule admits, so it has
	// to exist before that lookup happens rather than after.
	singleOrganization := ed.Name() != api.EditionSaaS
	if err := checkAuthMode(cfg, singleOrganization); err != nil {
		log.Fatalf("invalid configuration: %v", err)
	}
	newOrg := func(ctx context.Context) (org.Organization, error) {
		return orgStore.CreateOrganization(ctx, defaultOrganizationName)
	}
	soleOrganizationID := ""
	if singleOrganization {
		sole, err := soleOrganization(ctx, orgStore)
		if err != nil {
			log.Fatalf("%v", err)
		}
		soleOrganizationID = sole.ID
		newOrg = func(context.Context) (org.Organization, error) { return sole, nil }
	}
	if err := bootstrap(ctx, newOrg, tenancyStore, tokenStore, cfg.BootstrapTokenFile, cfg.BootstrapTokenTTL); err != nil {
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
		created, failed, err := registries.BackfillSeedMirrors(ctx, registryStore, registries.SkipAnonymousDockerHub(ed.RequireDockerHubCredential()))
		if err != nil {
			slog.Error("default registry backfill stopped", "created", created, "failed_tenants", failed, "error", err)
			return
		}
		slog.Info("default registry backfill done", "created", created, "failed_tenants", failed)
	})

	// auditLogger was already built near the top of Run, ahead of the
	// license checks — see the comment there.

	// Opt-in usage check-in (KURRA_TELEMETRY=enabled), which also carries
	// the enterprise license-revocation check — docs/telemetry.md. Never
	// blocks startup or a request. telemetryCounters is also handed to the
	// gateway, which records ecosystem activity on the fetch path.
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
		logger.Info("telemetry enabled: sending a daily usage report; see docs/telemetry.md", "endpoint", telemetry.DefaultEndpoint)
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
	if singleOrganization {
		since, err := recordAuthModeChange(ctx, database, auditLogger, soleOrganizationID, cfg.AuthMode)
		if err != nil {
			log.Fatalf("auth.mode: %v", err)
		}
		if err := bindSessionsToAuthMode(rl.SessionStore, cfg.AuthMode, since); err != nil {
			log.Fatalf("auth.mode: %v", err)
		}
	}
	sessionStore := session.NewInstrumentedStore(rl.SessionStore, providers.TracerProvider)

	// Coalesced fills run apart from the requests waiting on them, so they are
	// stopped once the listeners have drained rather than at the signal, which
	// leaves them the flush reserve to stop cleanly in.
	fillCtx, stopFills := context.WithCancel(context.Background())
	defer stopFills()
	// Every cold fill holds its file here, so a directory that cannot be used
	// would fail them all.
	if err := os.MkdirAll(cfg.SpoolDir, 0o700); err != nil {
		log.Fatalf("spool directory: %v", err)
	}

	// The metadata budget is set here rather than in each edition's
	// UpstreamOption, so it applies whichever backend that option picked. The
	// in-flight caps are counted per replica in every edition.
	warnRemovedSettings(cfg)
	gateway := cache.New(bucketResolver, rl.UpstreamOption,
		cache.WithUpstreamMetadataRateLimit(cfg.UpstreamMetadataRateLimit, cfg.UpstreamMetadataRateBurst),
		cache.WithUpstreamInflight(cfg.UpstreamMaxInflightPerHost, cfg.UpstreamQueueWait),
		cache.WithUpstreamInflightTotal(inflightTotal), cache.WithUpstreamHostLimits(upstreamHostLimits(cfg)),
		cache.WithUpstreamFairQueuing(cfg.UpstreamFairQueuing),
		cache.WithObservability(providers.TracerProvider, providers.MeterProvider), cache.WithEntitlement(entitlementChecker), cache.WithGoroutines(detached),
		cache.WithMetadataFreshness(cfg.MetadataFreshness, cfg.MetadataStaleWhileRevalidate), cache.WithStopContext(ctx),
		cache.WithFillStopContext(fillCtx),
		cache.WithStorageWriteStallTimeout(cfg.StorageWriteStallTimeout),
		cache.WithSpoolDir(cfg.SpoolDir), cache.WithSpoolBudget(cfg.SpoolBudgetBytes), cache.WithSpoolMaxFileBytes(cfg.SpoolMaxFileBytes),
		cache.WithSpoolServeBudget(cfg.SpoolServeBudgetBytes),
		cache.WithSpoolWait(waitOrOff(cfg.SpoolWait)), cache.WithFillParts(directMax, cfg.FillPartWorkers),
		cache.WithFillChecks(cfg.FillMaxChecking))
	gateway.UpstreamCredentials = upstreamCredStore
	gateway.Delivery = cache.DeliveryConfig{RedirectMinBytes: cfg.RedirectMinBytes, PresignTTL: cfg.PresignTTL}
	gateway.Counters = telemetryCounters
	gateway.Leaser = rl.FetchLeaser
	// A throttle window one replica opens holds the caller back on every
	// replica, and a host's cluster-wide cap is divided between the live ones.
	gateway.Pauses = rl.UpstreamPauses
	go background.Supervise(ctx, "cache.pause_sharing", gateway.SharePauses)
	if rl.UpstreamReplicas != nil {
		background.Go(ctx, "cache.replica_count", func(ctx context.Context) {
			followReplicas(ctx, rl.UpstreamReplicas, gateway, replicaCountEvery)
		})
	}
	gateway.Quota = rl.Quota
	gateway.QuotaDistributed = rl.QuotaDistributed
	gateway.Health = rl.Health
	gateway.HealthDistributed = rl.HealthDistributed
	gateway.Catalog = accessBatcher
	// Fair queuing keeps a tenant to half of what it shares only while the
	// deployment has a second tenant.
	tenantCount := newTenantCounter()
	countedTenancy := tenantCountHook{Store: tenancyStore, counter: tenantCount}
	if gateway.UpstreamFairQueuing() {
		background.Go(ctx, "cache.tenant_count", func(ctx context.Context) {
			tenantCount.run(ctx, tenancyStore, gateway, tenantCountEvery)
		})
	}
	// Set here (rather than nearer SBOM's own wiring, where this used to
	// live) since newProvenanceExtension below also needs it, and runs
	// before the hosted npm handler is built.
	tenancy.SetSettingsCacheTTL(cfg.SettingsCacheTTL)
	// One cache of effective settings for the whole process: the gateway and
	// the advisory block extensions read through it, and a settings write
	// evicts from it (through invalidationHub) so a change applies at once
	// instead of when each reader's own copy expires.
	settingsCache := tenancy.NewCachedEffectiveSettings(tenancyStore, orgStore)
	gateway.Settings = settingsCache
	// Cache invalidations are applied here and, when KURRA_VALKEY_ADDR is
	// configured (enterprise), on every other instance too.
	invalidationHub := invalidation.NewHub(rl.InvalidationBus, logger)
	invalidationHub.SetSettings(settingsCache)
	invalidationHub.SetRegistries(api.RegistryUpstreamCaches{Resolver: registryResolver, Gateway: gateway, Credentials: upstreamCredStore})
	// authStore evicts its own verified tokens on any write through
	// database; this tells the other instances to evict theirs.
	invalidationHub.SetPrincipals(authStore)
	authStore.NotifyPrincipalChanges(invalidationHub.InvalidatePrincipals)
	authStore.NotifyTokenPrincipalChanges(invalidationHub.InvalidateTokenPrincipal)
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

	// The generic, ecosystem-agnostic OSV (https://osv.dev) data store,
	// unconditional like advisoryStore just above. The background engine
	// that populates it (newOSVIngestExtension, wired further down) is
	// switched by cfg.OSVSyncEnabled. See internal/osv's package doc.
	osvStore := osvpg.New(database)
	// The same store on the bounded ingestion pool; only the engine's workers
	// write through it.
	osvIngestStore := osvpg.New(ingestDatabase)
	// EPSS scores are read by the API on the main pool. The sync job's bulk
	// apply runs on the bounded ingestion pool: its upserts of 5,000 rows can
	// run for seconds, and the main pool's driver gives up on a statement after
	// ten.
	epssStore := epsspg.New(database)
	epssSyncStore := epsspg.New(ingestDatabase)
	// The KEV catalogue is about 1,700 rows applied in one short transaction,
	// so the API's reads and the sync job share the main pool.
	kevStore := kevpg.New(database)

	// Every job extension registers on jobRegistry; one shared client is
	// built and started after the last of them. The worker goroutines
	// that can race an OnChange assignment only start then, which is
	// after advisoryResolver.OnChange is wired below.
	jobRegistry := jobqueue.NewRegistry()

	// Every edition verifies a cached file's registry signature and keeps
	// the result; only an edition with a signature policy acts on it.
	gateway.Signatures = signature.New(signaturepg.New(database))
	// A verification made before a key was revoked is judged again. The
	// memory is short so a revoke made on another replica is seen within it.
	signingKeys := signingkeys.NewRevocations(signingkeyspg.New(database), 5*time.Second)
	gateway.Signatures.Revocations = signingKeys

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

	// Manual blocks and exceptions, the reputation check and the minimum
	// release age are in every edition.
	governanceStore := governance.NewStore(database, settingsCache)
	if err := governance.CanonicalizeOverrides(ctx, governanceStore.Store, auditLogger); err != nil {
		log.Fatalf("%v", err)
	}
	gateway.Reputation = governance.NewReputation(governanceStore, gateway.Settings)
	minAge := governance.NewMinAge(database, gateway.Settings, osvStore, catalogStore, governanceStore)
	gateway.Age = minAge

	ext, err := ed.Wire(ctx, &Core{
		Config:             cfg,
		SoleOrganizationID: soleOrganizationID,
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
		Tenancy:            countedTenancy,
		Orgs:               orgStore,
		RBAC:               rbacStore,
		Sessions:           sessionStore,
		Settings:           settingsCache,
		Floors:             settingsCache,
		Governance:         governanceStore,
		Advisory:           advisoryResolver,
		OSV:                osvStore,
		OSVIngest:          osvIngestStore,
		MeterProvider:      providers.MeterProvider,
		Invalidation:       invalidationHub,
		OCIImages:          ociImageStore,
		Registries:         registryStore,
		BaseURL:            baseURL,
		GitHubProfile:      githubProfileResolver,
	})
	if err != nil {
		log.Fatalf("wire %s edition: %v", ed.Name(), err)
	}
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
	if err := newOSVIngestExtension(jobRegistry, osvIngestStore, cfg.OSVSyncEnabled, cfg.OSVWorkers, ext.OSVExtraFamilies, ext.OSVChanges, auditLogger, providers.MeterProvider); err != nil {
		log.Fatalf("wire osv ingest: %v", err)
	}
	if cfg.EPSSEnabled {
		if err := newEPSSSyncExtension(jobRegistry, epssSyncStore, upstreamHTTPClient, providers.MeterProvider, logger); err != nil {
			log.Fatalf("wire epss sync: %v", err)
		}
	}
	if cfg.KEVEnabled {
		if err := newKEVSyncExtension(jobRegistry, kevStore, upstreamHTTPClient, providers.MeterProvider, logger); err != nil {
			log.Fatalf("wire kev sync: %v", err)
		}
	}
	ociBuildJobs, err := newOCIBuildExtension(jobRegistry, ociBuildStore, gateway, registryStore, tenancyStore, upstreamHTTPClient, providers.MeterProvider, logger)
	if err != nil {
		log.Fatalf("wire oci build info: %v", err)
	}
	homebrewStore := homebrewpg.New(database)
	if err := newHomebrewSeedExtension(jobRegistry, homebrewStore,
		newHomebrewMetadataClient(gateway, upstreamHTTPClient, homebrewMetadataTimeout),
		newHomebrewMetadataClient(gateway, upstreamHTTPClient, homebrewAdvisoryTimeout),
		homebrewIndexFetcher{gateway: gateway, client: upstreamHTTPClient}, osvIngestStore,
		providers.MeterProvider, logger); err != nil {
		log.Fatalf("wire homebrew seed: %v", err)
	}

	// Purges removed registries once their retention period ends. No
	// entitlement check: it must keep running under a license lapse.
	// Purging a registry also deletes its hosted package rows (hooks).
	stores := newHostedStores(database)
	registryPurgeHooks := []registries.PurgeHook{
		ociregistry.NewPurgeHook(stores.OCIMeta, catalogStore), helmhosted.NewPurgeHook(stores.HelmCharts, stores.OCIMeta, catalogStore),
		npmpackage.NewPurgeHook(stores.NPM), pypipackage.NewPurgeHook(stores.PyPI),
		cargopackage.NewPurgeHook(stores.Cargo), rubygemspackage.NewPurgeHook(stores.RubyGems),
		gomodpackage.NewPurgeHook(stores.Go), composerpackage.NewPurgeHook(stores.Composer),
		nugetpackage.NewPurgeHook(stores.NuGet), mavenpackage.NewPurgeHook(stores.Maven),
		rpmpackage.NewPurgeHook(stores.RPM), aptpackage.NewPurgeHook(stores.Apt),
		apkpackage.NewPurgeHook(stores.Apk), homebrewpackage.NewPurgeHook(homebrewStore),
		terraformpackage.NewPurgeHook(stores.TerraformModules, stores.TerraformProviders),
		ocibuild.NewPurgeHook(ociBuildStore),
	}
	// Mirrors have catalog rows too, so this covers every ecosystem.
	for _, eco := range ecosystem.All {
		registryPurgeHooks = append(registryPurgeHooks, registries.NewCatalogPurgeHook(eco, catalogStore))
	}
	newRegistryRetentionExtension(jobRegistry, registryStore, gateway.TenantStorage, registryResolver, registryPurgeHooks, auditLogger, cfg.RegistryRetentionInterval, providers.MeterProvider)
	if hostnameVerifier != nil {
		newRegistryHostnameCheckExtension(jobRegistry, registryStore, registryResolver, auditLogger,
			cfg.RegistryHostnameRecheckInterval, cfg.RegistryHostnameRecheckGrace, providers.MeterProvider)
	}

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

	// The public base URL generated registry URLs are built on.
	publicBaseURL, _ := resolveBaseURL(cfg.BaseURL)

	// The one governance every hosted handler audits, meters and asks through.
	// Built here, after the durable audit logger and the edition's checkers
	// exist, and shared: it holds no per-request state.
	hostedCheckers := maps.Clone(ext.HostedCheckers)
	if hostedCheckers == nil {
		hostedCheckers = map[hosted.Check]hosted.Checker{}
	}
	hostedCheckers[hosted.CheckEcosystem] = hosted.EcosystemEnabled{Disabled: gateway.EcosystemDisabled}
	hostedGovernance := hosted.NewDefault(auditLogger, usageStore, hostedCheckers)

	// The handler, background jobs and guardrail prober of every hosted
	// ecosystem. Its Deps fields are filled below, from hostedDeps.
	wired, err := wireEcosystems(hostedEnv{
		Cfg:            &cfg,
		Database:       database,
		Gateway:        gateway,
		Registries:     registryStore,
		Catalog:        catalogStore,
		Usage:          usageStore,
		Audit:          auditLogger,
		Reservations:   reservationStore,
		EverHosted:     everHostedStore,
		MirrorDenier:   mirrorDenier,
		UpstreamClient: upstreamHTTPClient,
		Jobs:           jobRegistry,
		Meter:          providers.MeterProvider,
		PublicBaseURL:  publicBaseURL,
		Ext:            ext,
		Stores:         stores,
		Governance:     hostedGovernance,
	})
	if err != nil {
		log.Fatalf("%v", err)
	}
	hostedDeps := wired.HostedDeps()

	// entitlementChecker (what this deployment is actually licensed for)
	// was already resolved and verified at the very top of Run — see the
	// comment there and the licensing design.

	// The profile chain GitHub's resolver heads; the edition's own resolvers
	// (enterprise SSO's) follow. See api.ProfileResolvers's doc for why
	// chaining rather than either/or is correct here.
	profileResolver := api.ProfileResolvers{githubProfileResolver}
	profileResolver = append(profileResolver, ext.ProfileResolvers...)

	// The manual blocks and exceptions, over the edition's automated checkers.
	// Cached, since an uncached blocklist pays a Postgres round trip on every
	// fetch; a manual override invalidates through the hub, so it takes effect
	// on the next fetch on every instance.
	blocklist := governance.NewBlocklist(governanceStore, ext.BlocklistCheckers...)
	cachedBlocklistChecker := cache.NewCachedBlocklistChecker(blocklist)
	gateway.Blocklist = cachedBlocklistChecker
	invalidationHub.SetBlocklist(cachedBlocklistChecker)
	extendArtifactGovernanceRoutes := func(_ *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		// The routes read the raw rows; they apply the floors themselves.
		artifactgovernance.RegisterAdminRoutes(admin, governanceStore.Store, deps.Audit, invalidationHub, deps.BlockedArtifacts,
			artifactgovernance.WithFloors(settingsCache))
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
	// The governance and reputation checkers, and the signature checkers of an
	// edition that has them, re-evaluate open entries.
	var recheckers blockindex.Recheckers
	for _, c := range []any{blocklist, gateway.Reputation, gateway.Signature, gateway.Attestation} {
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
	// Outside SaaS it is the one login type only when auth.mode says github.
	var githubAuth *githubauth.Handler
	if !singleOrganization || cfg.AuthMode == config.AuthModeGitHub {
		githubAuth = newGitHubAuthExtension(ctx, cfg, singleOrganization, baseURL, database, sessionStore, tenancyStore, orgStore, auditLogger, providers.TracerProvider)
	}
	if githubAuth != nil {
		githubAuth.SeedRegistries = func(ctx context.Context, tenantID string) {
			if _, err := registries.EnsureSeedMirrors(ctx, registryStore, tenantID, registries.SkipAnonymousDockerHub(ed.RequireDockerHubCredential())); err != nil {
				slog.ErrorContext(ctx, "seed default registries for new tenant", "tenant_id", tenantID, "error", err)
			}
		}
		githubAuth.MaxDeploymentTenants = deploymentTenantLimit(entitlementChecker, ed.Ceilings())
		githubAuth.OrgRole = permissionResolver.OrgRole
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

	// Last job extension: build the one shared client every extension above
	// registered on, run the BeforeStart hooks, and start it.
	jobClient, err := jobRegistry.Build(ctx, jobqueuePool, providers.TracerProvider, logger, jobqueue.Options{
		CompletedJobRetention: cfg.JobsCompletedRetention,
		RescueStuckJobsAfter:  jobRescueStuckAfter,
		SoftStopTimeout:       softStopTimeout(jobsBudget(cfg)),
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
		metric.WithDescription("Requests rejected by tenant-inbound rate limiting, by tenant and reason"),
	)
	if err != nil {
		log.Fatalf("build ratelimit.rejections counter: %v", err)
	}
	principalLimits := api.NewPrincipalLimits()
	if _, err := providers.MeterProvider.Meter("kurra/api").Int64ObservableGauge(
		"ratelimit.inbound.requests",
		metric.WithDescription("Requests on this replica holding a slot of their tenant's inbound concurrency (held) or parked on a fill (parked), by tenant; a tenant with neither is left out"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			principalLimits.EachTenant(func(tenantID string, held, parked int64) {
				if held == 0 && parked == 0 {
					return
				}
				tenant := attribute.String("tenant_id", tenantID)
				o.Observe(held, metric.WithAttributes(tenant, attribute.String("state", "held")))
				o.Observe(parked, metric.WithAttributes(tenant, attribute.String("state", "parked")))
			})
			return nil
		}),
	); err != nil {
		log.Fatalf("build ratelimit.inbound.requests gauge: %v", err)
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
	extendRoutes := append(wired.RouteFuncs(),
		newNetAllowlistExtension(database, auditLogger),
		extendArtifactGovernanceRoutes,
		billingRoutes,
		ext.TelemetryIngest,
	)
	extendRoutes = append(extendRoutes, ext.Routes...)

	// ready backs GET /readyz; the shutdown branch below flips it first.
	ready := newReadiness(database)

	deps := api.Deps{
		UpstreamHTTPClient:    upstreamHTTPClient,
		Gateway:               gateway,
		Tokens:                tokenStore,
		ServicePrincipals:     authStore,
		Tenancy:               countedTenancy,
		Org:                   orgStore,
		UpstreamCredentials:   upstreamCredStore,
		Registries:            registryStore,
		RegistryInvalidator:   registryResolver,
		RegistryResolver:      registryResolver,
		BaseURL:               publicBaseURL,
		Reservations:          reservationStore,
		EverHosted:            everHostedStore,
		EverHostedPurgeCheck:  wired.Hosted.purge,
		ShadowOverrides:       wired.ShadowOverrides,
		Guardrail:             wired.Guardrail,
		HostedNameFinders:     wired.Hosted.names,
		DenyInvalidator:       mirrorDenier,
		MirrorDenier:          mirrorDenier,
		OAuthCodes:            oauthcodepg.New(database),
		SigningKeys:           signingKeys,
		OCILineage:            signaturepg.NewLineage(database),
		Tombstones:            tombstonespg.New(database),
		RegistryContent:       gateway.TenantStorage,
		RegistryPurgeHooks:    registryPurgeHooks,
		TenantPurgeStart:      tenantPurgeStart,
		Usage:                 usageStore,
		Catalog:               catalogStore,
		OCIImages:             ociImageStore,
		OCIBuildInfo:          ociBuildStore,
		OCIBuildJobs:          ociBuildJobs,
		OCIHostedImages:       ociimagehostedpg.New(database, gateway.TenantStorage),
		Advisory:              advisoryResolver,
		OSV:                   osvStore,
		EPSS:                  epssStore,
		KEV:                   kevStore,
		TerraformAttestations: terraformAttestationStore,
		Provenance:            ext.Provenance,
		ImageAdvisories:       ext.ImageAdvisories,
		SSOGrants:             ext.SSOGrants,
		SSOAccess:             ext.SSOAccess,

		TerraformAttestationRecorder: terraformAttestationStore,

		// RBAC/PermissionResolver back the fine-grained permission
		// engine — see internal/rbac.
		RBAC:               rbacStore,
		PermissionResolver: permissionResolver,

		// The gateway's blocklist, for the detail endpoint's read-only
		// status display.
		Blocklist: gateway.Blocklist,
		// Settings and block-decision caches are told when settings are
		// written, here and on every other instance.
		SettingsInvalidator: invalidationHub,
		// A mirror's upstream change drops its resolution and metadata on
		// every instance.
		RegistryUpstreamInvalidator: invalidationHub,

		HelmHosted:       hostedDeps.HelmHosted,
		NpmHosted:        hostedDeps.NpmHosted,
		MavenHosted:      hostedDeps.MavenHosted,
		NuGetHosted:      hostedDeps.NuGetHosted,
		CargoHosted:      hostedDeps.CargoHosted,
		PyPIHosted:       hostedDeps.PyPIHosted,
		GoModuleHosted:   hostedDeps.GoModuleHosted,
		TerraformHosted:  hostedDeps.TerraformHosted,
		OCIHosted:        hostedDeps.OCIHosted,
		ComposerHosted:   hostedDeps.ComposerHosted,
		RPMHosted:        hostedDeps.RPMHosted,
		AptHosted:        hostedDeps.AptHosted,
		ApkHosted:        hostedDeps.ApkHosted,
		HomebrewMap:      homebrewStore,
		HomebrewMetadata: homebrewMetadataOptions(ctx, cfg, gateway, upstreamHTTPClient),
		RubyGemsHosted:   hostedDeps.RubyGemsHosted,
		RubyGemsVersions: api.NewRubyGemsVersionsCache(2*time.Minute, 32),
		GitHubAuth:       githubAuth,
		SignInProviders:  ext.SignInProviders,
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

		Buckets:       bucketStore,
		BucketCache:   bucketResolver,
		BucketTester:  bucketTester,
		TenantContent: catalogStore,
		MirrorCache:   catalogStore,
		MirrorUpstreamChanged: func(ctx context.Context, r registries.Registry) error {
			return minAge.Forget(ctx, r.TenantID, r.ID)
		},
		AWSAssumerRoleARN:       cfg.AWSAssumerRoleARN,
		GCPServiceAccount:       cfg.GCPServiceAccount,
		PresignTTL:              cfg.PresignTTL,
		RedirectMinBytes:        cfg.RedirectMinBytes,
		WriteIdleTimeout:        cfg.HTTPWriteIdleTimeout,
		BodyIdleTimeout:         cfg.HTTPBodyIdleTimeout,
		BodyMinRate:             int64(cfg.HTTPBodyMinRate),
		AllowHTTPPublicEndpoint: cfg.AllowHTTPPublicEndpoint,
		RegistryBaseDomain:      string(registryBaseDomain),

		// Per-tenant inbound limiting — see internal/api's tenantRateLimit
		// and the architecture doc. Per-tenant policy comes from
		// gateway.Settings (set above); these are only the fallback for a
		// tenant with no override.
		RegistryHostnames:               registryStore,
		RegistryHostnameVerify:          cfg.RegistryHostnameVerify,
		RegistryHostnameVerifier:        hostnameVerifier,
		RateLimitTokens:                 rl.TenantTokens,
		RateLimitConcurrency:            rl.TenantConcurrency,
		RateLimitTokensDistributed:      rl.TenantTokensDistributed,
		RateLimitConcurrencyDistributed: rl.TenantConcurrencyDistributed,
		RateLimitPrincipals:             principalLimits,
		RateLimitDefaultRPS:             cfg.TenantRateLimit,
		RateLimitDefaultBurst:           cfg.TenantRateBurst,
		RateLimitDefaultConcurrency:     cfg.TenantConcurrencyLimit,
		RateLimitRejections:             rateLimitRejections,

		Entitlement:      entitlementChecker,
		Ceilings:         ed.Ceilings(),
		Edition:          ed.Name(),
		Jobs:             jobadmin.New(jobClient, jobRegistry, jobqueuePool, ed.Name() == api.EditionSaaS),
		BlockedArtifacts: blockedArtifacts,
		BlockRechecker:   blockRechecker,
		OrgMemberships:   orgMembershipStore,
		UpstreamAccess:   ext.UpstreamAccess,

		TenantRestoreHooks: ext.TenantRestoreHooks,

		RequireDockerHubCredential: ed.RequireDockerHubCredential(),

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
	server := newHTTPServer(cfg.Addr, api.NewRouter(deps), cfg)
	mainConns := trackConns(server)
	serveErr, mainFlush := startServer(server, "kurra", cfg.Environment, tlsEnabled, cfg.TLSCertFile, cfg.TLSKeyFile)
	mainListener := &listener{srv: server, errc: serveErr, conns: mainConns, flush: mainFlush, forcedMsg: "graceful shutdown timed out, forcing remaining connections closed"}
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
		stopFills()
		return 1
	}

	// registryListener stays nil unless KURRA_REGISTRY_LISTEN_ADDR is set: the
	// listener for hostname-addressed registries
	// (<slug>.<KURRA_REGISTRY_BASE_DOMAIN>).
	var registryListener *listener
	// Terraform, Docker and OCI Helm registries are addressed by hostname, so
	// the listener is the only way to reach them.
	hostlistener.RegisterHostnameHandler(ecosystem.Terraform, func(hostlistener.Env) http.Handler {
		return api.NewTerraformHostHandler(deps)
	})
	hostlistener.RegisterHostnameHandler(ecosystem.Docker, func(hostlistener.Env) http.Handler {
		return api.NewOCIHostHandler(deps)
	})
	hostlistener.RegisterHostnameHandler(ecosystem.Helm, func(hostlistener.Env) http.Handler {
		return api.NewOCIHostHandler(deps)
	})
	if cfg.RegistryListenAddr != "" {
		registryCfg := hostlistener.Config{
			Addr: cfg.RegistryListenAddr, BaseDomain: registryBaseDomain, Resolver: registryResolver,
			TLSCertFile: cfg.RegistryTLSCertFile, TLSKeyFile: cfg.RegistryTLSKeyFile,
			IdleTimeout: cfg.HTTPIdleTimeout, MaxHeaderBytes: cfg.HTTPMaxHeaderBytes,
		}
		registryServer, err := hostlistener.New(registryCfg)
		if err != nil {
			return failServing("registry listener", err, nil)
		}
		registryConns := trackConns(registryServer)
		registryErr, registryFlush := startServer(registryServer, "kurra-registry", cfg.Environment, registryCfg.TLS(), registryCfg.TLSCertFile, registryCfg.TLSKeyFile)
		registryListener = &listener{
			srv:       registryServer,
			errc:      registryErr,
			conns:     registryConns,
			flush:     registryFlush,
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
		metricsServer := newHTTPServer(cfg.MetricsAddr, observability.NewDebugMux(providers), cfg)
		metricsConns := trackConns(metricsServer)
		metricsErr, metricsFlush := startServer(metricsServer, "kurra-metrics", cfg.Environment, false, "", "")
		metricsListener = &listener{
			srv:       metricsServer,
			errc:      metricsErr,
			conns:     metricsConns,
			flush:     metricsFlush,
			forcedMsg: "metrics listener shutdown timed out, forcing remaining connections closed",
			brief:     true,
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
		riverUIServer := newHTTPServer(cfg.RiverUIAddr, riverUIHandler, cfg)
		riverUIConns := trackConns(riverUIServer)
		riverUIErr, riverUIFlush := startServer(riverUIServer, "kurra-riverui", cfg.Environment, false, "", "")
		riverUIListener = &listener{
			srv:       riverUIServer,
			errc:      riverUIErr,
			conns:     riverUIConns,
			flush:     riverUIFlush,
			forcedMsg: "riverui listener shutdown timed out, forcing remaining connections closed",
			brief:     true,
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
		clean := drainListeners(cfg, clock, listeners...)
		// A fill keeps going while the drain does, even with nobody left
		// waiting on it; it stops now, within the flush reserve.
		stopFills()
		if clean {
			slog.Info("kurra stopped cleanly")
		}

		recordLifecycle(ctx, auditLogger, audit.ActionSystemStop, version)
	}
	return 0
}

// startServer runs server in a background goroutine — TLS if certFile/
// keyFile are both non-empty — and returns a channel that receives exactly
// once: nil after a clean Shutdown/Close, or the real listen error
// otherwise. name is only for the startup log line. It serves on a
// flushListener, which the second result lets the shutdown drive; that is nil
// when the address could not be listened on.
func startServer(server *http.Server, name, env string, tls bool, certFile, keyFile string) (chan error, *flushListener) {
	errCh := make(chan error, 1)
	slog.Info("starting "+name, "addr", server.Addr, "env", env, "tls", tls)
	addr := server.Addr
	if addr == "" {
		addr = ":http"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		errCh <- err
		return errCh, nil
	}
	flush := newFlushListener(ln)
	go func() {
		var err error
		if tls {
			err = server.ServeTLS(flush, certFile, keyFile)
		} else {
			err = server.Serve(flush)
		}
		// ErrServerClosed is Shutdown's/Close's normal signal that the
		// listener is done, not a real failure.
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()
	return errCh, flush
}

// seededTenantSlug is the slug bootstrap gives the tenant it creates on
// first run — resolveDefaultTenant (github_auth.go) looks it up
// by this slug to find the tenant GitHub join rules admit into in a
// single-tenant (OSS) deployment, without an operator having to configure
// KURRA_GITHUB_DEFAULT_TENANT_ID to a generated id.
const seededTenantSlug = "default"

// defaultOrganizationName is the name of the organization kurra creates on
// first run. It can be renamed, never deleted.
const defaultOrganizationName = "Default"

// soleOrganization returns the deployment's one organization, creating it on
// first run. Every edition but SaaS runs exactly one, so a database holding
// more refuses to start, naming them.
func soleOrganization(ctx context.Context, orgs org.Sole) (org.Organization, error) {
	sole, found, err := orgs.SoleOrganization(ctx, defaultOrganizationName)
	if errors.Is(err, org.ErrMultipleOrganizations) {
		names := make([]string, len(found))
		for i, o := range found {
			names[i] = fmt.Sprintf("%q (%s)", o.Name, o.ID)
		}
		return org.Organization{}, fmt.Errorf("this database holds more than one organization, and kurra runs exactly one outside SaaS: %s. "+
			"Keep one: move or delete the other organizations' tenants, then delete those organizations", strings.Join(names, ", "))
	}
	if err != nil {
		return org.Organization{}, fmt.Errorf("organization: %w", err)
	}
	return sole, nil
}

// bootstrap creates a tenant and admin token in the organization newOrg
// returns on first run against an empty database. See the architecture doc.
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
func bootstrap(ctx context.Context, newOrg func(context.Context) (org.Organization, error), tenancyStore tenancy.Store, tokenStore auth.TokenStore, tokenFile string, ttl time.Duration) error {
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

	organization, err := newOrg(ctx)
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
