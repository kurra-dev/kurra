// Package config loads kurra's runtime configuration from environment
// variables.
package config

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/osv"
)

// Config holds all runtime configuration for a kurra instance.
type Config struct {
	// Addr is the host:port the HTTP API listens on.
	Addr string

	// Environment is a free-form deployment label (e.g. "dev", "staging",
	// "prod") surfaced in logs and health checks.
	Environment string

	// DatabaseURL is a standard PostgreSQL connection string.
	DatabaseURL string

	// TLSCertFile and TLSKeyFile, if both set, make the server listen with
	// TLS. Optional — most ecosystem client tooling works fine without it,
	// but Go modules is a hard requirement: the go tool refuses to send
	// any credentials (bearer, Basic, netrc) to a plain-http GOPROXY. See
	// the architecture doc.
	TLSCertFile string
	TLSKeyFile  string

	// BootstrapTokenFile is where cmd/kurra's bootstrap step writes the
	// plaintext of the one-time admin token it mints on a fresh, empty
	// database — never logged, only written here (mode 0600), mirroring
	// cmd/devseed's own tokenFilePath convention. BootstrapTokenTTL bounds
	// how long that token stays valid before VerifyToken starts treating
	// it as invalid, same as any other TokenExpirer-minted token — see
	// cmd/kurra/main.go's bootstrap doc for the full lifecycle (this TTL
	// is a backstop; the common case is superseded sooner, the moment a
	// real attributed admin token is created).
	BootstrapTokenFile string
	BootstrapTokenTTL  time.Duration

	// URLSigningKey authenticates upstream URLs kurra embeds into its
	// own rewritten routes (currently just Terraform's archive routes) as
	// its own, so a client can't substitute an arbitrary URL — see
	// internal/registry/terraform's EncodeMirrorURL. Optional for a
	// single instance (a random key is generated if unset); a
	// highly-available deployment running more than one instance behind
	// a load balancer must set the same value on every instance, or a
	// request landing on a different instance than the one that issued
	// the URL fails signature verification.
	URLSigningKey string

	// UpstreamRateLimit and UpstreamRateBurst configure the token bucket
	// internal/cache.Gateway applies per upstream registry — the fix for
	// kurra having no limit on how hard it hammers npm/crates.io/Maven
	// Central/etc. UpstreamRateLimit is in requests/second; 0 disables
	// rate limiting. See cache.WithUpstreamRateLimit,
	// cache.defaultUpstreamRate/defaultUpstreamBurst for the defaults
	// applied when these are left unset.
	UpstreamRateLimit float64
	UpstreamRateBurst int

	// CredentialEncryptionKey encrypts tenant-configured upstream
	// credentials at rest (internal/credential.SetEncryptionKey) — see
	// URLSigningKey's doc comment for the same "random-per-process if
	// unset, every HA instance needs the same value" posture.
	CredentialEncryptionKey string

	// TenantRateLimit, TenantRateBurst, and TenantConcurrencyLimit are the
	// fallback per-tenant inbound limits internal/api.tenantRateLimit
	// applies when a tenant has no rate_limit_rps/rate_limit_burst/
	// rate_limit_concurrency override in its (or its organization's)
	// EffectiveSettings — see tenancy.EffectiveSettings and
	// the architecture doc. The org/tenant Settings value, set through the
	// existing PUT /api/v1/tenants/{tenantID}/settings endpoint, is the
	// source of truth for a tenant's real tier; these are only the default
	// for one that hasn't been configured. TenantRateLimit is in
	// requests/second; 0 disables the RPS dimension.
	// TenantConcurrencyLimit is a count of simultaneous in-flight requests;
	// 0 disables the concurrency dimension.
	TenantRateLimit        float64
	TenantRateBurst        int
	TenantConcurrencyLimit int

	// PublishLimits caps hosted-publish uploads per ecosystem.
	PublishLimits PublishLimits

	// HA/shared-state rate limiting across replicas (KURRA_VALKEY_*) is an
	// enterprise-only capability, read directly from the environment by
	// the enterprise build rather than through this struct — see
	// the architecture doc's "Extending kurra" section.

	// S3* configure the deployment-default blob store (internal/storage/s3)
	// — local rustfs, or a single self-hosted bucket. S3Bucket is
	// required: kurra has no local-disk storage backend, so cmd/kurra
	// fails to start if it's unset. S3AccessKeyID/S3SecretAccessKey
	// empty means the AWS SDK's own default credential chain rather than
	// static credentials — leave them unset for anything but rustfs or a
	// static-credential deployment. S3ForcePathStyle is required for
	// rustfs.
	S3Endpoint string
	// S3PublicEndpoint is what presigned URLs are signed against when
	// clients reach S3 at a different address than kurra does. Empty =
	// S3Endpoint.
	S3PublicEndpoint  string
	S3Bucket          string
	S3Region          string
	S3AccessKeyID     string
	S3SecretAccessKey string
	S3ForcePathStyle  bool
	S3PresignTTL      time.Duration

	// AWSRegion is the region internal/bucket's shared STS client is
	// built against — independent of each tenant's own bucket region
	// (from their bucket config row) and of S3Region (the operator
	// default backend's own region).
	AWSRegion string

	// AWSAssumerRoleARN is kurra's own IAM role ARN — the Principal a
	// tenant's bucket-owning IAM role's trust policy must allow to
	// sts:AssumeRole (with that tenant's own ExternalID) into it.
	// Templated into PUT /tenants/{id}/bucket's response (see
	// internal/api/bucket.go). Empty (the default) means a tenant can't
	// use auth_mode "assume_role" (rejected by validation) — they can
	// still use auth_mode "static" (any S3-compatible endpoint, a
	// long-lived access key, no AWS account needed at all) as long as
	// TenantBucketsRequired/tenant buckets are enabled at all. STS calls
	// themselves use the AWS SDK's default credential chain (kurra's
	// own compute identity, e.g. an EKS IRSA role) — there's no separate
	// static credential to configure for this.
	AWSAssumerRoleARN string

	// TenantBucketsRequired, when true, wires cache.Gateway.Buckets so
	// every tenant MUST configure their own bucket (auth_mode
	// "assume_role" or "static") before pull-through-cache works at all —
	// no falling back to the deployment's shared default Storage. Off by
	// default: a self-hosted/single-tenant install (make dev-up, make
	// run) works zero-config against the shared default bucket, exactly
	// as before this existed. Turn this on for a real multi-tenant SaaS
	// deployment where sharing kurra's own bucket across tenants would
	// violate a customer's own data-isolation/compliance expectations —
	// see cache.Gateway.storageFor.
	TenantBucketsRequired bool

	// AllowPrivateUpstreams, when true, lets a tenant-configured outbound
	// fetch target (a mirror registry's upstream URL) resolve to a
	// loopback/link-local/private/unspecified/multicast address —
	// otherwise rejected at
	// write time (api.IsSafeUpstreamHost) as an SSRF vector, since a
	// self-signup multi-tenant SaaS tenant is not an automatically-
	// trusted actor and a real deployment's own infrastructure
	// typically lives on private/RFC1918 addressing. Off by default;
	// local dev/functional-test tooling that deliberately points a
	// tenant upstream at a loopback-adjacent address (e.g.
	// tests/docker/example/run.sh's host.docker.internal:<port>) sets
	// this explicitly rather than the default being permissive.
	AllowPrivateUpstreams bool

	// TenantBucketPresignTTL bounds how long a presigned OCI blob GET/PUT
	// URL (internal/api/oci.go) stays valid — long enough for a real
	// client to complete the transfer, short enough to bound a leaked
	// URL's blast radius. Independent of S3PresignTTL (operator-default
	// backend only).
	TenantBucketPresignTTL time.Duration

	// AdvisoryCacheTTL bounds how long a cached npm_advisory_cache row
	// (internal/advisory) is served without a fresh upstream check —
	// operational/cost tuning, not a per-tenant policy knob (the cache
	// itself isn't tenant-scoped either — see internal/advisory's
	// package doc). 6h is a starting default, unmeasured; a later
	// periodic sweep job refreshes proactively on a shorter interval, so
	// this is really just "how stale the safety net allows a row to get
	// between sweeps," not the primary freshness mechanism.
	AdvisoryCacheTTL time.Duration

	// AdvisorySweepInterval is how often the npm.advisory_sweep periodic
	// job (internal/advisory.SweepArgs, wired in
	// cmd/kurra/advisory_sweep.go) walks every npm (package, version)
	// kurra has ever cached and re-resolves its advisories — the "shorter
	// interval" referenced in AdvisoryCacheTTL's doc above. 1h is a
	// starting default, unmeasured; each sweep tick is cheap regardless
	// of how often it runs, since Resolver's own TTL gate means most
	// pairs cost nothing beyond a cache read on most ticks.
	AdvisorySweepInterval time.Duration

	// RegistryRetentionInterval is how often the job that purges removed
	// registries past their retention period runs
	// (internal/registries/retention).
	RegistryRetentionInterval time.Duration

	// MirrorCachePruneInterval is how often the job that evicts unused
	// cached files of mirror registries runs (internal/registries/cacheprune).
	MirrorCachePruneInterval time.Duration
	// AptCacheIdle is how long a cached apt package or source file of a
	// mirror may go unfetched before it is evicted, AptByHashIdle the same
	// for the by-hash index files, which are replaced with every change to
	// the repository and are not asked for again once the next one is out.
	// Zero keeps that kind of file forever.
	AptCacheIdle  time.Duration
	AptByHashIdle time.Duration

	// ApkPackageCacheIdle is how long a cached apk package of a mirror may
	// go unfetched before it is evicted, ApkIndexCacheIdle the same for a
	// cached index. Zero keeps that kind of file forever.
	ApkPackageCacheIdle time.Duration
	ApkIndexCacheIdle   time.Duration

	// NpmPendingGrace is how old a pending hosted-npm version row must be
	// before the reaper removes it as the leftover of a crashed publish, and
	// NpmReaperInterval how often the reaper runs
	// (internal/npmpackage/reaper).
	NpmPendingGrace   time.Duration
	NpmReaperInterval time.Duration

	// PyPIPendingGrace and PyPIReaperInterval are the same for pending
	// hosted-PyPI file rows (internal/pypipackage/reaper).
	PyPIPendingGrace   time.Duration
	PyPIReaperInterval time.Duration

	// CargoPendingGrace and CargoReaperInterval are the same for pending
	// hosted-Cargo version rows (internal/cargopackage/reaper).
	CargoPendingGrace   time.Duration
	CargoReaperInterval time.Duration

	// RubyGemsPendingGrace and RubyGemsReaperInterval are the same for pending
	// hosted-RubyGems version rows (internal/rubygemspackage/reaper).
	RubyGemsPendingGrace   time.Duration
	RubyGemsReaperInterval time.Duration

	// GoPendingGrace and GoReaperInterval are the same for pending hosted Go
	// module version rows (internal/gomodpackage/reaper).
	GoPendingGrace   time.Duration
	GoReaperInterval time.Duration

	// ComposerPendingGrace and ComposerReaperInterval are the same for pending
	// hosted Composer version rows (internal/composerpackage/reaper).
	ComposerPendingGrace   time.Duration
	ComposerReaperInterval time.Duration

	// NuGetPendingGrace and NuGetReaperInterval are the same for pending
	// hosted NuGet version rows (internal/nugetpackage/reaper).
	NuGetPendingGrace   time.Duration
	NuGetReaperInterval time.Duration

	// AptPoolGrace is how old an uploaded .deb that no package row references
	// must be before the apt reaper deletes it, and AptReaperInterval how
	// often it looks (internal/aptpackage/reaper).
	AptPoolGrace      time.Duration
	AptReaperInterval time.Duration

	// ApkPoolGrace and ApkReaperInterval are the same for uploaded .apk files
	// (internal/apkpackage/reaper).
	ApkPoolGrace      time.Duration
	ApkReaperInterval time.Duration

	// RPMPendingGrace and RPMReaperInterval are the same for pending hosted
	// RPM package rows (internal/rpmpackage/reaper).
	RPMPendingGrace   time.Duration
	RPMReaperInterval time.Duration

	// TerraformPendingGrace and TerraformReaperInterval are the same for
	// pending hosted Terraform module and provider version rows
	// (internal/terraformpackage/reaper).
	TerraformPendingGrace   time.Duration
	TerraformReaperInterval time.Duration

	// OCIGCInterval is how often the housekeeping of hosted Docker registries
	// runs: expired upload sessions, purging of removed images past their
	// retention, untagged cleanup and blob collection
	// (internal/ociregistry/gc). KURRA_OCI_GC_INTERVAL, default 1h.
	OCIGCInterval time.Duration

	// MavenPendingGrace and MavenReaperInterval are the same for pending
	// hosted Maven file claims (internal/mavenpackage/reaper).
	MavenPendingGrace   time.Duration
	MavenReaperInterval time.Duration

	// AdvisorySyncCheckTimeout bounds enterprise/advisoryquarantine.
	// Checker.Check's inline advisory-fetch-and-evaluate call on a
	// request's own goroutine, for both data sources it can compute
	// on-miss for: checkFirstPullNPM (internal/advisory.Resolver.Resolve
	// for a single pair) when a tenant has opted into
	// npm_advisory_quarantine_block_first_pull, and checkFirstPullOSV
	// (osv.Store.FindAffecting) when opted into
	// osv_quarantine_block_first_pull — see docs/npm/README.md's
	// "Advisory-driven quarantine" section and
	// the first-pull advisory gate design for the npm design
	// (checkFirstPullOSV follows the same shape). Only ever consulted for
	// a tenant that opted into one or the other; every other request
	// pays nothing. 3s is a starting default, unmeasured — same posture
	// as AdvisoryCacheTTL/AdvisorySweepInterval above, revisit with real
	// data. A timeout here fails open or closed depending on the
	// tenant's own npm_advisory_quarantine_fail_closed/
	// osv_quarantine_fail_closed setting — see Checker.Check's doc.
	AdvisorySyncCheckTimeout time.Duration

	// OSVQuarantineSweepInterval is how often the osv.quarantine_sweep
	// periodic job (enterprise/advisoryquarantine.SweepArgs, wired in
	// cmd/kurra/osv_quarantine_sweep_enterprise.go) walks every cached
	// cargo/go/maven/nuget (name, version) and re-evaluates it against
	// kurra's own OSV.dev sync — the proactive twin of
	// AdvisorySyncCheckTimeout's compute-on-miss path, catching an
	// artifact cached before its OSV advisory existed (see Sweep's own
	// doc for why this can't instead be a reactive hook off
	// enterprise/osvingest's ingestion). 1h is a starting default,
	// unmeasured, same reasoning as AdvisorySweepInterval.
	OSVQuarantineSweepInterval time.Duration

	// OSVProactiveEcosystems is the set of OSV ecosystems this deployment
	// syncs proactively, by OSV name (e.g. "npm", "PyPI", "crates.io"),
	// sorted and deduplicated. KURRA_OSV_PROACTIVE_ECOSYSTEMS, a
	// comma-separated list taking OSV or kurra ecosystem names in any case;
	// empty (the default) syncs none. An unsupported name fails Validate.
	// At startup the enterprise build enables exactly these and disables
	// every other, and only when the licence covers the whole deployment.
	OSVProactiveEcosystems []string

	// BaseURL is this kurra instance's own externally-reachable base
	// URL — needed by any login flow that has to register a fixed
	// redirect_uri/callback ahead of time with a third party (GitHub's
	// OAuth App, an enterprise SSO connection's IdP), unlike
	// internal/api.SelfBaseURL's per-request reconstruction used
	// elsewhere. Shared by internal/githubauth (see
	// cmd/kurra/github_auth.go) and enterprise/sso (see
	// cmd/kurra/sso_enterprise.go) rather than each reading their own
	// KURRA_BASE_URL, now that both need it.
	BaseURL string

	// RegistryBaseDomain is the DNS domain hostname-addressed registries
	// (OCI/Docker, Helm OCI, Terraform) are served under, as
	// <slug>.<RegistryBaseDomain> (KURRA_REGISTRY_BASE_DOMAIN). Empty
	// means such registries cannot be created. Validated by
	// registries.ParseBaseDomain.
	RegistryBaseDomain string

	// RegistryListenAddr, if set, starts a listener for hostname-addressed
	// registries (KURRA_REGISTRY_LISTEN_ADDR): requests for
	// <slug>.<RegistryBaseDomain> are routed to the registry with that
	// slug. Empty disables it. RegistryTLSCertFile and RegistryTLSKeyFile
	// (both or neither) make it serve TLS; without them it is plain HTTP,
	// for an ingress that terminates TLS.
	RegistryListenAddr  string
	RegistryTLSCertFile string
	RegistryTLSKeyFile  string

	// GitLabCIIssuer is the OIDC issuer enterprise/workloadidentity's
	// GitLabProvider performs discovery against — defaults to GitLab.com
	// itself, the common case; a self-hosted kurra deployment pointed at
	// a self-managed GitLab instance overrides this to that instance's
	// own base URL. Deployment-wide (operator-set config, same trust
	// level as KURRA_DATABASE_URL), not an org admin's self-service
	// input — unlike enterprise/sso.Connection.OIDCIssuer, there's no
	// per-org SSRF concern to design around here, only the usual
	// defense-in-depth of routing discovery through kurra's own
	// outbound-safe HTTP client. See
	// the workload identity design's "Extensibility" section.
	GitLabCIIssuer string

	// GitHubClientID/GitHubClientSecret/GitHubDefaultTenantID/
	// GitHubDefaultRole configure "Sign in with GitHub" —
	// internal/githubauth, kurra's OSS-baseline human login. Left with
	// GitHubClientID unset (the default) leaves the feature off entirely
	// — see githubauth.Config.Enabled and cmd/kurra/github_auth.go.
	// GitHubDefaultTenantID is left unset in the common case too: a
	// single-tenant (OSS) deployment auto-defaults to its one seeded
	// tenant (see cmd/kurra/github_auth.go's resolveDefaultTenant) — only
	// a deployment with more than one tenant, an enterprise-only
	// capability, needs to set this explicitly. GitHubDefaultRole
	// defaults to "reader" (the same role a manually-created tenant user
	// gets).
	//
	// GitHubAllowSignup opts into the SaaS self-signup path instead: a
	// GitHub login with no existing kurra account creates its own
	// Organization + Tenant + admin User rather than joining
	// GitHubDefaultTenantID — see githubauth.Config.Enabled and
	// githubauth.Handler.provision. Off by default so an existing
	// self-hosted deployment's GitHub login keeps only ever joining its
	// one configured tenant; when both this and GitHubDefaultTenantID
	// (explicit or auto-resolved) are set, the fixed tenant wins — a
	// pure self-signup deployment leaves GitHubDefaultTenantID unset.
	GitHubClientID        string
	GitHubClientSecret    string
	GitHubDefaultTenantID string
	GitHubDefaultRole     string
	GitHubAllowSignup     bool

	// SessionIdleTimeout/SessionMaxLifetime bound a browser session
	// (internal/session) — see the session auth design D8. A
	// session stops working after SessionIdleTimeout of no activity, or
	// SessionMaxLifetime after creation regardless of activity,
	// whichever comes first. Applies to every login flow that creates
	// one (internal/githubauth today), not just GitHub's.
	SessionIdleTimeout time.Duration
	SessionMaxLifetime time.Duration

	// WebUIEnabled gates whether the built web console (web/dist,
	// go:embed-ed — see internal/api/spa.go) is served at all, under
	// /dashboard/*. Off by default so this ships dark, matching
	// internal/githubauth's "only wire up when configured" convention —
	// see the frontend plan §9.
	WebUIEnabled bool

	// TelemetryEnabled gates internal/telemetry.Reporter's background
	// check-in — general product-usage reporting and (on an enterprise
	// build with a license loaded) revocation checking, both riding the
	// same report/response cycle. Unlike every other bool in this
	// struct, this one defaults to true (KURRA_TELEMETRY=disabled to opt
	// out) — see the telemetry design's "Decisions" section for
	// why. Read here (not a bare os.Getenv in cmd/kurra) because, unlike
	// the enterprise-only license env vars it replaces, this applies to
	// OSS builds too.
	TelemetryEnabled bool

	// TracingEnabled turns on OpenTelemetry trace export (OTLP/http via
	// go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp) —
	// see internal/observability.Setup. Off by default: a disabled tracer
	// provider is a genuine no-op (go.opentelemetry.io/otel/trace/noop),
	// so every instrumented call site in internal/cache/internal/api/
	// internal/db/internal/storage stays unconditional and free.
	// OTelExporterEndpoint/TraceSampleRatio are only consulted when this
	// is true. See the architecture doc.
	TracingEnabled bool

	// OTelExporterEndpoint is the OTLP/http collector kurra exports spans
	// to, as a full URL including scheme (e.g. "http://localhost:4318" for
	// a local Jaeger — see `make dev-otel` — or "https://otlp.example.com:4318"
	// for a TLS-terminated collector). Empty defers entirely to the
	// exporter's own standard OTEL_EXPORTER_OTLP_*/OTEL_EXPORTER_OTLP_TRACES_*
	// environment variables. Only consulted when TracingEnabled is true.
	OTelExporterEndpoint string

	// TraceSampleRatio is the fraction (0..1) of traces kurra actually
	// records and exports, via a ParentBased(TraceIDRatioBased) sampler —
	// a sampled-out request costs one random draw, not a full export. 1.0
	// (trace everything) is a reasonable default at kurra's traffic
	// volumes today; revisit once real production volume exists. Only
	// consulted when TracingEnabled is true.
	TraceSampleRatio float64

	// MetricsAddr, if set, starts a further listener (its own http.Server,
	// off by default) serving
	// Prometheus-format metrics at /metrics and Go's stdlib pprof profiles
	// at /debug/pprof/* — see internal/observability.NewDebugMux. Both
	// leak internal operational detail the way /healthz's minimal
	// {"status":"ok"} deliberately doesn't, and neither is authenticated,
	// so this is deliberately a separate address from Addr — bind
	// it to a private/internal-only interface, not a publicly reachable
	// one. Empty (the default) disables both entirely; every existing
	// deployment is unaffected.
	MetricsAddr string

	// RiverUIAddr, if set, starts a further listener (same off-by-default,
	// dedicated-http.Server pattern as MetricsAddr) serving
	// riverui — https://github.com/riverqueue/riverui — unauthenticated,
	// over internal/jobqueue's River-backed job queue. Local-dev/testing
	// scaffolding only: unlike MetricsAddr (which at least only leaks
	// operational detail), this exposes job args/results directly, and
	// has no auth of its own — never bind it to anything but a loopback
	// or otherwise private interface. Whether this stays past local
	// testing (an auth wrapper, or dropping it) is still open — see
	// the SBOM design. Empty (the default) disables it entirely.
	RiverUIAddr string

	// loadErrs collects values Load could not accept; see Validate.
	loadErrs []error
}

