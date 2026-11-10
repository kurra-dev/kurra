// Package config loads kurra's runtime configuration from environment
// variables.
package config

import (
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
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

	// DBMaxOpenConns, DBMaxIdleConns and DBConnMaxIdleTime bound the request
	// path's connection pool (KURRA_DB_MAX_OPEN_CONNS, default 64;
	// KURRA_DB_MAX_IDLE_CONNS, default 64; KURRA_DB_CONN_MAX_IDLE_TIME,
	// default 5m). Background ingestion and the job queue have pools of
	// their own on top. Size the open cap times the replica count, plus
	// those pools, within the server's max_connections.
	DBMaxOpenConns    int
	DBMaxIdleConns    int
	DBConnMaxIdleTime time.Duration

	// TLSCertFile and TLSKeyFile, if both set, make the server listen with
	// TLS. Optional — most ecosystem client tooling works fine without it,
	// but Go modules is a hard requirement: the go tool refuses to send
	// any credentials (bearer, Basic, netrc) to a plain-http GOPROXY. See
	// the architecture doc.
	TLSCertFile string
	TLSKeyFile  string

	// BootstrapTokenFile is where the server's bootstrap step writes the
	// plaintext of the one-time admin token it mints on a fresh, empty
	// database — never logged, only written here (mode 0600), mirroring
	// cmd/devseed's own tokenFilePath convention. BootstrapTokenTTL bounds
	// how long that token stays valid before VerifyToken starts treating
	// it as invalid, same as any other TokenExpirer-minted token — see
	// internal/app's bootstrap doc for the full lifecycle (this TTL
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
	// internal/cache.Gateway applies to each tenant's artifact fetches per
	// upstream registry, a politeness ceiling on top of the in-flight caps;
	// UpstreamMetadataRateLimit and UpstreamMetadataRateBurst are the
	// separate budget for metadata reads (documents, indexes, existence
	// probes). Rates are in requests/second; 0 disables that budget. See
	// cache.WithUpstreamRateLimit and cache.WithUpstreamMetadataRateLimit.
	UpstreamRateLimit         float64
	UpstreamRateBurst         int
	UpstreamMetadataRateLimit float64
	UpstreamMetadataRateBurst int

	// UpstreamMaxInflightPerHost caps the calls open at once toward one
	// upstream host, per replica and separately for artifacts and metadata; 0
	// turns the cap off. UpstreamQueueWait is how long a call waits for a slot
	// before it is refused; 0 refuses at once. See cache.WithUpstreamInflight.
	UpstreamMaxInflightPerHost int
	UpstreamQueueWait          time.Duration
	// UpstreamFairQueuing hands upstream slots out fairly between tenants,
	// and pauses, breaks off from and adapts to a struggling upstream (on by
	// default); off, each cap is a first-come line. See
	// cache.WithUpstreamFairQueuing.
	UpstreamFairQueuing        bool
	upstreamFairQueuingInvalid bool
	// UpstreamHostLimits overrides the caps and rate ceiling of individual
	// upstream hosts (KURRA_UPSTREAM_HOST_LIMITS). See
	// cache.WithUpstreamHostLimits.
	UpstreamHostLimits    map[string]UpstreamHostLimit
	upstreamHostLimitsErr error

	configFiles   *fileValues
	configFileErr error
	// RemovedSettings lists the retired settings still set, for a warning at
	// start.
	RemovedSettings []string

	// UpstreamMaxInflightTotal caps the artifact calls open at once on this
	// replica, toward every host and from every tenant together, to bound
	// the memory fills hold; 0 turns it off. Unset it is
	// UpstreamMaxInflightTotalFromMemory, and the cap is derived from the Go
	// memory limit at start. See cache.WithUpstreamInflightTotal.
	UpstreamMaxInflightTotal int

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

	// kurra has no storage of its own: every tenant configures its own
	// bucket (PUT /tenants/{id}/bucket), and kurra starts with none.

	// AWSRegion is the region internal/bucket's shared STS client is
	// built against — independent of each tenant's own bucket region
	// (from their bucket config row). The STS client is only built once a
	// tenant uses auth_mode "assume_role".
	AWSRegion string

	// AWSAssumerRoleARN is kurra's own IAM role ARN — the Principal a
	// tenant's bucket-owning IAM role's trust policy must allow to
	// sts:AssumeRole (with that tenant's own ExternalID) into it.
	// Templated into PUT /tenants/{id}/bucket's response (see
	// internal/api/bucket.go). Empty (the default) means a tenant can't
	// use auth_mode "assume_role" (rejected by validation) — they can
	// still use auth_mode "static" (any S3-compatible endpoint, a
	// long-lived access key, no AWS account needed at all). STS calls
	// themselves use the AWS SDK's default credential chain (kurra's
	// own compute identity, e.g. an EKS IRSA role) — there's no separate
	// static credential to configure for this.
	AWSAssumerRoleARN string

	// AllowHTTPPublicEndpoint lets a tenant bucket's public_endpoint use
	// plain http. Off by default: apt and the go command refuse an
	// https-to-http redirect, and a presigned URL sent over http can be read
	// on the wire. For dev and test stacks only.
	AllowHTTPPublicEndpoint bool

	// RedirectMinBytes is the smallest object a registry in redirect
	// delivery mode sends to storage with a 307; smaller objects stream,
	// since the extra round trip costs more than the bytes.
	RedirectMinBytes int64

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

	// PresignTTL bounds how long a presigned download URL stays valid: long
	// enough for a client to start the transfer, short enough to bound a
	// leaked URL. Greater than zero and at most 7 days, S3's own limit. A
	// bucket reached through an assumed role signs for at most 45 minutes,
	// the part of its one-hour session it can guarantee.
	PresignTTL time.Duration

	// SettingsCacheTTL bounds how long a tenant's effective settings are
	// cached per process, i.e. how long a settings change can take to reach
	// the request path. Greater than zero.
	SettingsCacheTTL time.Duration

	// UsageFlushInterval is how often metered usage is written to the
	// database; a process that dies loses at most this much of it. Greater
	// than zero and at most MaxUsageFlushInterval.
	UsageFlushInterval time.Duration

	// MetadataFreshness is how long a live-proxied metadata document is
	// served from memory without asking the upstream again; an upstream
	// Cache-Control may shorten it. Zero asks on every request.
	// MetadataStaleWhileRevalidate is how much longer an older copy is still
	// served while one background request revalidates it. Both at least zero.
	MetadataFreshness            time.Duration
	MetadataStaleWhileRevalidate time.Duration

	// ShutdownTimeout is the time a SIGINT/SIGTERM gives running jobs and the
	// final writes after the accept grace; its last 5 seconds are kept for
	// the final writes and closing the database. At least MinShutdownTimeout.
	ShutdownTimeout time.Duration

	// ShutdownDrainTimeout is how long, after the accept grace, requests in
	// flight (downloads above all) may keep going before their connections
	// are reset. The data-plane listeners get the longer of it and
	// ShutdownTimeout less 5 seconds, and the final writes keep 5 seconds
	// after the drain, so the whole shutdown takes up to the accept grace
	// plus the longer of ShutdownTimeout and this plus 5 seconds. An
	// orchestrator's termination grace period must outlast that, plus any
	// pre-stop delay and a few seconds. Zero leaves the listeners
	// ShutdownTimeout's window. Zero or more.
	ShutdownDrainTimeout time.Duration

	// ShutdownAcceptGrace is how long, after a SIGINT/SIGTERM, the listeners
	// keep accepting and serving with readiness already failing and
	// keep-alives off, so a load balancer can take the instance out before
	// it stops accepting. It comes before ShutdownTimeout, not out of it. Zero
	// or more.
	ShutdownAcceptGrace time.Duration

	// MemoryLimitRatio is the share of the container's memory limit set as
	// the Go runtime's soft memory limit at start; 0 sets none. An explicit
	// GOMEMLIMIT always wins. Between 0 and 1.
	MemoryLimitRatio float64

	// HTTPIdleTimeout is how long every listener keeps an idle keep-alive
	// connection open. It must stay above the upstream keep-alive timeout of
	// whatever proxies to kurra (nginx and AWS ALB 60s, Traefik 90s), or the
	// proxy can send a request on a connection kurra is closing and answer it
	// 502. Greater than zero.
	HTTPIdleTimeout time.Duration

	// HTTPMaxHeaderBytes caps the request line and headers of one request on
	// every listener; a request over it is answered 431. At least
	// MinHTTPMaxHeaderBytes.
	HTTPMaxHeaderBytes int

	// StorageReadIdleTimeout is how long a read of a stored object may wait
	// for the bucket to send more of it before the read fails. Greater than
	// zero.
	StorageReadIdleTimeout time.Duration

	// StorageWriteStallTimeout is how long a write of a fetched file to the
	// bucket may go without taking more of it, or without finishing once it
	// has all of it, before the write is abandoned. Greater than zero.
	StorageWriteStallTimeout time.Duration

	// SpoolDir is the local directory a cold file is held in while it is
	// fetched, checked and served to the requests waiting on it. An
	// absolute path; the system's temp directory when unset.
	SpoolDir string

	// SpoolBudgetBytes is the disk, in bytes, the files held in SpoolDir may
	// take between them. A file whose checks read its bytes is answered 503
	// while it is full. Greater than zero, and below the size of the volume
	// SpoolDir is on.
	SpoolBudgetBytes int64

	// SpoolMaxFileBytes is the largest file held in SpoolDir whole; a larger
	// one is stored without a local copy, so it is not checked on its bytes.
	// Greater than zero.
	SpoolMaxFileBytes int64

	// SpoolServeBudgetBytes is the disk, in bytes, committed files may hold
	// in SpoolDir while the requests that waited on them read them, apart
	// from SpoolBudgetBytes; a file with no room is read from storage, and
	// readers move to storage once it is past four fifths full. Greater than
	// zero; with SpoolBudgetBytes, below the size of the volume.
	SpoolServeBudgetBytes int64

	// SpoolWait is how long a cold fill waits for room in SpoolBudgetBytes,
	// when it starts and while it runs, before it is sent to storage from
	// memory or answered 503. Zero does not wait.
	SpoolWait time.Duration

	// FillDirectMax caps the cold fills on this replica that send a file to
	// storage from memory, three parts each, when the spool cannot hold it;
	// 0 derives it from the Go memory limit. FillPartWorkers is the parts one
	// fill sends at once. StoragePartSizeBytes is the part size, 0 for S3's
	// 5 MiB minimum. See cache.WithFillParts.
	FillDirectMax        int
	FillPartWorkers      int
	StoragePartSizeBytes int64
	// FillMaxChecking caps the cold fills on this replica that check and
	// commit their file at once, once it has arrived; 0 is four per CPU, at
	// least 16. See cache.WithFillChecks.
	FillMaxChecking int

	// HTTPWriteIdleTimeout is how long one write of a streamed artifact body
	// may wait on a client that has stopped reading before the connection is
	// cut. It bounds each write, not the whole response, so a slow download
	// that keeps reading is never cut. Greater than zero.
	HTTPWriteIdleTimeout time.Duration

	// HTTPBodyIdleTimeout is how long a request body (an upload, a publish)
	// may go without sending a byte before kurra gives up on it. It bounds a
	// stall, not the whole upload, which may take as long as it keeps moving.
	// Greater than zero.
	HTTPBodyIdleTimeout time.Duration

	// HTTPBodyMinRate is the slowest a request body may arrive, in bytes per
	// second, measured over windows of HTTPBodyIdleTimeout spent waiting for
	// it; 0 sets no floor. Zero or more.
	HTTPBodyMinRate int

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
	// internal/app/advisory_sweep.go) walks every npm (package, version)
	// kurra has ever cached and re-resolves its advisories — the "shorter
	// interval" referenced in AdvisoryCacheTTL's doc above. 1h is a
	// starting default, unmeasured; each sweep tick is cheap regardless
	// of how often it runs, since Resolver's own TTL gate means most
	// pairs cost nothing beyond a cache read on most ticks.
	AdvisorySweepInterval time.Duration

	// JobsCompletedRetention is how long completed background jobs stay
	// listed before the queue prunes them.
	JobsCompletedRetention time.Duration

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
	// (internal/pendingreaper).
	NpmPendingGrace   time.Duration
	NpmReaperInterval time.Duration

	// PyPIPendingGrace and PyPIReaperInterval are the same for pending
	// hosted-PyPI file rows (internal/pendingreaper).
	PyPIPendingGrace   time.Duration
	PyPIReaperInterval time.Duration

	// CargoPendingGrace and CargoReaperInterval are the same for pending
	// hosted-Cargo version rows (internal/pendingreaper).
	CargoPendingGrace   time.Duration
	CargoReaperInterval time.Duration

	// RubyGemsPendingGrace and RubyGemsReaperInterval are the same for pending
	// hosted-RubyGems version rows (internal/pendingreaper).
	RubyGemsPendingGrace   time.Duration
	RubyGemsReaperInterval time.Duration

	// GoPendingGrace and GoReaperInterval are the same for pending hosted Go
	// module version rows (internal/pendingreaper).
	GoPendingGrace   time.Duration
	GoReaperInterval time.Duration

	// ComposerPendingGrace and ComposerReaperInterval are the same for pending
	// hosted Composer version rows (internal/pendingreaper).
	ComposerPendingGrace   time.Duration
	ComposerReaperInterval time.Duration

	// NuGetPendingGrace and NuGetReaperInterval are the same for pending
	// hosted NuGet version rows (internal/pendingreaper).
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
	// RPM package rows (internal/pendingreaper).
	RPMPendingGrace   time.Duration
	RPMReaperInterval time.Duration

	// TerraformPendingGrace and TerraformReaperInterval are the same for
	// pending hosted Terraform module and provider version rows
	// (internal/pendingreaper).
	TerraformPendingGrace   time.Duration
	TerraformReaperInterval time.Duration

	// OCIGCInterval is how often the housekeeping of hosted Docker registries
	// runs: expired upload sessions, purging of removed images past their
	// retention, untagged cleanup and blob collection
	// (internal/ociregistry/gc). KURRA_OCI_GC_INTERVAL, default 1h.
	OCIGCInterval time.Duration

	// MavenPendingGrace and MavenReaperInterval are the same for pending
	// hosted Maven file claims (internal/pendingreaper).
	MavenPendingGrace   time.Duration
	MavenReaperInterval time.Duration

	// AdvisorySyncCheckTimeout bounds enterprise/advisoryblock.
	// Checker.Check's inline advisory-fetch-and-evaluate call on a
	// request's own goroutine, for both data sources it can compute
	// on-miss for: checkFirstPullNPM (internal/advisory.Resolver.Resolve
	// for a single pair) when a tenant has opted into
	// advisory_block_first_pull, and checkFirstPullOSV
	// (osv.Store.FindAffecting) under the same setting — see docs/npm/README.md's
	// advisory-driven blocking section. Only ever consulted for
	// a tenant that opted into one or the other; every other request
	// pays nothing. 3s is a starting default, unmeasured — same posture
	// as AdvisoryCacheTTL/AdvisorySweepInterval above, revisit with real
	// data. A timeout here fails open or closed depending on the
	// tenant's own advisory_fail_closed setting — see Checker.Check's doc.
	AdvisorySyncCheckTimeout time.Duration

	// OSVBlockSweepInterval is how often the osv.block_sweep periodic job
	// walks every cached cargo/go/maven/nuget (name, version) and
	// re-evaluates it against kurra's own OSV.dev sync — the proactive
	// counterpart of AdvisorySyncCheckTimeout's compute-on-miss path,
	// catching an artifact cached before its OSV advisory existed. 1h is a
	// starting default, unmeasured, same reasoning as AdvisorySweepInterval.
	OSVBlockSweepInterval time.Duration

	// OSVIndexInterval is how often advisory.osv_index matches every cached
	// non-npm version against synced OSV data for the security advisories
	// list.
	OSVIndexInterval time.Duration

	// OSVSyncEnabled (KURRA_OSV_SYNC_ENABLED, default true) runs the
	// background sync that keeps the OSV advisory data current. Set false
	// for an air-gapped install; the sync of every ecosystem then stops.
	OSVSyncEnabled bool

	// osvSyncEnabledInvalid records a KURRA_OSV_SYNC_ENABLED value that is
	// not a boolean, which Validate refuses rather than reading as the
	// default.
	osvSyncEnabledInvalid bool

	// EPSSEnabled (KURRA_EPSS_ENABLED, default true) runs the background job
	// that downloads the FIRST.org EPSS scores shown next to advisories. Set
	// false for an air-gapped install; no job is registered and no fetch is made.
	EPSSEnabled bool

	// epssEnabledInvalid records a KURRA_EPSS_ENABLED value that is not a
	// boolean, which Validate refuses rather than reading as the default.
	epssEnabledInvalid bool

	// KEVEnabled (KURRA_KEV_ENABLED, default true) runs the background job
	// that downloads CISA's Known Exploited Vulnerabilities catalogue shown
	// next to advisories. Set false for an air-gapped install; no job is
	// registered and no fetch is made. Entries already loaded keep showing.
	KEVEnabled bool

	// kevEnabledInvalid records a KURRA_KEV_ENABLED value that is not a
	// boolean, which Validate refuses rather than reading as the default.
	kevEnabledInvalid bool

	// HomebrewMetadataEnabled (KURRA_HOMEBREW_METADATA_ENABLED, default true)
	// serves Homebrew's signed formula metadata at /homebrew/api/, without
	// authentication, for brew's HOMEBREW_API_DOMAIN. Each replica fetches
	// the files from formulae.brew.sh when asked. Off, the route is a 404;
	// the job that seeds the bottle map runs either way.
	HomebrewMetadataEnabled bool

	// homebrewMetadataEnabledInvalid records a KURRA_HOMEBREW_METADATA_ENABLED
	// value that is not a boolean.
	homebrewMetadataEnabledInvalid bool

	// HomebrewMetadataDir (KURRA_HOMEBREW_METADATA_DIR) is where a replica
	// keeps its copies of the metadata files, in a directory of its own it
	// creates there: an absolute path; the system's temp directory when
	// unset. Nothing else in it is touched.
	HomebrewMetadataDir string

	// HomebrewMetadataBudgetBytes (KURRA_HOMEBREW_METADATA_BUDGET_BYTES,
	// default 1 GiB) is the disk those copies may take, each kept with a
	// gzip copy. Every platform's current files take about 300 MB.
	HomebrewMetadataBudgetBytes int64

	// HomebrewMetadataRate and HomebrewMetadataBurst
	// (KURRA_HOMEBREW_METADATA_RATE, default 5 per second, and
	// KURRA_HOMEBREW_METADATA_BURST, default 50) limit the unauthenticated
	// route per client address (an IPv6 /64).
	HomebrewMetadataRate  float64
	HomebrewMetadataBurst float64

	// BaseURL is this kurra instance's own externally-reachable base
	// URL — needed by any login flow that has to register a fixed
	// redirect_uri/callback ahead of time with a third party (GitHub's
	// OAuth App, an enterprise SSO connection's IdP), unlike
	// internal/api.SelfBaseURL's per-request reconstruction used
	// elsewhere. Shared by internal/githubauth (see
	// internal/app/github_auth.go) and enterprise/sso (see
	// enterprise/wiring/sso.go) rather than each reading their own
	// KURRA_BASE_URL, now that both need it.
	BaseURL string

	// TrustedProxies (KURRA_TRUSTED_PROXIES, comma-separated IPs or CIDRs)
	// are the reverse proxies and load balancers in front of kurra whose
	// X-Forwarded-For is believed when working out a client's address, which
	// audit events, session records and per-IP limits record. Empty, the
	// default, trusts none: the client is the connection's own peer, and a
	// forwarded header cannot make up an address.
	TrustedProxies []string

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

	// RegistryHostnameVerify says how a registry hostname outside
	// RegistryBaseDomain is proven to belong to whoever claims it
	// (KURRA_REGISTRY_HOSTNAME_VERIFY): "cname" (the default) wants a CNAME
	// to the registry's own platform hostname; "off" accepts any valid name,
	// for a deployment whose operator manages DNS themselves. Names under
	// the base domain never need proof.
	RegistryHostnameVerify string

	// RegistryHostnameRecheckInterval is how often the job that rechecks
	// verified custom hostnames runs (KURRA_REGISTRY_HOSTNAME_RECHECK_INTERVAL,
	// default 6h). RegistryHostnameRecheckGrace is how long a hostname may
	// keep failing before it is released
	// (KURRA_REGISTRY_HOSTNAME_RECHECK_GRACE, default 168h, 7 days). Neither
	// applies when RegistryHostnameVerify is "off".
	RegistryHostnameRecheckInterval time.Duration
	RegistryHostnameRecheckGrace    time.Duration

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
	// — see githubauth.Config.Enabled and internal/app/github_auth.go.
	// GitHub login is invite-only unless a join rule below admits a new
	// account. GitHubDefaultTenantID is the tenant admitted accounts join;
	// left unset, a single-tenant (OSS) deployment uses its one seeded
	// tenant once a join rule is set (see internal/app/github_auth.go's
	// resolveDefaultTenant). GitHubDefaultRole defaults to "reader".
	//
	// GitHubJoinOrgs, GitHubJoinEmailDomains and GitHubJoinUsers admit a
	// brand-new GitHub account to the default tenant without an invite when
	// it matches any entry (syntax: githubauth.ParseJoinPolicy).
	// GitHubJoinAny admits every GitHub account with a verified email and is
	// exclusive with the lists and limited to the reader role.
	//
	// GitHubAllowSignup opts a new GitHub account that no join rule admits
	// into self-signup: it creates its own Organization + Tenant + admin
	// User — see githubauth.Handler.provision. SaaS only: every other
	// edition runs exactly one organization and ignores it.
	GitHubClientID         string
	GitHubClientSecret     string
	GitHubDefaultTenantID  string
	GitHubDefaultRole      string
	GitHubAllowSignup      bool
	GitHubJoinOrgs         []string // KURRA_GITHUB_JOIN_ORGS
	GitHubJoinEmailDomains []string // KURRA_GITHUB_JOIN_EMAIL_DOMAINS
	GitHubJoinUsers        []string // KURRA_GITHUB_JOIN_USERS
	GitHubJoinAny          bool     // KURRA_GITHUB_JOIN_ANY

	// githubJoinAnyInvalid records a KURRA_GITHUB_JOIN_ANY value that is not
	// a boolean, which Validate refuses rather than reading as false.
	githubJoinAnyInvalid bool

	// SessionIdleTimeout/SessionMaxLifetime bound a browser session
	// (internal/session). A session stops working after
	// SessionIdleTimeout of no activity, or SessionMaxLifetime after
	// creation regardless of activity, whichever comes first. Applies to every login flow that creates
	// one (internal/githubauth today), not just GitHub's.
	SessionIdleTimeout time.Duration
	SessionMaxLifetime time.Duration

	// TelemetryEnabled gates internal/telemetry.Reporter's background
	// check-in — general product-usage reporting and (on an enterprise
	// build with a license loaded) revocation checking, both riding the
	// same report/response cycle. Unlike every other bool in this
	// struct, this one defaults to true (KURRA_TELEMETRY=disabled to opt
	// out) — see the telemetry design's "Decisions" section for
	// why. Read here (not a bare os.Getenv in internal/app) because, unlike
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
	// a local Jaeger, or "https://otlp.example.com:4318"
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
}

