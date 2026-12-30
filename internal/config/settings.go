package config

import (
	"fmt"
	"slices"
	"strings"
	"sync"
)

// Setting is one setting: its environment variable, its path in the config
// file (such as KURRA_DB_MAX_OPEN_CONNS and database.max_open_conns), and
// what the reference file and `kurra config print` say about it.
type Setting struct {
	Env         string
	Path        string
	Description string
	// DefaultDoc describes the default where Load's own fallback depends
	// on the machine or is derived at start. Otherwise the default shown is
	// the fallback Load reads the setting with.
	DefaultDoc string
	// Secret hides the value in `kurra config print`.
	Secret bool
	// List takes a YAML list in the file (a comma-separated variable).
	List bool
	// JSON takes a YAML mapping or list in the file (a JSON variable), for
	// structured values such as a list of rules.
	JSON bool
	// Check parses the value of a setting read outside Load, so Validate
	// (and `kurra config check`) refuses a bad one before startup reaches
	// the code that reads it. It returns what the value should be, or "".
	Check func(value string) (want string)
}

// versionKey is the file's schema version, at the top level.
const versionKey = "version"

// FileVersion is the config file schema this build reads. A file may omit
// its version; any other version is refused.
const FileVersion = "1"

var (
	registryMu sync.RWMutex
	byEnv      = map[string]Setting{}
	byPath     = map[string]Setting{}
	order      []string // env names in registration order
)

// RegisterSettings adds settings read outside this package, such as the
// enterprise build's. It panics on a name or path already taken, so a
// collision fails every test and every start.
func RegisterSettings(settings ...Setting) {
	registryMu.Lock()
	defer registryMu.Unlock()
	for _, s := range settings {
		if !strings.HasPrefix(s.Env, "KURRA_") || s.Path == "" || s.Description == "" {
			panic(fmt.Sprintf("config: invalid setting %+v: it needs a KURRA_ name, a path and a description", s))
		}
		if s.Path == versionKey || strings.HasPrefix(s.Path, versionKey+".") {
			panic(fmt.Sprintf("config: path %s is reserved", s.Path))
		}
		if _, ok := retiredPaths[s.Path]; ok {
			panic(fmt.Sprintf("config: path %s is retired", s.Path))
		}
		if p, ok := byEnv[s.Env]; ok {
			panic(fmt.Sprintf("config: %s is already registered as %s", s.Env, p.Path))
		}
		if e, ok := byPath[s.Path]; ok {
			panic(fmt.Sprintf("config: path %s is already registered for %s", s.Path, e.Env))
		}
		for path := range byPath {
			if strings.HasPrefix(path, s.Path+".") || strings.HasPrefix(s.Path, path+".") {
				panic(fmt.Sprintf("config: path %s overlaps %s", s.Path, path))
			}
		}
		byEnv[s.Env] = s
		byPath[s.Path] = s
		order = append(order, s.Env)
	}
}

// Settings returns every registered setting in registration order, which
// groups them by area.
func Settings() []Setting {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]Setting, 0, len(order))
	for _, env := range order {
		out = append(out, byEnv[env])
	}
	return out
}

func settingByEnv(env string) (Setting, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	s, ok := byEnv[env]
	return s, ok
}

func settingByPath(path string) (Setting, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	s, ok := byPath[path]
	return s, ok
}

func pathOf(env string) (string, bool) {
	s, ok := settingByEnv(env)
	return s.Path, ok
}

// isSection reports whether path is a mapping that holds settings.
func isSection(path string) bool {
	registryMu.RLock()
	defer registryMu.RUnlock()
	for p := range byPath {
		if strings.HasPrefix(p, path+".") {
			return true
		}
	}
	return false
}

// AuthModeGitHub is the login type every build has.
const AuthModeGitHub = "github"

// authModes are the login types auth.mode accepts; an edition adds its own
// with RegisterAuthModes. Guarded by registryMu.
var authModes = []string{AuthModeGitHub}