// Validate reports every configuration value Load rejected. The server
// refuses to start on a non-nil result.
func (c Config) Validate() error {
	return errors.Join(c.loadErrs...)
}

// ParseOSVProactiveEcosystems parses a KURRA_OSV_PROACTIVE_ECOSYSTEMS value:
// comma-separated OSV or kurra ecosystem names, blanks ignored. It returns
// the OSV names sorted and deduplicated, or an error naming every
// unsupported entry.
func ParseOSVProactiveEcosystems(raw string) ([]string, error) {
	seen := map[string]bool{}
	var out, unknown []string
	for _, name := range strings.Split(raw, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		eco, ok := osv.ResolveSyncEcosystem(name)
		if !ok {
			unknown = append(unknown, strconv.Quote(name))
			continue
		}
		if !seen[eco] {
			seen[eco] = true
			out = append(out, eco)
		}
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("KURRA_OSV_PROACTIVE_ECOSYSTEMS: unsupported ecosystem %s (supported: %s)",
			strings.Join(unknown, ", "), strings.Join(osv.SyncEcosystems(), ", "))
	}
	slices.Sort(out)
	return out, nil
}

// PublishLimits holds each ecosystem's largest accepted artifact in bytes
// (decoded npm tarball, PyPI file, .crate, Maven file, .nupkg, Go module
// zip, Terraform module archive). Handlers add their own framing allowance
// on top for the request body and answer 413 past either.
type PublishLimits struct {
	Npm   int64
	PyPI  int64
	Cargo int64
	Maven int64
	NuGet int64
	Go    int64

	RubyGems int64

	TerraformModule int64
	// TerraformProvider caps one platform zip of a provider upload.
	TerraformProvider int64

	Composer int64

	// RPM caps one .rpm file uploaded to a hosted RPM registry.
	RPM int64

	// Apt caps one .deb file uploaded to a hosted apt registry.
	Apt int64

	// Apk caps one .apk file uploaded to a hosted apk registry.
	Apk int64

	// OCIBlob caps one blob (a layer or config) pushed to a hosted Docker
	// registry.
	OCIBlob int64

	// HelmChart caps one chart archive or provenance file pushed or uploaded
	// to a hosted Helm registry.
	HelmChart int64
}