// Validate reports settings that would make kurra misbehave. The server
// refuses to start on a non-nil result.
func (c Config) Validate() error {
	if c.configFileErr != nil {
		return c.configFileErr
	}
	var errs []error
	if c.PresignTTL <= 0 || c.PresignTTL > MaxPresignTTL {
		errs = append(errs, fmt.Errorf("KURRA_PRESIGN_TTL must be a duration greater than zero and at most %s (S3's limit), such as 15m", MaxPresignTTL))
	}
	if c.SettingsCacheTTL <= 0 {
		errs = append(errs, errors.New("KURRA_SETTINGS_CACHE_TTL must be a duration greater than zero, such as 30s"))
	}
	if c.UsageFlushInterval <= 0 || c.UsageFlushInterval > MaxUsageFlushInterval {
		errs = append(errs, fmt.Errorf("KURRA_USAGE_FLUSH_INTERVAL must be a duration greater than zero and at most %s, such as 5s", MaxUsageFlushInterval))
	}
	if c.DBMaxOpenConns < 1 {
		errs = append(errs, errors.New("KURRA_DB_MAX_OPEN_CONNS must be a whole number of at least 1, such as 64"))
	}
	if c.DBMaxIdleConns < 1 {
		errs = append(errs, errors.New("KURRA_DB_MAX_IDLE_CONNS must be a whole number of at least 1, such as 64"))
	}
	if c.DBConnMaxIdleTime <= 0 {
		errs = append(errs, errors.New("KURRA_DB_CONN_MAX_IDLE_TIME must be a duration greater than zero, such as 5m"))
	}
	if c.MetadataFreshness < 0 {
		errs = append(errs, errors.New("KURRA_METADATA_FRESHNESS must be a duration of zero or more, such as 60s"))
	}
	if c.MetadataStaleWhileRevalidate < 0 {
		errs = append(errs, errors.New("KURRA_METADATA_STALE_WHILE_REVALIDATE must be a duration of zero or more, such as 60s"))
	}
	if c.ShutdownTimeout < MinShutdownTimeout {
		errs = append(errs, fmt.Errorf("KURRA_SHUTDOWN_TIMEOUT must be a duration of at least %s, such as 25s", MinShutdownTimeout))
	}
	errs = append(errs, validateRate("KURRA_UPSTREAM_RATE", c.UpstreamRateLimit, c.UpstreamRateBurst))
	errs = append(errs, validateRate("KURRA_UPSTREAM_METADATA_RATE", c.UpstreamMetadataRateLimit, c.UpstreamMetadataRateBurst))
	if c.UpstreamMaxInflightPerHost < 0 {
		errs = append(errs, errors.New("KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST must be 0 (no cap) or a whole number of calls, such as 64"))
	}
	if c.UpstreamMaxInflightTotal < 0 && c.UpstreamMaxInflightTotal != UpstreamMaxInflightTotalFromMemory {
		errs = append(errs, errors.New("KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL must be 0 (no cap) or a whole number of calls, such as 64; unset derives it from the memory limit"))
	}
	if c.UpstreamQueueWait < 0 {
		errs = append(errs, errors.New("KURRA_UPSTREAM_QUEUE_WAIT must be a duration of zero or more, such as 5s; 0 refuses at once when no slot is free"))
	}
	if c.upstreamFairQueuingInvalid {
		errs = append(errs, errors.New("KURRA_UPSTREAM_FAIR_QUEUING must be true or false"))
	}
	if c.upstreamHostLimitsErr != nil {
		errs = append(errs, c.upstreamHostLimitsErr)
	}
	if c.ShutdownAcceptGrace < 0 {
		errs = append(errs, errors.New("KURRA_SHUTDOWN_ACCEPT_GRACE must be a duration of zero or more, such as 5s"))
	}
	if c.ShutdownDrainTimeout < 0 {
		errs = append(errs, errors.New("KURRA_SHUTDOWN_DRAIN_TIMEOUT must be a duration of zero or more, such as 5m"))
	}
	if !(c.MemoryLimitRatio >= 0 && c.MemoryLimitRatio <= 1) {
		errs = append(errs, errors.New("KURRA_MEMORY_LIMIT_RATIO must be a number from 0 to 1, such as 0.85; 0 turns it off"))
	}
	if c.HTTPIdleTimeout <= 0 {
		errs = append(errs, errors.New("KURRA_HTTP_IDLE_TIMEOUT must be a duration greater than zero, such as 120s"))
	}
	if c.StorageReadIdleTimeout <= 0 {
		errs = append(errs, errors.New("KURRA_STORAGE_READ_IDLE_TIMEOUT must be a duration greater than zero, such as 30s"))
	}
	if c.StorageWriteStallTimeout <= 0 {
		errs = append(errs, errors.New("KURRA_STORAGE_WRITE_STALL_TIMEOUT must be a duration greater than zero, such as 2m"))
	}
	if !filepath.IsAbs(c.SpoolDir) {
		errs = append(errs, fmt.Errorf("KURRA_SPOOL_DIR must be an absolute path, such as /var/spool/kurra; got %q", c.SpoolDir))
	}
	if c.SpoolBudgetBytes <= 0 {
		errs = append(errs, fmt.Errorf("KURRA_SPOOL_BUDGET_BYTES must be a byte count greater than zero, such as %d", DefaultSpoolBudgetBytes))
	}
	if c.SpoolMaxFileBytes <= 0 {
		errs = append(errs, fmt.Errorf("KURRA_SPOOL_MAX_FILE_BYTES must be a byte count greater than zero, such as %d", DefaultSpoolMaxFileBytes))
	}
	if c.SpoolServeBudgetBytes <= 0 {
		errs = append(errs, fmt.Errorf("KURRA_SPOOL_SERVE_BUDGET_BYTES must be a byte count greater than zero, such as %d", DefaultSpoolServeBudgetBytes))
	}
	if c.SpoolWait < 0 {
		errs = append(errs, errors.New("KURRA_SPOOL_WAIT must be a duration of zero or more, such as 5s"))
	}
	if c.FillDirectMax < 0 {
		errs = append(errs, errors.New("KURRA_FILL_DIRECT_MAX must be 0 (derived from the memory limit) or a count greater than zero"))
	}
	if c.FillMaxChecking < 0 {
		errs = append(errs, errors.New("KURRA_FILL_MAX_CHECKING must be 0 (four per CPU) or a count greater than zero"))
	}
	if c.FillPartWorkers <= 0 {
		errs = append(errs, fmt.Errorf("KURRA_FILL_PART_WORKERS must be a count greater than zero, such as %d", DefaultFillPartWorkers))
	}
	if c.StoragePartSizeBytes < 0 {
		errs = append(errs, errors.New("KURRA_STORAGE_PART_SIZE_BYTES must be 0 (S3's 5 MiB minimum) or a byte count"))
	}
	if c.HTTPMaxHeaderBytes < MinHTTPMaxHeaderBytes {
		errs = append(errs, fmt.Errorf("KURRA_HTTP_MAX_HEADER_BYTES must be a byte count of at least %d, such as %d", MinHTTPMaxHeaderBytes, DefaultHTTPMaxHeaderBytes))
	}
	if c.HTTPWriteIdleTimeout <= 0 {
		errs = append(errs, errors.New("KURRA_HTTP_WRITE_IDLE_TIMEOUT must be a duration greater than zero, such as 90s"))
	}
	if c.HTTPBodyIdleTimeout <= 0 {
		errs = append(errs, errors.New("KURRA_HTTP_BODY_IDLE_TIMEOUT must be a duration greater than zero, such as 60s"))
	}
	if c.HTTPBodyMinRate < 0 {
		errs = append(errs, errors.New("KURRA_HTTP_BODY_MIN_RATE must be a number of bytes per second of zero or more, such as 1024; 0 turns it off"))
	}
	for _, p := range c.TrustedProxies {
		if _, _, err := net.ParseCIDR(p); err == nil || net.ParseIP(p) != nil {
			continue
		}
		errs = append(errs, fmt.Errorf("KURRA_TRUSTED_PROXIES: %q is not an IP address or a CIDR range", p))
	}
	if c.osvSyncEnabledInvalid {
		errs = append(errs, errors.New("KURRA_OSV_SYNC_ENABLED must be true or false"))
	}
	if c.epssEnabledInvalid {
		errs = append(errs, errors.New("KURRA_EPSS_ENABLED must be true or false"))
	}
	if c.kevEnabledInvalid {
		errs = append(errs, errors.New("KURRA_KEV_ENABLED must be true or false"))
	}
	if c.homebrewMetadataEnabledInvalid {
		errs = append(errs, errors.New("KURRA_HOMEBREW_METADATA_ENABLED must be true or false"))
	}
	if c.HomebrewMetadataEnabled {
		if !filepath.IsAbs(c.HomebrewMetadataDir) {
			errs = append(errs, fmt.Errorf("KURRA_HOMEBREW_METADATA_DIR must be an absolute path; got %q", c.HomebrewMetadataDir))
		}
		if c.HomebrewMetadataBudgetBytes <= 0 {
			errs = append(errs, fmt.Errorf("KURRA_HOMEBREW_METADATA_BUDGET_BYTES must be a byte count greater than zero, such as %d", DefaultHomebrewMetadataBudgetBytes))
		}
		if !(c.HomebrewMetadataRate > 0) || !(c.HomebrewMetadataBurst >= 1) {
			errs = append(errs, errors.New("KURRA_HOMEBREW_METADATA_RATE must be above 0 and KURRA_HOMEBREW_METADATA_BURST at least 1"))
		}
	}
	if c.githubJoinAnyInvalid {
		errs = append(errs, errors.New("KURRA_GITHUB_JOIN_ANY must be true or false"))
	}
	if c.GitHubJoinAny && len(c.GitHubJoinOrgs)+len(c.GitHubJoinEmailDomains)+len(c.GitHubJoinUsers) > 0 {
		errs = append(errs, errors.New("KURRA_GITHUB_JOIN_ANY cannot be combined with KURRA_GITHUB_JOIN_ORGS, KURRA_GITHUB_JOIN_EMAIL_DOMAINS or KURRA_GITHUB_JOIN_USERS: it admits every GitHub account, so the lists would restrict nothing"))
	}
	if c.GitHubJoinAny && c.GitHubDefaultRole != "reader" {
		errs = append(errs, errors.New("KURRA_GITHUB_JOIN_ANY requires KURRA_GITHUB_DEFAULT_ROLE=reader: a role above reader must not be given to every GitHub account"))
	}
	return errors.Join(annotateFileErrors(errs, c.configFiles)...)
}