// RegisterAuthModes adds login types auth.mode accepts, such as the
// enterprise build's oidc and saml.
func RegisterAuthModes(modes ...string) {
	registryMu.Lock()
	defer registryMu.Unlock()
	for _, m := range modes {
		if !slices.Contains(authModes, m) {
			authModes = append(authModes, m)
		}
	}
}

// AuthModes lists the login types this build accepts.
func AuthModes() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return slices.Clone(authModes)
}

// retiredPaths are file keys kurra no longer reads, each with what to do
// instead. A file that still sets one starts with a warning rather than
// failing, so an upgrade never breaks on a setting it dropped. When a
// setting is removed, move its path here.
var retiredPaths = map[string]string{}

func retiredNote(path string) (string, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	note, ok := retiredPaths[path]
	return note, ok
}

func init() {
	RegisterSettings(coreSettings...)
}

var coreSettings = []Setting{
	{Env: "KURRA_ADDR", Path: "server.addr", Description: "Address the HTTP API and console listen on."},
	{Env: "KURRA_ENV", Path: "server.environment", Description: "Free-form deployment label (dev, staging, prod) shown in logs and health checks."},
	{Env: "KURRA_BASE_URL", Path: "server.base_url", Description: "This instance's external base URL. Package links kurra serves (npm tarballs, PyPI files) point at it, so every client must reach it, tools on this host included; login flows register their callback URLs under it."},
	{Env: "KURRA_TLS_CERT_FILE", Path: "server.tls_cert_file", Description: "TLS certificate for the API listener; with tls_key_file, the listener serves TLS."},
	{Env: "KURRA_TLS_KEY_FILE", Path: "server.tls_key_file", Description: "TLS private key for the API listener."},
	{Env: "KURRA_TRUSTED_PROXIES", Path: "server.trusted_proxies", List: true, Description: "IPs or CIDRs of proxies whose X-Forwarded-For is believed for client addresses; empty trusts none."},
	{Env: "KURRA_METRICS_ADDR", Path: "server.metrics_addr", Description: "Address of an unauthenticated Prometheus metrics and pprof listener; empty turns it off. Bind it privately."},
	{Env: "KURRA_RIVERUI_ADDR", Path: "server.riverui_addr", Description: "Address of an unauthenticated job queue UI for local development; empty turns it off."},
	{Env: "KURRA_MEMORY_LIMIT_RATIO", Path: "server.memory_limit_ratio", Description: "Share of the container memory limit set as the Go soft memory limit; 0 sets none. GOMEMLIMIT wins."},
	{Env: "KURRA_HTTP_IDLE_TIMEOUT", Path: "server.http.idle_timeout", Description: "How long an idle keep-alive connection stays open; keep it above the front proxy's own."},
	{Env: "KURRA_HTTP_MAX_HEADER_BYTES", Path: "server.http.max_header_bytes", Description: "Largest request line and headers accepted; a larger request is answered 431."},
	{Env: "KURRA_HTTP_WRITE_IDLE_TIMEOUT", Path: "server.http.write_idle_timeout", Description: "How long one write to a client that stopped reading may wait before the connection is cut."},
	{Env: "KURRA_HTTP_BODY_IDLE_TIMEOUT", Path: "server.http.body_idle_timeout", Description: "How long a request body may send nothing before kurra gives up on it."},
	{Env: "KURRA_HTTP_BODY_MIN_RATE", Path: "server.http.body_min_rate", Description: "Slowest a request body may arrive, in bytes per second; 0 sets no floor."},
	{Env: "KURRA_SHUTDOWN_TIMEOUT", Path: "server.shutdown.timeout", Description: "Time a stop signal gives running jobs and the final writes, after the accept grace."},
	{Env: "KURRA_SHUTDOWN_ACCEPT_GRACE", Path: "server.shutdown.accept_grace", Description: "How long the listeners keep accepting after a stop signal, so a load balancer can drop the instance."},
	{Env: "KURRA_SHUTDOWN_DRAIN_TIMEOUT", Path: "server.shutdown.drain_timeout", Description: "How long requests in flight may keep going during shutdown before their connections are reset."},

	{Env: "KURRA_DATABASE_URL", Path: "database.url", Secret: true, Description: "PostgreSQL connection string."},
	{Env: "KURRA_DB_MAX_OPEN_CONNS", Path: "database.max_open_conns", Description: "Most connections the request pool opens; keep it times the replicas below max_connections."},
	{Env: "KURRA_DB_MAX_IDLE_CONNS", Path: "database.max_idle_conns", Description: "Most idle connections kept open for reuse."},
	{Env: "KURRA_DB_CONN_MAX_IDLE_TIME", Path: "database.conn_max_idle_time", Description: "How long an idle connection is kept before it is closed."},

	{Env: "KURRA_URL_SIGNING_KEY", Path: "security.url_signing_key", Secret: true, DefaultDoc: "random per process", Description: "Key that signs the URLs kurra hands out; every replica needs the same value."},
	{Env: "KURRA_CREDENTIAL_ENCRYPTION_KEY", Path: "security.credential_encryption_key", Secret: true, DefaultDoc: "random per process", Description: "Key that encrypts stored upstream credentials; every replica needs the same value."},
	{Env: "KURRA_ALLOW_PRIVATE_UPSTREAMS", Path: "security.allow_private_upstreams", Description: "Let upstream URLs resolve to loopback or private addresses. For dev and test stacks only."},

	{Env: "KURRA_BOOTSTRAP_TOKEN_FILE", Path: "bootstrap.token_file", Description: "Where the one-time admin token minted on an empty database is written (mode 0600). A relative path is under the working directory; the container image sets /var/lib/kurra/bootstrap-admin-token."},
	{Env: "KURRA_BOOTSTRAP_TOKEN_TTL", Path: "bootstrap.token_ttl", Description: "How long the bootstrap admin token stays valid if unused."},

	{Env: "KURRA_AUTH_MODE", Path: "auth.mode", DefaultDoc: "github when auth.github.client_id is set, else none", Description: "The one way people sign in outside SaaS: github, or oidc or saml with the enterprise build. API tokens work whatever it is."},
	{Env: "KURRA_SESSION_IDLE_TIMEOUT", Path: "auth.session.idle_timeout", Description: "A browser session ends after this long without activity."},
	{Env: "KURRA_SESSION_MAX_LIFETIME", Path: "auth.session.max_lifetime", Description: "A browser session ends this long after sign-in, active or not."},
	{Env: "KURRA_GITHUB_CLIENT_ID", Path: "auth.github.client_id", Description: "GitHub OAuth App client id; set, it turns on sign-in with GitHub."},
	{Env: "KURRA_GITHUB_CLIENT_SECRET", Path: "auth.github.client_secret", Secret: true, Description: "GitHub OAuth App client secret."},
	{Env: "KURRA_GITHUB_DEFAULT_TENANT_ID", Path: "auth.github.default_tenant_id", DefaultDoc: "the seeded tenant", Description: "Tenant a GitHub account admitted by a join rule joins."},
	{Env: "KURRA_GITHUB_DEFAULT_ROLE", Path: "auth.github.default_role", Description: "Role a GitHub account admitted by a join rule gets."},
	{Env: "KURRA_GITHUB_ALLOW_SIGNUP", Path: "auth.github.allow_signup", Description: "Let a new GitHub account create its own organization. SaaS only."},
	{Env: "KURRA_GITHUB_JOIN_ORGS", Path: "auth.github.join.orgs", List: true, Description: "GitHub organizations (login or id:<number>) whose members may join without an invite."},
	{Env: "KURRA_GITHUB_JOIN_EMAIL_DOMAINS", Path: "auth.github.join.email_domains", List: true, Description: "Email domains whose verified addresses may join without an invite."},
	{Env: "KURRA_GITHUB_JOIN_USERS", Path: "auth.github.join.users", List: true, Description: "GitHub users (login or id:<number>) who may join without an invite."},
	{Env: "KURRA_GITHUB_JOIN_ANY", Path: "auth.github.join.any", Description: "Let any GitHub account with a verified email join as reader; excludes the lists."},

	{Env: "KURRA_GITLAB_CI_ISSUER", Path: "workload_identity.gitlab_ci_issuer", Description: "OIDC issuer of the GitLab instance whose CI jobs exchange their tokens."},

	{Env: "KURRA_UPSTREAM_RATE_LIMIT", Path: "upstream.rate_limit", Description: "Artifact fetches per second per tenant and upstream; 0 turns the limit off."},
	{Env: "KURRA_UPSTREAM_RATE_BURST", Path: "upstream.rate_burst", Description: "Burst allowed above upstream.rate_limit."},
	{Env: "KURRA_UPSTREAM_METADATA_RATE_LIMIT", Path: "upstream.metadata_rate_limit", Description: "Metadata reads per second per tenant and upstream; 0 turns the limit off."},
	{Env: "KURRA_UPSTREAM_METADATA_RATE_BURST", Path: "upstream.metadata_rate_burst", Description: "Burst allowed above upstream.metadata_rate_limit."},
	{Env: "KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST", Path: "upstream.max_inflight_per_host", Description: "Calls open at once toward one upstream host per replica; 0 turns the cap off."},
	{Env: "KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL", Path: "upstream.max_inflight_total", DefaultDoc: "derived from the memory limit", Description: "Artifact calls open at once on a replica toward every host; 0 turns the cap off."},
	{Env: "KURRA_UPSTREAM_QUEUE_WAIT", Path: "upstream.queue_wait", Description: "How long a call waits for an upstream slot before it is refused."},
	{Env: "KURRA_UPSTREAM_FAIR_QUEUING", Path: "upstream.fair_queuing", Description: "Share upstream slots fairly between tenants and back off from a struggling upstream."},
	{Env: "KURRA_UPSTREAM_HOST_LIMITS", Path: "upstream.host_limits", JSON: true, Description: "Per-host overrides: host -> {max_inflight, cluster_max_inflight, rps, burst}."},

	{Env: "KURRA_TENANT_RATE_LIMIT", Path: "tenant_limits.rate_limit", Description: "Requests per second a tenant without its own setting may make; 0 turns it off."},
	{Env: "KURRA_TENANT_RATE_BURST", Path: "tenant_limits.rate_burst", Description: "Burst allowed above tenant_limits.rate_limit."},
	{Env: "KURRA_TENANT_CONCURRENCY_LIMIT", Path: "tenant_limits.concurrency_limit", Description: "Requests a tenant without its own setting may have in flight; 0 turns it off."},

	{Env: "KURRA_NPM_MAX_PUBLISH_BYTES", Path: "publish_limits.npm", Description: "Largest npm publish accepted, in bytes."},
	{Env: "KURRA_PYPI_MAX_UPLOAD_BYTES", Path: "publish_limits.pypi", Description: "Largest PyPI upload accepted, in bytes."},
	{Env: "KURRA_CARGO_MAX_PUBLISH_BYTES", Path: "publish_limits.cargo", Description: "Largest Cargo publish accepted, in bytes."},
	{Env: "KURRA_MAVEN_MAX_DEPLOY_BYTES", Path: "publish_limits.maven", Description: "Largest Maven deploy accepted, in bytes."},
	{Env: "KURRA_NUGET_MAX_PUSH_BYTES", Path: "publish_limits.nuget", Description: "Largest NuGet push accepted, in bytes."},
	{Env: "KURRA_GO_MAX_UPLOAD_BYTES", Path: "publish_limits.go", Description: "Largest Go module upload accepted, in bytes."},
	{Env: "KURRA_RUBYGEMS_MAX_PUSH_BYTES", Path: "publish_limits.rubygems", Description: "Largest gem push accepted, in bytes."},
	{Env: "KURRA_TERRAFORM_MODULE_MAX_UPLOAD_BYTES", Path: "publish_limits.terraform_module", Description: "Largest Terraform module upload accepted, in bytes."},
	{Env: "KURRA_TERRAFORM_PROVIDER_MAX_UPLOAD_BYTES", Path: "publish_limits.terraform_provider", Description: "Largest Terraform provider upload accepted, in bytes."},
	{Env: "KURRA_COMPOSER_MAX_UPLOAD_BYTES", Path: "publish_limits.composer", Description: "Largest Composer upload accepted, in bytes."},
	{Env: "KURRA_RPM_MAX_UPLOAD_BYTES", Path: "publish_limits.rpm", Description: "Largest RPM upload accepted, in bytes."},
	{Env: "KURRA_APT_MAX_UPLOAD_BYTES", Path: "publish_limits.apt", Description: "Largest .deb upload accepted, in bytes."},
	{Env: "KURRA_APK_MAX_UPLOAD_BYTES", Path: "publish_limits.apk", Description: "Largest .apk upload accepted, in bytes."},
	{Env: "KURRA_OCI_MAX_BLOB_BYTES", Path: "publish_limits.oci_blob", Description: "Largest container image blob pushed, in bytes."},
	{Env: "KURRA_HELM_MAX_CHART_BYTES", Path: "publish_limits.helm_chart", Description: "Largest Helm chart upload accepted, in bytes."},

	{Env: "KURRA_AWS_REGION", Path: "aws.region", Description: "Region of the STS client used for tenant buckets reached by assuming a role."},
	{Env: "KURRA_AWS_ASSUMER_ROLE_ARN", Path: "aws.assumer_role_arn", Description: "kurra's own IAM role, which tenant bucket roles trust; empty disables assume_role buckets."},
	{Env: "KURRA_GCP_SERVICE_ACCOUNT", Path: "gcp.service_account", Description: "kurra's own Google service account email, which tenants grant Token Creator on theirs; kurra signs in with Application Default Credentials. Empty disables gcp_service_account buckets."},

	{Env: "KURRA_PRESIGN_TTL", Path: "delivery.presign_ttl", Description: "How long a presigned download URL stays valid; at most 7 days."},
	{Env: "KURRA_REDIRECT_MIN_BYTES", Path: "delivery.redirect_min_bytes", Description: "Smallest object a redirect-mode registry sends to storage with a 307; smaller ones stream."},
	{Env: "KURRA_ALLOW_HTTP_PUBLIC_ENDPOINT", Path: "delivery.allow_http_public_endpoint", Description: "Allow a plain-http bucket public endpoint. For dev and test stacks only."},

	{Env: "KURRA_SETTINGS_CACHE_TTL", Path: "settings.cache_ttl", Description: "How long a tenant's effective settings are cached per process."},
	{Env: "KURRA_USAGE_FLUSH_INTERVAL", Path: "usage.flush_interval", Description: "How often metered usage is written to the database; at most 1m."},

	{Env: "KURRA_STORAGE_READ_IDLE_TIMEOUT", Path: "storage.read_idle_timeout", Description: "How long a read from the bucket may wait for more data before it fails."},
	{Env: "KURRA_STORAGE_WRITE_STALL_TIMEOUT", Path: "storage.write_stall_timeout", Description: "How long a write to the bucket may stall before it is abandoned."},
	{Env: "KURRA_STORAGE_PART_SIZE_BYTES", Path: "storage.part_size_bytes", DefaultDoc: "S3's 5 MiB minimum", Description: "Part size of multipart uploads to the bucket."},

	{Env: "KURRA_SPOOL_DIR", Path: "spool.dir", DefaultDoc: "the system temp directory", Description: "Local directory cold files are held in while they are fetched, checked and served."},
	{Env: "KURRA_SPOOL_BUDGET_BYTES", Path: "spool.budget_bytes", Description: "Disk the spooled files may take together; below the volume's size."},
	{Env: "KURRA_SPOOL_MAX_FILE_BYTES", Path: "spool.max_file_bytes", Description: "Largest file spooled whole; larger ones go to storage without a local copy."},
	{Env: "KURRA_SPOOL_SERVE_BUDGET_BYTES", Path: "spool.serve_budget_bytes", Description: "Disk committed files may keep in the spool while waiting requests read them."},
	{Env: "KURRA_SPOOL_WAIT", Path: "spool.wait", Description: "How long a cold fill waits for spool room before streaming from memory or answering 503."},

	{Env: "KURRA_FILL_DIRECT_MAX", Path: "fill.direct_max", DefaultDoc: "derived from the memory limit", Description: "Cold fills per replica that send a file to storage from memory; 0 derives it."},
	{Env: "KURRA_FILL_PART_WORKERS", Path: "fill.part_workers", Description: "Parts one cold fill sends to storage at once."},
	{Env: "KURRA_FILL_MAX_CHECKING", Path: "fill.max_checking", DefaultDoc: "four per CPU, at least 16", Description: "Cold fills per replica that check and commit their file at once; 0 derives it."},

	{Env: "KURRA_METADATA_FRESHNESS", Path: "metadata.freshness", Description: "How long a proxied metadata document is served from memory before asking the upstream again."},
	{Env: "KURRA_METADATA_STALE_WHILE_REVALIDATE", Path: "metadata.stale_while_revalidate", Description: "How much longer an older copy is served while it is revalidated in the background."},

	{Env: "KURRA_ADVISORY_CACHE_TTL", Path: "advisories.cache_ttl", Description: "How long a cached npm advisory lookup is served without a fresh check."},
	{Env: "KURRA_ADVISORY_SWEEP_INTERVAL", Path: "advisories.sweep_interval", Description: "How often cached npm versions have their advisories refreshed."},
	{Env: "KURRA_ADVISORY_SYNC_CHECK_TIMEOUT", Path: "advisories.sync_check_timeout", Description: "Time limit of the inline advisory check on a first pull, for tenants that block on it."},
	{Env: "KURRA_OSV_SYNC_ENABLED", Path: "advisories.osv.sync_enabled", Description: "Keep OSV advisory data in sync; turn off for an air-gapped install."},
	{Env: "KURRA_OSV_WORKERS", Path: "advisories.osv.workers", Description: "How many OSV sync jobs run at once on each replica. The first import runs one per ecosystem; 1 eases a small database at the cost of a longer import."},
	{Env: "KURRA_OSV_BLOCK_SWEEP_INTERVAL", Path: "advisories.osv.block_sweep_interval", Description: "How often cached versions are re-evaluated against synced OSV data for blocking."},
	{Env: "KURRA_OSV_INDEX_INTERVAL", Path: "advisories.osv.index_interval", Description: "How often cached versions are matched against OSV data for the advisories list."},
	{Env: "KURRA_EPSS_ENABLED", Path: "advisories.epss.enabled", Description: "Download FIRST.org EPSS scores; turn off for an air-gapped install."},
	{Env: "KURRA_KEV_ENABLED", Path: "advisories.kev.enabled", Description: "Download CISA's Known Exploited Vulnerabilities catalogue; turn off for an air-gapped install."},

	{Env: "KURRA_JOBS_COMPLETED_RETENTION", Path: "jobs.completed_retention", Description: "How long completed background jobs stay listed."},

	{Env: "KURRA_REGISTRY_RETENTION_INTERVAL", Path: "maintenance.registry_retention_interval", Description: "How often removed registries past their retention are purged."},
	{Env: "KURRA_MIRROR_CACHE_PRUNE_INTERVAL", Path: "maintenance.mirror_cache_prune_interval", Description: "How often unused cached files of mirror registries are evicted."},
	{Env: "KURRA_OCI_GC_INTERVAL", Path: "maintenance.oci_gc_interval", Description: "How often hosted Docker registries are cleaned up (uploads, removed images, blobs)."},

	{Env: "KURRA_NPM_PENDING_GRACE", Path: "hosted.npm.pending_grace", Description: "Age at which a pending npm version from a crashed publish is removed."},
	{Env: "KURRA_NPM_REAPER_INTERVAL", Path: "hosted.npm.reaper_interval", Description: "How often pending npm versions are looked for."},
	{Env: "KURRA_PYPI_PENDING_GRACE", Path: "hosted.pypi.pending_grace", Description: "Age at which a pending PyPI file from a crashed upload is removed."},
	{Env: "KURRA_PYPI_REAPER_INTERVAL", Path: "hosted.pypi.reaper_interval", Description: "How often pending PyPI files are looked for."},
	{Env: "KURRA_CARGO_PENDING_GRACE", Path: "hosted.cargo.pending_grace", Description: "Age at which a pending Cargo version from a crashed publish is removed."},
	{Env: "KURRA_CARGO_REAPER_INTERVAL", Path: "hosted.cargo.reaper_interval", Description: "How often pending Cargo versions are looked for."},
	{Env: "KURRA_RUBYGEMS_PENDING_GRACE", Path: "hosted.rubygems.pending_grace", Description: "Age at which a pending gem version from a crashed push is removed."},
	{Env: "KURRA_RUBYGEMS_REAPER_INTERVAL", Path: "hosted.rubygems.reaper_interval", Description: "How often pending gem versions are looked for."},
	{Env: "KURRA_GO_PENDING_GRACE", Path: "hosted.go.pending_grace", Description: "Age at which a pending Go module version from a crashed upload is removed."},
	{Env: "KURRA_GO_REAPER_INTERVAL", Path: "hosted.go.reaper_interval", Description: "How often pending Go module versions are looked for."},
	{Env: "KURRA_COMPOSER_PENDING_GRACE", Path: "hosted.composer.pending_grace", Description: "Age at which a pending Composer version from a crashed upload is removed."},
	{Env: "KURRA_COMPOSER_REAPER_INTERVAL", Path: "hosted.composer.reaper_interval", Description: "How often pending Composer versions are looked for."},
	{Env: "KURRA_NUGET_PENDING_GRACE", Path: "hosted.nuget.pending_grace", Description: "Age at which a pending NuGet version from a crashed push is removed."},
	{Env: "KURRA_NUGET_REAPER_INTERVAL", Path: "hosted.nuget.reaper_interval", Description: "How often pending NuGet versions are looked for."},
	{Env: "KURRA_RPM_PENDING_GRACE", Path: "hosted.rpm.pending_grace", Description: "Age at which a pending RPM package from a crashed upload is removed."},
	{Env: "KURRA_RPM_REAPER_INTERVAL", Path: "hosted.rpm.reaper_interval", Description: "How often pending RPM packages are looked for."},
	{Env: "KURRA_TERRAFORM_PENDING_GRACE", Path: "hosted.terraform.pending_grace", Description: "Age at which a pending Terraform module or provider version is removed."},
	{Env: "KURRA_TERRAFORM_REAPER_INTERVAL", Path: "hosted.terraform.reaper_interval", Description: "How often pending Terraform versions are looked for."},
	{Env: "KURRA_MAVEN_PENDING_GRACE", Path: "hosted.maven.pending_grace", Description: "Age at which a pending Maven file claim from a crashed deploy is removed."},
	{Env: "KURRA_MAVEN_REAPER_INTERVAL", Path: "hosted.maven.reaper_interval", Description: "How often pending Maven file claims are looked for."},
	{Env: "KURRA_APT_POOL_GRACE", Path: "hosted.apt.pool_grace", Description: "Age at which an uploaded .deb no package references is deleted."},
	{Env: "KURRA_APT_REAPER_INTERVAL", Path: "hosted.apt.reaper_interval", Description: "How often unreferenced .deb files are looked for."},
	{Env: "KURRA_APK_POOL_GRACE", Path: "hosted.apk.pool_grace", Description: "Age at which an uploaded .apk no package references is deleted."},
	{Env: "KURRA_APK_REAPER_INTERVAL", Path: "hosted.apk.reaper_interval", Description: "How often unreferenced .apk files are looked for."},

	{Env: "KURRA_APT_CACHE_IDLE", Path: "mirror.apt.cache_idle", Description: "How long a cached apt package of a mirror may go unfetched before eviction; 0 keeps it."},
	{Env: "KURRA_APT_BYHASH_IDLE", Path: "mirror.apt.byhash_idle", Description: "The same for apt by-hash index files."},
	{Env: "KURRA_APK_PACKAGE_CACHE_IDLE", Path: "mirror.apk.package_cache_idle", Description: "How long a cached apk package of a mirror may go unfetched before eviction; 0 keeps it."},
	{Env: "KURRA_APK_INDEX_CACHE_IDLE", Path: "mirror.apk.index_cache_idle", Description: "The same for cached apk indexes."},

	{Env: "KURRA_HOMEBREW_METADATA_ENABLED", Path: "homebrew.metadata.enabled", Description: "Serve Homebrew's signed formula metadata at /homebrew/api/ for HOMEBREW_API_DOMAIN."},
	{Env: "KURRA_HOMEBREW_METADATA_DIR", Path: "homebrew.metadata.dir", DefaultDoc: "the system temp directory", Description: "Where a replica keeps its copies of the Homebrew metadata files."},
	{Env: "KURRA_HOMEBREW_METADATA_BUDGET_BYTES", Path: "homebrew.metadata.budget_bytes", Description: "Disk those copies may take; every platform's files take about 300 MB."},
	{Env: "KURRA_HOMEBREW_METADATA_RATE", Path: "homebrew.metadata.rate", Description: "Requests per second per client address on the unauthenticated metadata route."},
	{Env: "KURRA_HOMEBREW_METADATA_BURST", Path: "homebrew.metadata.burst", Description: "Burst allowed above homebrew.metadata.rate."},

	{Env: "KURRA_REGISTRY_BASE_DOMAIN", Path: "registry.base_domain", Description: "Domain hostname-addressed registries are served under, as <slug>.<domain>; empty disables them."},
	{Env: "KURRA_REGISTRY_LISTEN_ADDR", Path: "registry.listen_addr", Description: "Address of the listener for hostname-addressed registries; empty turns it off."},
	{Env: "KURRA_REGISTRY_TLS_CERT_FILE", Path: "registry.tls_cert_file", Description: "TLS certificate for the registry listener; without it the listener is plain HTTP."},
	{Env: "KURRA_REGISTRY_TLS_KEY_FILE", Path: "registry.tls_key_file", Description: "TLS private key for the registry listener."},
	{Env: "KURRA_REGISTRY_HOSTNAME_VERIFY", Path: "registry.hostname.verify", Description: "How a custom registry hostname is proven: cname (a CNAME to the registry and the tenant's TXT record) or off."},
	{Env: "KURRA_REGISTRY_HOSTNAME_RECHECK_INTERVAL", Path: "registry.hostname.recheck_interval", Description: "How often verified custom hostnames are checked again."},
	{Env: "KURRA_REGISTRY_HOSTNAME_RECHECK_GRACE", Path: "registry.hostname.recheck_grace", Description: "How long a custom hostname may keep failing its check before it is released."},

	{Env: "KURRA_TELEMETRY", Path: "telemetry", Description: "Daily usage report to telemetry.kurra.dev: enabled or disabled. See docs/telemetry.md."},

	{Env: "KURRA_TRACING_ENABLED", Path: "tracing.enabled", Description: "Export OpenTelemetry traces over OTLP/http."},
	{Env: "KURRA_OTEL_EXPORTER_ENDPOINT", Path: "tracing.exporter_endpoint", Description: "OTLP/http collector URL; empty defers to the OTEL_EXPORTER_OTLP_* variables."},
	{Env: "KURRA_TRACE_SAMPLE_RATIO", Path: "tracing.sample_ratio", Description: "Fraction of traces recorded, between 0 and 1."},
}