const (
	// DefaultNpmMaxPublishBytes: npmjs publishes no official limit
	// (UNVERIFIED); 100 MiB is a generous default.
	DefaultNpmMaxPublishBytes int64 = 100 << 20
	// DefaultPyPIMaxUploadBytes matches PyPI's documented default
	// ("100.0 MiB by default", https://pypi.org/help/#file-size-limit).
	DefaultPyPIMaxUploadBytes int64 = 100 << 20
	// DefaultCargoMaxPublishBytes matches crates.io ("a 10MB size limit on
	// the .crate file", https://doc.rust-lang.org/cargo/reference/publishing.html).
	DefaultCargoMaxPublishBytes int64 = 10 << 20
	// DefaultRubyGemsMaxPushBytes: rubygems.org documents no limit
	// (UNVERIFIED); 100 MiB, in line with the npm and PyPI defaults.
	DefaultRubyGemsMaxPushBytes int64 = 100 << 20
	// DefaultMavenMaxDeployBytes caps one deployed file at Central's whole
	// upload ("an archive up to 1GB in size",
	// https://central.sonatype.org/publish/publish-portal-upload/); Central
	// documents no per-file limit (UNVERIFIED).
	DefaultMavenMaxDeployBytes int64 = 1 << 30
	// DefaultNuGetMaxPushBytes matches nuget.org ("NuGet.org allows packages
	// up to 250MB", https://learn.microsoft.com/en-us/nuget/nuget-org/nuget-org-faq).
	DefaultNuGetMaxPushBytes int64 = 250 << 20
	// DefaultGoMaxUploadBytes matches golang.org/x/mod/zip.MaxZipFile, the
	// largest module zip the go command accepts (https://go.dev/ref/mod#zip-files).
	DefaultGoMaxUploadBytes int64 = 500 << 20
	// DefaultTerraformModuleMaxUploadBytes: neither the module registry
	// protocol nor HCP Terraform documents an archive limit (UNVERIFIED);
	// 100 MiB, in line with the npm and PyPI defaults.
	DefaultTerraformModuleMaxUploadBytes int64 = 100 << 20
	// DefaultTerraformProviderMaxUploadBytes caps one platform zip of a
	// provider. Provider binaries are large (the AWS provider's zips are about
	// 180 MB); 512 MiB leaves room to grow.
	DefaultTerraformProviderMaxUploadBytes int64 = 512 << 20
	// DefaultComposerMaxUploadBytes: Composer has no registry protocol for
	// uploads and Packagist documents no archive limit (UNVERIFIED); 100 MiB,
	// in line with the npm and PyPI defaults.
	DefaultComposerMaxUploadBytes int64 = 100 << 20
	// DefaultRPMMaxUploadBytes: rpm documents no package size limit, and
	// distribution packages with debug symbols or bundled data run to
	// hundreds of megabytes; 1 GiB leaves room.
	DefaultRPMMaxUploadBytes int64 = 1 << 30
	// DefaultAptMaxUploadBytes: Debian policy sets no package size limit and
	// archives carry packages of several hundred megabytes; 1 GiB leaves room.
	DefaultAptMaxUploadBytes int64 = 1 << 30
	// DefaultApkMaxUploadBytes: Alpine sets no package size limit; 1 GiB leaves
	// room for packages that bundle toolchains or data.
	DefaultApkMaxUploadBytes int64 = 1 << 30
	// DefaultOCIMaxBlobBytes: the distribution spec sets no blob limit, and
	// layers of machine-learning images run to tens of gigabytes.
	DefaultOCIMaxBlobBytes int64 = 50 << 30
	// DefaultHelmMaxChartBytes: Helm documents no chart size limit, and
	// charts are configuration, not images; 100 MiB, in line with the npm and
	// PyPI defaults.
	DefaultHelmMaxChartBytes int64 = 100 << 20
)