// validateRate checks a <prefix>_LIMIT and <prefix>_BURST pair: a rate of 0
// disables the limit, and a positive one needs room for at least one request.
func validateRate(prefix string, rate float64, burst int) error {
	switch {
	case rate < 0:
		return fmt.Errorf("%s_LIMIT must be 0 (no limit) or a number of requests per second greater than zero", prefix)
	case rate > 0 && burst < 1:
		return fmt.Errorf("%s_BURST must be at least 1 when %s_LIMIT is set", prefix, prefix)
	}
	return nil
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

// Load reads configuration from environment variables and the config files
// KURRA_CONFIG_FILE names (a variable wins over the file), applying defaults
// suitable for local development. A file problem is reported by Validate and
// FileError.
func Load() Config {
	files := reloadFiles()
	cfg := Config{
		Addr:          getEnv("KURRA_ADDR", ":8080"),
		Environment:   getEnv("KURRA_ENV", "dev"),
		DatabaseURL:   getEnv("KURRA_DATABASE_URL", "postgres://kurra:kurra@localhost:5432/kurra?sslmode=disable"),
		TLSCertFile:   getEnv("KURRA_TLS_CERT_FILE", ""),
		TLSKeyFile:    getEnv("KURRA_TLS_KEY_FILE", ""),
		URLSigningKey: getEnv("KURRA_URL_SIGNING_KEY", ""),

		// Defaults mirror internal/db's DefaultMaxOpenConns and friends.
		DBMaxOpenConns:    getEnvIntChecked("KURRA_DB_MAX_OPEN_CONNS", 64),
		DBMaxIdleConns:    getEnvIntChecked("KURRA_DB_MAX_IDLE_CONNS", 64),
		DBConnMaxIdleTime: getEnvDurationChecked("KURRA_DB_CONN_MAX_IDLE_TIME", 5*time.Minute),

		// Defaults mirror internal/cache's own
		// defaultUpstreamRate/defaultUpstreamBurst and in-flight defaults —
		// kept as separate literals here rather than imported, since config
		// is otherwise a leaf package with no internal dependencies.
		UpstreamRateLimit:         getEnvFloat("KURRA_UPSTREAM_RATE_LIMIT", 200.0),
		UpstreamRateBurst:         getEnvInt("KURRA_UPSTREAM_RATE_BURST", 400),
		UpstreamMetadataRateLimit: getEnvFloat("KURRA_UPSTREAM_METADATA_RATE_LIMIT", 200.0),
		UpstreamMetadataRateBurst: getEnvInt("KURRA_UPSTREAM_METADATA_RATE_BURST", 400),

		UpstreamMaxInflightPerHost: getEnvIntChecked("KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST", 64),
		UpstreamQueueWait:          getEnvDurationChecked("KURRA_UPSTREAM_QUEUE_WAIT", 5*time.Second),
		UpstreamMaxInflightTotal:   getEnvIntChecked("KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL", UpstreamMaxInflightTotalFromMemory),
		UpstreamFairQueuing:        getEnvBoolDefault("KURRA_UPSTREAM_FAIR_QUEUING", true),
		upstreamFairQueuingInvalid: !envBoolValid("KURRA_UPSTREAM_FAIR_QUEUING"),
		RemovedSettings:            removedSettingsSet(),

		BootstrapTokenFile: getEnv("KURRA_BOOTSTRAP_TOKEN_FILE", "./bootstrap-admin-token"),
		BootstrapTokenTTL:  getEnvDuration("KURRA_BOOTSTRAP_TOKEN_TTL", 24*time.Hour),

		CredentialEncryptionKey: getEnv("KURRA_CREDENTIAL_ENCRYPTION_KEY", ""),

		// Fallback-only defaults — see TenantRateLimit's doc comment.
		// Moderate: roomy enough not to surprise a tenant under normal
		// usage; revisit once real traffic data exists.
		TenantRateLimit:        getEnvFloat("KURRA_TENANT_RATE_LIMIT", 100.0),
		TenantRateBurst:        getEnvInt("KURRA_TENANT_RATE_BURST", 200),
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

		AWSRegion:               getEnv("KURRA_AWS_REGION", "us-east-1"),
		AWSAssumerRoleARN:       getEnv("KURRA_AWS_ASSUMER_ROLE_ARN", ""),
		AllowPrivateUpstreams:   getEnvBool("KURRA_ALLOW_PRIVATE_UPSTREAMS"),
		PresignTTL:              getEnvDurationChecked("KURRA_PRESIGN_TTL", DefaultPresignTTL),
		SettingsCacheTTL:        getEnvDurationChecked("KURRA_SETTINGS_CACHE_TTL", DefaultSettingsCacheTTL),
		UsageFlushInterval:      getEnvDurationChecked("KURRA_USAGE_FLUSH_INTERVAL", DefaultUsageFlushInterval),
		ShutdownTimeout:         getEnvDurationChecked("KURRA_SHUTDOWN_TIMEOUT", DefaultShutdownTimeout),
		ShutdownAcceptGrace:     getEnvDurationChecked("KURRA_SHUTDOWN_ACCEPT_GRACE", DefaultShutdownAcceptGrace),
		ShutdownDrainTimeout:    getEnvDurationChecked("KURRA_SHUTDOWN_DRAIN_TIMEOUT", DefaultShutdownDrainTimeout),
		MemoryLimitRatio:        getEnvFloatChecked("KURRA_MEMORY_LIMIT_RATIO", DefaultMemoryLimitRatio),
		HTTPIdleTimeout:         getEnvDurationChecked("KURRA_HTTP_IDLE_TIMEOUT", DefaultHTTPIdleTimeout),
		HTTPMaxHeaderBytes:      getEnvIntChecked("KURRA_HTTP_MAX_HEADER_BYTES", DefaultHTTPMaxHeaderBytes),
		HTTPWriteIdleTimeout:    getEnvDurationChecked("KURRA_HTTP_WRITE_IDLE_TIMEOUT", DefaultHTTPWriteIdleTimeout),
		HTTPBodyIdleTimeout:     getEnvDurationChecked("KURRA_HTTP_BODY_IDLE_TIMEOUT", DefaultHTTPBodyIdleTimeout),
		HTTPBodyMinRate:         getEnvIntChecked("KURRA_HTTP_BODY_MIN_RATE", 0),
		AllowHTTPPublicEndpoint: getEnvBool("KURRA_ALLOW_HTTP_PUBLIC_ENDPOINT"),
		RedirectMinBytes:        getEnvBytes("KURRA_REDIRECT_MIN_BYTES", DefaultRedirectMinBytes),

		StorageReadIdleTimeout:   getEnvDurationChecked("KURRA_STORAGE_READ_IDLE_TIMEOUT", DefaultStorageReadIdleTimeout),
		StorageWriteStallTimeout: getEnvDurationChecked("KURRA_STORAGE_WRITE_STALL_TIMEOUT", DefaultStorageWriteStallTimeout),

		SpoolDir:          getEnv("KURRA_SPOOL_DIR", os.TempDir()),
		SpoolBudgetBytes:  getEnvInt64Checked("KURRA_SPOOL_BUDGET_BYTES", DefaultSpoolBudgetBytes),
		SpoolMaxFileBytes: getEnvInt64Checked("KURRA_SPOOL_MAX_FILE_BYTES", DefaultSpoolMaxFileBytes),

		SpoolServeBudgetBytes: getEnvInt64Checked("KURRA_SPOOL_SERVE_BUDGET_BYTES", DefaultSpoolServeBudgetBytes),
		SpoolWait:             getEnvDurationChecked("KURRA_SPOOL_WAIT", DefaultSpoolWait),
		FillDirectMax:         getEnvIntChecked("KURRA_FILL_DIRECT_MAX", 0),
		FillPartWorkers:       getEnvIntChecked("KURRA_FILL_PART_WORKERS", DefaultFillPartWorkers),
		StoragePartSizeBytes:  getEnvInt64Checked("KURRA_STORAGE_PART_SIZE_BYTES", 0),
		FillMaxChecking:       getEnvIntChecked("KURRA_FILL_MAX_CHECKING", 0),

		MetadataFreshness:            getEnvDurationChecked("KURRA_METADATA_FRESHNESS", DefaultMetadataFreshness),
		MetadataStaleWhileRevalidate: getEnvDurationChecked("KURRA_METADATA_STALE_WHILE_REVALIDATE", DefaultMetadataStaleWhileRevalidate),

		AdvisoryCacheTTL:          getEnvDuration("KURRA_ADVISORY_CACHE_TTL", 6*time.Hour),
		AdvisorySweepInterval:     getEnvDuration("KURRA_ADVISORY_SWEEP_INTERVAL", time.Hour),
		JobsCompletedRetention:    getEnvDuration("KURRA_JOBS_COMPLETED_RETENTION", 7*24*time.Hour),
		RegistryRetentionInterval: getEnvDuration("KURRA_REGISTRY_RETENTION_INTERVAL", time.Hour),
		MirrorCachePruneInterval:  getEnvDuration("KURRA_MIRROR_CACHE_PRUNE_INTERVAL", 6*time.Hour),
		AptCacheIdle:              getEnvDuration("KURRA_APT_CACHE_IDLE", 30*24*time.Hour),
		AptByHashIdle:             getEnvDuration("KURRA_APT_BYHASH_IDLE", 3*24*time.Hour),
		ApkPackageCacheIdle:       getEnvDuration("KURRA_APK_PACKAGE_CACHE_IDLE", 30*24*time.Hour),
		ApkIndexCacheIdle:         getEnvDuration("KURRA_APK_INDEX_CACHE_IDLE", 3*24*time.Hour),
		NpmPendingGrace:           getEnvDuration("KURRA_NPM_PENDING_GRACE", 15*time.Minute),
		NpmReaperInterval:         getEnvDuration("KURRA_NPM_REAPER_INTERVAL", 5*time.Minute),
		PyPIPendingGrace:          getEnvDuration("KURRA_PYPI_PENDING_GRACE", 15*time.Minute),
		PyPIReaperInterval:        getEnvDuration("KURRA_PYPI_REAPER_INTERVAL", 5*time.Minute),
		CargoPendingGrace:         getEnvDuration("KURRA_CARGO_PENDING_GRACE", 15*time.Minute),
		CargoReaperInterval:       getEnvDuration("KURRA_CARGO_REAPER_INTERVAL", 5*time.Minute),
		RubyGemsPendingGrace:      getEnvDuration("KURRA_RUBYGEMS_PENDING_GRACE", 15*time.Minute),
		RubyGemsReaperInterval:    getEnvDuration("KURRA_RUBYGEMS_REAPER_INTERVAL", 5*time.Minute),
		GoPendingGrace:            getEnvDuration("KURRA_GO_PENDING_GRACE", 15*time.Minute),
		GoReaperInterval:          getEnvDuration("KURRA_GO_REAPER_INTERVAL", 5*time.Minute),
		ComposerPendingGrace:      getEnvDuration("KURRA_COMPOSER_PENDING_GRACE", 15*time.Minute),
		ComposerReaperInterval:    getEnvDuration("KURRA_COMPOSER_REAPER_INTERVAL", 5*time.Minute),
		NuGetPendingGrace:         getEnvDuration("KURRA_NUGET_PENDING_GRACE", 15*time.Minute),
		NuGetReaperInterval:       getEnvDuration("KURRA_NUGET_REAPER_INTERVAL", 5*time.Minute),
		AptPoolGrace:              getEnvDuration("KURRA_APT_POOL_GRACE", time.Hour),
		AptReaperInterval:         getEnvDuration("KURRA_APT_REAPER_INTERVAL", 15*time.Minute),
		ApkPoolGrace:              getEnvDuration("KURRA_APK_POOL_GRACE", time.Hour),
		ApkReaperInterval:         getEnvDuration("KURRA_APK_REAPER_INTERVAL", 15*time.Minute),
		RPMPendingGrace:           getEnvDuration("KURRA_RPM_PENDING_GRACE", 15*time.Minute),
		RPMReaperInterval:         getEnvDuration("KURRA_RPM_REAPER_INTERVAL", 5*time.Minute),
		TerraformPendingGrace:     getEnvDuration("KURRA_TERRAFORM_PENDING_GRACE", 15*time.Minute),
		TerraformReaperInterval:   getEnvDuration("KURRA_TERRAFORM_REAPER_INTERVAL", 5*time.Minute),
		OCIGCInterval:             getEnvDuration("KURRA_OCI_GC_INTERVAL", time.Hour),
		MavenPendingGrace:         getEnvDuration("KURRA_MAVEN_PENDING_GRACE", 15*time.Minute),
		MavenReaperInterval:       getEnvDuration("KURRA_MAVEN_REAPER_INTERVAL", 5*time.Minute),
		AdvisorySyncCheckTimeout:  getEnvDuration("KURRA_ADVISORY_SYNC_CHECK_TIMEOUT", 3*time.Second),
		OSVBlockSweepInterval:     getEnvDuration("KURRA_OSV_BLOCK_SWEEP_INTERVAL", time.Hour),
		OSVIndexInterval:          getEnvDuration("KURRA_OSV_INDEX_INTERVAL", time.Hour),
		OSVSyncEnabled:            getEnvBoolDefault("KURRA_OSV_SYNC_ENABLED", true),
		osvSyncEnabledInvalid:     !envBoolValid("KURRA_OSV_SYNC_ENABLED"),
		EPSSEnabled:               getEnvBoolDefault("KURRA_EPSS_ENABLED", true),
		epssEnabledInvalid:        !envBoolValid("KURRA_EPSS_ENABLED"),
		KEVEnabled:                getEnvBoolDefault("KURRA_KEV_ENABLED", true),
		kevEnabledInvalid:         !envBoolValid("KURRA_KEV_ENABLED"),

		HomebrewMetadataEnabled:        getEnvBoolDefault("KURRA_HOMEBREW_METADATA_ENABLED", true),
		homebrewMetadataEnabledInvalid: !envBoolValid("KURRA_HOMEBREW_METADATA_ENABLED"),
		HomebrewMetadataDir:            getEnv("KURRA_HOMEBREW_METADATA_DIR", os.TempDir()),
		HomebrewMetadataBudgetBytes:    getEnvInt64Checked("KURRA_HOMEBREW_METADATA_BUDGET_BYTES", DefaultHomebrewMetadataBudgetBytes),
		HomebrewMetadataRate:           getEnvFloatChecked("KURRA_HOMEBREW_METADATA_RATE", 5),
		HomebrewMetadataBurst:          getEnvFloatChecked("KURRA_HOMEBREW_METADATA_BURST", 50),

		BaseURL: getEnv("KURRA_BASE_URL", ""),

		TrustedProxies: getEnvList("KURRA_TRUSTED_PROXIES"),

		RegistryBaseDomain: getEnv("KURRA_REGISTRY_BASE_DOMAIN", ""),

		RegistryListenAddr:  getEnv("KURRA_REGISTRY_LISTEN_ADDR", ""),
		RegistryTLSCertFile: getEnv("KURRA_REGISTRY_TLS_CERT_FILE", ""),
		RegistryTLSKeyFile:  getEnv("KURRA_REGISTRY_TLS_KEY_FILE", ""),

		RegistryHostnameVerify:          getEnv("KURRA_REGISTRY_HOSTNAME_VERIFY", "cname"),
		RegistryHostnameRecheckInterval: getEnvDuration("KURRA_REGISTRY_HOSTNAME_RECHECK_INTERVAL", 6*time.Hour),
		RegistryHostnameRecheckGrace:    getEnvDuration("KURRA_REGISTRY_HOSTNAME_RECHECK_GRACE", 7*24*time.Hour),

		GitLabCIIssuer: getEnv("KURRA_GITLAB_CI_ISSUER", "https://gitlab.com"),

		GitHubClientID:        getEnv("KURRA_GITHUB_CLIENT_ID", ""),
		GitHubClientSecret:    getEnv("KURRA_GITHUB_CLIENT_SECRET", ""),
		GitHubDefaultTenantID: getEnv("KURRA_GITHUB_DEFAULT_TENANT_ID", ""),
		GitHubDefaultRole:     getEnv("KURRA_GITHUB_DEFAULT_ROLE", "reader"),
		GitHubAllowSignup:     getEnvBool("KURRA_GITHUB_ALLOW_SIGNUP"),

		GitHubJoinOrgs:         getEnvList("KURRA_GITHUB_JOIN_ORGS"),
		GitHubJoinEmailDomains: getEnvList("KURRA_GITHUB_JOIN_EMAIL_DOMAINS"),
		GitHubJoinUsers:        getEnvList("KURRA_GITHUB_JOIN_USERS"),
		GitHubJoinAny:          getEnvBool("KURRA_GITHUB_JOIN_ANY"),
		githubJoinAnyInvalid:   !envBoolValid("KURRA_GITHUB_JOIN_ANY"),

		// Defaults: a work-day's worth of inactivity signs a session
		// out; 30 days is the outside bound regardless, matching a
		// fairly ordinary "remember me" posture. A tenant or
		// organization can override both through its settings.
		SessionIdleTimeout: getEnvDuration("KURRA_SESSION_IDLE_TIMEOUT", 24*time.Hour),
		SessionMaxLifetime: getEnvDuration("KURRA_SESSION_MAX_LIFETIME", 30*24*time.Hour),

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
	cfg.UpstreamHostLimits, cfg.upstreamHostLimitsErr = parseUpstreamHostLimits(Getenv("KURRA_UPSTREAM_HOST_LIMITS"))
	cfg.configFiles, cfg.configFileErr = files, files.err
	return cfg
}

func getEnv(key, fallback string) string {
	if v, ok := Lookup(key); ok {
		return v
	}
	return fallback
}

// getEnvList reads a comma-separated list, dropping blanks.
func getEnvList(key string) []string {
	var out []string
	for item := range strings.SplitSeq(Getenv(key), ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func getEnvFloat(key string, fallback float64) float64 {
	v, ok := Lookup(key)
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
	v, ok := Lookup(key)
	if !ok || v == "" {
		return fallback
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return i
}

// getEnvIntChecked is getEnvInt that returns -1 for a value that does not
// parse, so Validate can refuse it rather than silently using the default.
func getEnvIntChecked(key string, fallback int) int {
	v, ok := Lookup(key)
	if !ok || v == "" {
		return fallback
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		return -1
	}
	return i
}

// getEnvInt64Checked is getEnvIntChecked for a 64-bit count.
func getEnvInt64Checked(key string, fallback int64) int64 {
	v, ok := Lookup(key)
	if !ok || v == "" {
		return fallback
	}
	i, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return -1
	}
	return i
}

// getEnvBytes reads a positive byte count; unset, unparseable or <= 0 falls back.
func getEnvBytes(key string, fallback int64) int64 {
	v, ok := Lookup(key)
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
// reads is opt-in; use getEnvBoolDefault for one that is on by default.
func getEnvBool(key string) bool {
	return getEnvBoolDefault(key, false)
}

// getEnvBoolDefault returns fallback when key is unset, empty or
// unparseable. Pair it with envBoolValid so a typo is reported rather than
// silently read as the fallback.
func getEnvBoolDefault(key string, fallback bool) bool {
	v, ok := Lookup(key)
	if !ok || v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

// envBoolValid reports whether key is unset, empty or a parseable boolean.
func envBoolValid(key string) bool {
	v, ok := Lookup(key)
	if !ok || v == "" {
		return true
	}
	_, err := strconv.ParseBool(v)
	return err == nil
}

// getEnvDurationChecked is getEnvDuration, but an unparseable value is -1
// rather than the fallback, so validation reports it instead of hiding it.
func getEnvDurationChecked(key string, fallback time.Duration) time.Duration {
	v, ok := Lookup(key)
	if !ok || v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return -1
	}
	return d
}

// Defaults of the delivery settings.
const (
	DefaultPresignTTL       = 15 * time.Minute
	DefaultSettingsCacheTTL = 30 * time.Second
	MaxPresignTTL           = 7 * 24 * time.Hour

	// A minute keeps a new release visible within a minute or two, while a
	// busy metadata document costs its upstream one request a minute rather
	// than one per client request. The stale window equals the lifetime, so
	// no copy older than twice the lifetime is served while the upstream
	// answers, and a document read at least once a minute never makes a
	// client wait for its revalidation.
	DefaultMetadataFreshness            = time.Minute
	DefaultMetadataStaleWhileRevalidate = time.Minute

	DefaultRedirectMinBytes = 1 << 20

	DefaultUsageFlushInterval = 5 * time.Second
	MaxUsageFlushInterval     = time.Minute

	// DefaultShutdownTimeout is the default budget of running jobs and the
	// final writes. The Helm chart derives the pod's termination grace period
	// from it and the drain timeout. MinShutdownTimeout
	// keeps every window derived from the budget positive: the flush reserve
	// (5s) and the job stop margin (3s) come out of it, with 2s to spare.
	DefaultShutdownTimeout = 25 * time.Second
	MinShutdownTimeout     = 10 * time.Second
	// DefaultShutdownAcceptGrace covers a load balancer's usual lag in
	// dropping an instance that is being deleted. The Helm chart adds it to
	// the termination grace period too.
	DefaultShutdownAcceptGrace = 5 * time.Second
	// DefaultShutdownDrainTimeout lets a download of several hundred
	// megabytes to a slow client finish across a rolling update: many package
	// managers fail outright on a cut body instead of resuming it.
	DefaultShutdownDrainTimeout = 5 * time.Minute
)

// Defaults of the listeners' connection limits.
const (
	DefaultHTTPIdleTimeout = 120 * time.Second
	// DefaultHTTPMaxHeaderBytes is twice the largest request header a common
	// front proxy passes on (Envoy 60 KiB, AWS ALB 64 KB; nginx 32 KB), so kurra
	// is never the first hop to refuse one, and an eighth of net/http's 1 MiB.
	DefaultHTTPMaxHeaderBytes = 128 << 10
	MinHTTPMaxHeaderBytes     = 4 << 10
	// DefaultHTTPWriteIdleTimeout stays above how long an upstream (60s) or
	// storage (30s) read may stall, so a stalled source is reported as itself
	// rather than as a client that stopped reading; on HTTP/2 the write
	// deadline is a stream timer that fires while the source is silent.
	DefaultHTTPWriteIdleTimeout = 90 * time.Second
	// DefaultHTTPBodyIdleTimeout matches how long kurra waits on a stalled
	// upstream body.
	DefaultHTTPBodyIdleTimeout = 60 * time.Second
)

// Defaults of the storage stall limits.
const (
	// DefaultStorageReadIdleTimeout is far longer than a healthy bucket ever
	// pauses mid-object, and short enough that a download from a stalled one
	// fails while its client is still waiting.
	DefaultStorageReadIdleTimeout = 30 * time.Second
	// DefaultStorageWriteStallTimeout covers a bucket taking one upload part
	// at a crawl, or finishing a large multipart upload.
	DefaultStorageWriteStallTimeout = 2 * time.Minute
)

// Defaults of the local spool cold files are held in.
const (
	// DefaultSpoolBudgetBytes and DefaultSpoolServeBudgetBytes leave room on
	// the chart's 6 GiB spool volume for files still being unlinked and for
	// the filesystem itself.
	DefaultSpoolBudgetBytes int64 = 4 << 30
	// DefaultHomebrewMetadataBudgetBytes holds every platform's current
	// metadata files, about 300 MB with their gzip copies, with room for a
	// generation changing over.
	DefaultHomebrewMetadataBudgetBytes int64 = 1 << 30
	DefaultSpoolServeBudgetBytes       int64 = 1 << 30
	// DefaultSpoolMaxFileBytes is far above any package file; container layers
	// above it are judged by their digests alone.
	DefaultSpoolMaxFileBytes int64 = 1 << 30
	// DefaultFillPartWorkers is the parts one cold fill sends to storage at
	// once.
	DefaultFillPartWorkers = 4
	// DefaultSpoolWait matches the upstream queue wait: a fill waits as long
	// for room as for an upstream slot.
	DefaultSpoolWait = 5 * time.Second
)

// DefaultMemoryLimitRatio leaves the rest of the container's limit for memory
// the Go heap does not count: goroutine stacks are counted, but cgo, mapped
// files and the page cache of files written are not.
const DefaultMemoryLimitRatio = 0.85

// UpstreamMaxInflightTotalFromMemory is UpstreamMaxInflightTotal when
// KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL is unset: the cap is derived from the Go
// memory limit once it is set.
const UpstreamMaxInflightTotalFromMemory = math.MinInt

// getEnvFloatChecked is getEnvFloat, but an unparseable value is NaN rather
// than the fallback, so validation reports it instead of hiding it.
func getEnvFloatChecked(key string, fallback float64) float64 {
	v, ok := Lookup(key)
	if !ok || v == "" {
		return fallback
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return math.NaN()
	}
	return f
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	v, ok := Lookup(key)
	if !ok || v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}