// OCI (Docker/Helm) mirrors are not operator-configured here — a tenant
// defines its own via the registries admin API, dispatched by hostname (see
// internal/api's NewOCIHostHandler); see the architecture doc.

// Load reads configuration from environment variables, applying defaults
// suitable for local development.
func Load() Config {
	cfg := Config{
		Addr:          getEnv("KURRA_ADDR", ":8080"),
		Environment:   getEnv("KURRA_ENV", "dev"),
		DatabaseURL:   getEnv("KURRA_DATABASE_URL", "postgres://kurra:kurra@localhost:5432/kurra?sslmode=disable"),
		TLSCertFile:   getEnv("KURRA_TLS_CERT_FILE", ""),
		TLSKeyFile:    getEnv("KURRA_TLS_KEY_FILE", ""),
		URLSigningKey: getEnv("KURRA_URL_SIGNING_KEY", ""),
		// Defaults mirror internal/cache's own
		// defaultUpstreamRate/defaultUpstreamBurst — kept as separate
		// literals here rather than imported, since config is otherwise a
		// leaf package with no internal dependencies.
		UpstreamRateLimit: getEnvFloat("KURRA_UPSTREAM_RATE_LIMIT", 5.0),
		UpstreamRateBurst: getEnvInt("KURRA_UPSTREAM_RATE_BURST", 10),

		BootstrapTokenFile: getEnv("KURRA_BOOTSTRAP_TOKEN_FILE", "./bootstrap-admin-token"),
		BootstrapTokenTTL:  getEnvDuration("KURRA_BOOTSTRAP_TOKEN_TTL", 24*time.Hour),

		CredentialEncryptionKey: getEnv("KURRA_CREDENTIAL_ENCRYPTION_KEY", ""),

		// Fallback-only defaults — see TenantRateLimit's doc comment.
		// Moderate: roomy enough not to surprise a tenant under normal
		// usage; revisit once real traffic data exists.
		TenantRateLimit:        getEnvFloat("KURRA_TENANT_RATE_LIMIT", 20.0),
		TenantRateBurst:        getEnvInt("KURRA_TENANT_RATE_BURST", 40),
		TenantConcurrencyLimit: getEnvInt("KURRA_TENANT_CONCURRENCY_LIMIT", 20),

		PublishLimits: PublishLimits{
			Npm:   getEnvBytes("KURRA_NPM_MAX_PUBLISH_BYTES", DefaultNpmMaxPublishBytes),
			PyPI:  getEnvBytes("KURRA_PYPI_MAX_UPLOAD_BYTES", DefaultPyPIMaxUploadBytes),
			Cargo: getEnvBytes("KURRA_CARGO_MAX_PUBLISH_BYTES", DefaultCargoMaxPublishBytes),
			Maven: getEnvBytes("KURRA_MAVEN_MAX_DEPLOY_BYTES", DefaultMavenMaxDeployBytes),
			NuGet: getEnvBytes("KURRA_NUGET_MAX_PUSH_BYTES", DefaultNuGetMaxPushBytes),
			Go:    getEnvBytes("KURRA_GO_MAX_UPLOAD_BYTES", DefaultGoMaxUploadBytes),

			RubyGems: getEnvBytes("KURRA_RUBYGEMS_MAX_PUSH_BYTES", DefaultRubyGemsMaxPushBytes),

			TerraformModule:   getEnvBytes("KURRA_TERRAFORM_MODULE_MAX_UPLOAD_BYTES", DefaultTerraformModuleMaxUploadBytes),
			TerraformProvider: getEnvBytes("KURRA_TERRAFORM_PROVIDER_MAX_UPLOAD_BYTES", DefaultTerraformProviderMaxUploadBytes),

			Composer: getEnvBytes("KURRA_COMPOSER_MAX_UPLOAD_BYTES", DefaultComposerMaxUploadBytes),

			RPM: getEnvBytes("KURRA_RPM_MAX_UPLOAD_BYTES", DefaultRPMMaxUploadBytes),

			Apt: getEnvBytes("KURRA_APT_MAX_UPLOAD_BYTES", DefaultAptMaxUploadBytes),

			Apk: getEnvBytes("KURRA_APK_MAX_UPLOAD_BYTES", DefaultApkMaxUploadBytes),

			OCIBlob: getEnvBytes("KURRA_OCI_MAX_BLOB_BYTES", DefaultOCIMaxBlobBytes),

			HelmChart: getEnvBytes("KURRA_HELM_MAX_CHART_BYTES", DefaultHelmMaxChartBytes),
		},

		S3Endpoint:        getEnv("KURRA_S3_ENDPOINT", ""),
		S3PublicEndpoint:  getEnv("KURRA_S3_PUBLIC_ENDPOINT", ""),
		S3Bucket:          getEnv("KURRA_S3_BUCKET", ""),
		S3Region:          getEnv("KURRA_S3_REGION", "us-east-1"),
		S3AccessKeyID:     getEnv("KURRA_S3_ACCESS_KEY_ID", ""),
		S3SecretAccessKey: getEnv("KURRA_S3_SECRET_ACCESS_KEY", ""),
		S3ForcePathStyle:  getEnvBool("KURRA_S3_FORCE_PATH_STYLE"),
		S3PresignTTL:      getEnvDuration("KURRA_S3_PRESIGN_TTL", 15*time.Minute),

		AWSRegion:              getEnv("KURRA_AWS_REGION", "us-east-1"),
		AWSAssumerRoleARN:      getEnv("KURRA_AWS_ASSUMER_ROLE_ARN", ""),
		TenantBucketsRequired:  getEnvBool("KURRA_TENANT_BUCKETS_REQUIRED"),
		AllowPrivateUpstreams:  getEnvBool("KURRA_ALLOW_PRIVATE_UPSTREAMS"),
		TenantBucketPresignTTL: getEnvDuration("KURRA_TENANT_BUCKET_PRESIGN_TTL", 15*time.Minute),

		AdvisoryCacheTTL:           getEnvDuration("KURRA_ADVISORY_CACHE_TTL", 6*time.Hour),
		AdvisorySweepInterval:      getEnvDuration("KURRA_ADVISORY_SWEEP_INTERVAL", time.Hour),
		RegistryRetentionInterval:  getEnvDuration("KURRA_REGISTRY_RETENTION_INTERVAL", time.Hour),
		MirrorCachePruneInterval:   getEnvDuration("KURRA_MIRROR_CACHE_PRUNE_INTERVAL", 6*time.Hour),
		AptCacheIdle:               getEnvDuration("KURRA_APT_CACHE_IDLE", 30*24*time.Hour),
		AptByHashIdle:              getEnvDuration("KURRA_APT_BYHASH_IDLE", 3*24*time.Hour),
		ApkPackageCacheIdle:        getEnvDuration("KURRA_APK_PACKAGE_CACHE_IDLE", 30*24*time.Hour),
		ApkIndexCacheIdle:          getEnvDuration("KURRA_APK_INDEX_CACHE_IDLE", 3*24*time.Hour),
		NpmPendingGrace:            getEnvDuration("KURRA_NPM_PENDING_GRACE", 15*time.Minute),
		NpmReaperInterval:          getEnvDuration("KURRA_NPM_REAPER_INTERVAL", 5*time.Minute),
		PyPIPendingGrace:           getEnvDuration("KURRA_PYPI_PENDING_GRACE", 15*time.Minute),
		PyPIReaperInterval:         getEnvDuration("KURRA_PYPI_REAPER_INTERVAL", 5*time.Minute),
		CargoPendingGrace:          getEnvDuration("KURRA_CARGO_PENDING_GRACE", 15*time.Minute),
		CargoReaperInterval:        getEnvDuration("KURRA_CARGO_REAPER_INTERVAL", 5*time.Minute),
		RubyGemsPendingGrace:       getEnvDuration("KURRA_RUBYGEMS_PENDING_GRACE", 15*time.Minute),
		RubyGemsReaperInterval:     getEnvDuration("KURRA_RUBYGEMS_REAPER_INTERVAL", 5*time.Minute),
		GoPendingGrace:             getEnvDuration("KURRA_GO_PENDING_GRACE", 15*time.Minute),
		GoReaperInterval:           getEnvDuration("KURRA_GO_REAPER_INTERVAL", 5*time.Minute),
		ComposerPendingGrace:       getEnvDuration("KURRA_COMPOSER_PENDING_GRACE", 15*time.Minute),
		ComposerReaperInterval:     getEnvDuration("KURRA_COMPOSER_REAPER_INTERVAL", 5*time.Minute),
		NuGetPendingGrace:          getEnvDuration("KURRA_NUGET_PENDING_GRACE", 15*time.Minute),
		NuGetReaperInterval:        getEnvDuration("KURRA_NUGET_REAPER_INTERVAL", 5*time.Minute),
		AptPoolGrace:               getEnvDuration("KURRA_APT_POOL_GRACE", time.Hour),
		AptReaperInterval:          getEnvDuration("KURRA_APT_REAPER_INTERVAL", 15*time.Minute),
		ApkPoolGrace:               getEnvDuration("KURRA_APK_POOL_GRACE", time.Hour),
		ApkReaperInterval:          getEnvDuration("KURRA_APK_REAPER_INTERVAL", 15*time.Minute),
		RPMPendingGrace:            getEnvDuration("KURRA_RPM_PENDING_GRACE", 15*time.Minute),
		RPMReaperInterval:          getEnvDuration("KURRA_RPM_REAPER_INTERVAL", 5*time.Minute),
		TerraformPendingGrace:      getEnvDuration("KURRA_TERRAFORM_PENDING_GRACE", 15*time.Minute),
		TerraformReaperInterval:    getEnvDuration("KURRA_TERRAFORM_REAPER_INTERVAL", 5*time.Minute),
		OCIGCInterval:              getEnvDuration("KURRA_OCI_GC_INTERVAL", time.Hour),
		MavenPendingGrace:          getEnvDuration("KURRA_MAVEN_PENDING_GRACE", 15*time.Minute),
		MavenReaperInterval:        getEnvDuration("KURRA_MAVEN_REAPER_INTERVAL", 5*time.Minute),
		AdvisorySyncCheckTimeout:   getEnvDuration("KURRA_ADVISORY_SYNC_CHECK_TIMEOUT", 3*time.Second),
		OSVQuarantineSweepInterval: getEnvDuration("KURRA_OSV_QUARANTINE_SWEEP_INTERVAL", time.Hour),

		BaseURL: getEnv("KURRA_BASE_URL", ""),

		RegistryBaseDomain: getEnv("KURRA_REGISTRY_BASE_DOMAIN", ""),

		RegistryListenAddr:  getEnv("KURRA_REGISTRY_LISTEN_ADDR", ""),
		RegistryTLSCertFile: getEnv("KURRA_REGISTRY_TLS_CERT_FILE", ""),
		RegistryTLSKeyFile:  getEnv("KURRA_REGISTRY_TLS_KEY_FILE", ""),

		GitLabCIIssuer: getEnv("KURRA_GITLAB_CI_ISSUER", "https://gitlab.com"),

		GitHubClientID:        getEnv("KURRA_GITHUB_CLIENT_ID", ""),
		GitHubClientSecret:    getEnv("KURRA_GITHUB_CLIENT_SECRET", ""),
		GitHubDefaultTenantID: getEnv("KURRA_GITHUB_DEFAULT_TENANT_ID", ""),
		GitHubDefaultRole:     getEnv("KURRA_GITHUB_DEFAULT_ROLE", "reader"),
		GitHubAllowSignup:     getEnvBool("KURRA_GITHUB_ALLOW_SIGNUP"),

		// Defaults: a work-day's worth of inactivity signs a session
		// out; 30 days is the outside bound regardless, matching a
		// fairly ordinary "remember me" posture. Revisit once
		// the session auth design D9's org-level override exists.
		SessionIdleTimeout: getEnvDuration("KURRA_SESSION_IDLE_TIMEOUT", 24*time.Hour),
		SessionMaxLifetime: getEnvDuration("KURRA_SESSION_MAX_LIFETIME", 30*24*time.Hour),

		WebUIEnabled: getEnvBool("KURRA_WEB_UI_ENABLED"),

		// TelemetryEnabled is the one config flag in this struct that
		// defaults to true rather than false — see
		// the telemetry design's "Decisions" section for why
		// opt-in-by-default was chosen over opt-out. KURRA_TELEMETRY
		// mirrors the retired enterprise-only KURRA_LICENSE_TELEMETRY's
		// "enabled"/"disabled" string convention rather than a bare bool,
		// since it's the one already-established precedent in this
		// codebase for this exact kind of check-in toggle.
		TelemetryEnabled: getEnv("KURRA_TELEMETRY", "enabled") != "disabled",

		TracingEnabled:       getEnvBool("KURRA_TRACING_ENABLED"),
		OTelExporterEndpoint: getEnv("KURRA_OTEL_EXPORTER_ENDPOINT", ""),
		TraceSampleRatio:     getEnvFloat("KURRA_TRACE_SAMPLE_RATIO", 1.0),
		MetricsAddr:          getEnv("KURRA_METRICS_ADDR", ""),
		RiverUIAddr:          getEnv("KURRA_RIVERUI_ADDR", ""),
	}

	ecosystems, err := ParseOSVProactiveEcosystems(os.Getenv("KURRA_OSV_PROACTIVE_ECOSYSTEMS"))
	if err != nil {
		cfg.loadErrs = append(cfg.loadErrs, err)
	}
	cfg.OSVProactiveEcosystems = ecosystems
	return cfg
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func getEnvFloat(key string, fallback float64) float64 {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return fallback
	}
	return f
}

func getEnvInt(key string, fallback int) int {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return i
}

// getEnvBytes reads a positive byte count; unset, unparseable or <= 0 falls back.
func getEnvBytes(key string, fallback int64) int64 {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

// getEnvBool defaults to false unset or unparseable — every flag this
// reads is opt-in, so there's never been a need for a true fallback.
func getEnvBool(key string) bool {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return false
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false
	}
	return b
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}
