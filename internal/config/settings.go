package config

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Setting pairs a setting's environment variable with its path in the config
// file, such as KURRA_DB_MAX_OPEN_CONNS and database.max_open_conns.
type Setting struct {
	Env  string
	Path string
}

var (
	registryMu sync.RWMutex
	byEnv      = map[string]string{}
	byPath     = map[string]string{}
)

// RegisterSettings adds settings read outside this package, such as the
// enterprise build's. It panics on a name or path already taken, so a
// collision fails every test and every start.
func RegisterSettings(settings ...Setting) {
	registryMu.Lock()
	defer registryMu.Unlock()
	for _, s := range settings {
		if !strings.HasPrefix(s.Env, "KURRA_") || s.Path == "" {
			panic(fmt.Sprintf("config: invalid setting %+v", s))
		}
		if p, ok := byEnv[s.Env]; ok {
			panic(fmt.Sprintf("config: %s is already registered as %s", s.Env, p))
		}
		if e, ok := byPath[s.Path]; ok {
			panic(fmt.Sprintf("config: path %s is already registered for %s", s.Path, e))
		}
		for path := range byPath {
			if strings.HasPrefix(path, s.Path+".") || strings.HasPrefix(s.Path, path+".") {
				panic(fmt.Sprintf("config: path %s overlaps %s", s.Path, path))
			}
		}
		byEnv[s.Env] = s.Path
		byPath[s.Path] = s.Env
	}
}

// RegisterListSettings is RegisterSettings for settings that hold a
// comma-separated list: the file may give them as a YAML list.
func RegisterListSettings(settings ...Setting) {
	RegisterSettings(settings...)
	registryMu.Lock()
	defer registryMu.Unlock()
	for _, s := range settings {
		listSettings[s.Env] = true
	}
}

// Settings returns every registered setting, sorted by path.
func Settings() []Setting {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]Setting, 0, len(byPath))
	for path, env := range byPath {
		out = append(out, Setting{Env: env, Path: path})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func pathOf(env string) (string, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	p, ok := byEnv[env]
	return p, ok
}

func envOf(path string) (string, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	e, ok := byPath[path]
	return e, ok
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

func init() {
	RegisterSettings(coreSettings...)
}

// listSettings take a list in the file (a comma-separated variable). Guarded
// by registryMu.
var listSettings = map[string]bool{
	"KURRA_TRUSTED_PROXIES":           true,
	"KURRA_GITHUB_JOIN_ORGS":          true,
	"KURRA_GITHUB_JOIN_EMAIL_DOMAINS": true,
	"KURRA_GITHUB_JOIN_USERS":         true,
}

func isListSetting(env string) bool {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return listSettings[env]
}

// mappingSettings take a mapping in the file (a JSON object variable).
var mappingSettings = map[string]bool{
	"KURRA_UPSTREAM_HOST_LIMITS": true,
}

var coreSettings = []Setting{
	{"KURRA_ADDR", "server.addr"},
	{"KURRA_ENV", "server.environment"},
	{"KURRA_BASE_URL", "server.base_url"},
	{"KURRA_TLS_CERT_FILE", "server.tls_cert_file"},
	{"KURRA_TLS_KEY_FILE", "server.tls_key_file"},
	{"KURRA_TRUSTED_PROXIES", "server.trusted_proxies"},
	{"KURRA_METRICS_ADDR", "server.metrics_addr"},
	{"KURRA_RIVERUI_ADDR", "server.riverui_addr"},
	{"KURRA_MEMORY_LIMIT_RATIO", "server.memory_limit_ratio"},
	{"KURRA_HTTP_IDLE_TIMEOUT", "server.http.idle_timeout"},
	{"KURRA_HTTP_MAX_HEADER_BYTES", "server.http.max_header_bytes"},
	{"KURRA_HTTP_WRITE_IDLE_TIMEOUT", "server.http.write_idle_timeout"},
	{"KURRA_HTTP_BODY_IDLE_TIMEOUT", "server.http.body_idle_timeout"},
	{"KURRA_HTTP_BODY_MIN_RATE", "server.http.body_min_rate"},
	{"KURRA_SHUTDOWN_TIMEOUT", "server.shutdown.timeout"},
	{"KURRA_SHUTDOWN_ACCEPT_GRACE", "server.shutdown.accept_grace"},
	{"KURRA_SHUTDOWN_DRAIN_TIMEOUT", "server.shutdown.drain_timeout"},

	{"KURRA_DATABASE_URL", "database.url"},
	{"KURRA_DB_MAX_OPEN_CONNS", "database.max_open_conns"},
	{"KURRA_DB_MAX_IDLE_CONNS", "database.max_idle_conns"},
	{"KURRA_DB_CONN_MAX_IDLE_TIME", "database.conn_max_idle_time"},

	{"KURRA_URL_SIGNING_KEY", "security.url_signing_key"},
	{"KURRA_CREDENTIAL_ENCRYPTION_KEY", "security.credential_encryption_key"},
	{"KURRA_ALLOW_PRIVATE_UPSTREAMS", "security.allow_private_upstreams"},

	{"KURRA_BOOTSTRAP_TOKEN_FILE", "bootstrap.token_file"},
	{"KURRA_BOOTSTRAP_TOKEN_TTL", "bootstrap.token_ttl"},

	{"KURRA_SESSION_IDLE_TIMEOUT", "auth.session.idle_timeout"},
	{"KURRA_SESSION_MAX_LIFETIME", "auth.session.max_lifetime"},
	{"KURRA_GITHUB_CLIENT_ID", "auth.github.client_id"},
	{"KURRA_GITHUB_CLIENT_SECRET", "auth.github.client_secret"},
	{"KURRA_GITHUB_DEFAULT_TENANT_ID", "auth.github.default_tenant_id"},
	{"KURRA_GITHUB_DEFAULT_ROLE", "auth.github.default_role"},
	{"KURRA_GITHUB_ALLOW_SIGNUP", "auth.github.allow_signup"},
	{"KURRA_GITHUB_JOIN_ORGS", "auth.github.join.orgs"},
	{"KURRA_GITHUB_JOIN_EMAIL_DOMAINS", "auth.github.join.email_domains"},
	{"KURRA_GITHUB_JOIN_USERS", "auth.github.join.users"},
	{"KURRA_GITHUB_JOIN_ANY", "auth.github.join.any"},

	{"KURRA_GITLAB_CI_ISSUER", "workload_identity.gitlab_ci_issuer"},

	{"KURRA_UPSTREAM_RATE_LIMIT", "upstream.rate_limit"},
	{"KURRA_UPSTREAM_RATE_BURST", "upstream.rate_burst"},
	{"KURRA_UPSTREAM_METADATA_RATE_LIMIT", "upstream.metadata_rate_limit"},
	{"KURRA_UPSTREAM_METADATA_RATE_BURST", "upstream.metadata_rate_burst"},
	{"KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST", "upstream.max_inflight_per_host"},
	{"KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL", "upstream.max_inflight_total"},
	{"KURRA_UPSTREAM_QUEUE_WAIT", "upstream.queue_wait"},
	{"KURRA_UPSTREAM_FAIR_QUEUING", "upstream.fair_queuing"},
	{"KURRA_UPSTREAM_HOST_LIMITS", "upstream.host_limits"},

	{"KURRA_TENANT_RATE_LIMIT", "tenant_limits.rate_limit"},
	{"KURRA_TENANT_RATE_BURST", "tenant_limits.rate_burst"},
	{"KURRA_TENANT_CONCURRENCY_LIMIT", "tenant_limits.concurrency_limit"},

	{"KURRA_NPM_MAX_PUBLISH_BYTES", "publish_limits.npm"},
	{"KURRA_PYPI_MAX_UPLOAD_BYTES", "publish_limits.pypi"},
	{"KURRA_CARGO_MAX_PUBLISH_BYTES", "publish_limits.cargo"},
	{"KURRA_MAVEN_MAX_DEPLOY_BYTES", "publish_limits.maven"},
	{"KURRA_NUGET_MAX_PUSH_BYTES", "publish_limits.nuget"},
	{"KURRA_GO_MAX_UPLOAD_BYTES", "publish_limits.go"},
	{"KURRA_RUBYGEMS_MAX_PUSH_BYTES", "publish_limits.rubygems"},
	{"KURRA_TERRAFORM_MODULE_MAX_UPLOAD_BYTES", "publish_limits.terraform_module"},
	{"KURRA_TERRAFORM_PROVIDER_MAX_UPLOAD_BYTES", "publish_limits.terraform_provider"},
	{"KURRA_COMPOSER_MAX_UPLOAD_BYTES", "publish_limits.composer"},
	{"KURRA_RPM_MAX_UPLOAD_BYTES", "publish_limits.rpm"},
	{"KURRA_APT_MAX_UPLOAD_BYTES", "publish_limits.apt"},
	{"KURRA_APK_MAX_UPLOAD_BYTES", "publish_limits.apk"},
	{"KURRA_OCI_MAX_BLOB_BYTES", "publish_limits.oci_blob"},
	{"KURRA_HELM_MAX_CHART_BYTES", "publish_limits.helm_chart"},

	{"KURRA_AWS_REGION", "aws.region"},
	{"KURRA_AWS_ASSUMER_ROLE_ARN", "aws.assumer_role_arn"},

	{"KURRA_PRESIGN_TTL", "delivery.presign_ttl"},
	{"KURRA_REDIRECT_MIN_BYTES", "delivery.redirect_min_bytes"},
	{"KURRA_ALLOW_HTTP_PUBLIC_ENDPOINT", "delivery.allow_http_public_endpoint"},

	{"KURRA_SETTINGS_CACHE_TTL", "settings.cache_ttl"},
	{"KURRA_USAGE_FLUSH_INTERVAL", "usage.flush_interval"},

	{"KURRA_STORAGE_READ_IDLE_TIMEOUT", "storage.read_idle_timeout"},
	{"KURRA_STORAGE_WRITE_STALL_TIMEOUT", "storage.write_stall_timeout"},
	{"KURRA_STORAGE_PART_SIZE_BYTES", "storage.part_size_bytes"},

	{"KURRA_SPOOL_DIR", "spool.dir"},
	{"KURRA_SPOOL_BUDGET_BYTES", "spool.budget_bytes"},
	{"KURRA_SPOOL_MAX_FILE_BYTES", "spool.max_file_bytes"},
	{"KURRA_SPOOL_SERVE_BUDGET_BYTES", "spool.serve_budget_bytes"},
	{"KURRA_SPOOL_WAIT", "spool.wait"},

	{"KURRA_FILL_DIRECT_MAX", "fill.direct_max"},
	{"KURRA_FILL_PART_WORKERS", "fill.part_workers"},
	{"KURRA_FILL_MAX_CHECKING", "fill.max_checking"},

	{"KURRA_METADATA_FRESHNESS", "metadata.freshness"},
	{"KURRA_METADATA_STALE_WHILE_REVALIDATE", "metadata.stale_while_revalidate"},

	{"KURRA_ADVISORY_CACHE_TTL", "advisories.cache_ttl"},
	{"KURRA_ADVISORY_SWEEP_INTERVAL", "advisories.sweep_interval"},
	{"KURRA_ADVISORY_SYNC_CHECK_TIMEOUT", "advisories.sync_check_timeout"},
	{"KURRA_OSV_SYNC_ENABLED", "advisories.osv.sync_enabled"},
	{"KURRA_OSV_BLOCK_SWEEP_INTERVAL", "advisories.osv.block_sweep_interval"},
	{"KURRA_OSV_INDEX_INTERVAL", "advisories.osv.index_interval"},
	{"KURRA_EPSS_ENABLED", "advisories.epss.enabled"},
	{"KURRA_KEV_ENABLED", "advisories.kev.enabled"},

	{"KURRA_JOBS_COMPLETED_RETENTION", "jobs.completed_retention"},

	{"KURRA_REGISTRY_RETENTION_INTERVAL", "maintenance.registry_retention_interval"},
	{"KURRA_MIRROR_CACHE_PRUNE_INTERVAL", "maintenance.mirror_cache_prune_interval"},
	{"KURRA_OCI_GC_INTERVAL", "maintenance.oci_gc_interval"},

	{"KURRA_NPM_PENDING_GRACE", "hosted.npm.pending_grace"},
	{"KURRA_NPM_REAPER_INTERVAL", "hosted.npm.reaper_interval"},
	{"KURRA_PYPI_PENDING_GRACE", "hosted.pypi.pending_grace"},
	{"KURRA_PYPI_REAPER_INTERVAL", "hosted.pypi.reaper_interval"},
	{"KURRA_CARGO_PENDING_GRACE", "hosted.cargo.pending_grace"},
	{"KURRA_CARGO_REAPER_INTERVAL", "hosted.cargo.reaper_interval"},
	{"KURRA_RUBYGEMS_PENDING_GRACE", "hosted.rubygems.pending_grace"},
	{"KURRA_RUBYGEMS_REAPER_INTERVAL", "hosted.rubygems.reaper_interval"},
	{"KURRA_GO_PENDING_GRACE", "hosted.go.pending_grace"},
	{"KURRA_GO_REAPER_INTERVAL", "hosted.go.reaper_interval"},
	{"KURRA_COMPOSER_PENDING_GRACE", "hosted.composer.pending_grace"},
	{"KURRA_COMPOSER_REAPER_INTERVAL", "hosted.composer.reaper_interval"},
	{"KURRA_NUGET_PENDING_GRACE", "hosted.nuget.pending_grace"},
	{"KURRA_NUGET_REAPER_INTERVAL", "hosted.nuget.reaper_interval"},
	{"KURRA_RPM_PENDING_GRACE", "hosted.rpm.pending_grace"},
	{"KURRA_RPM_REAPER_INTERVAL", "hosted.rpm.reaper_interval"},
	{"KURRA_TERRAFORM_PENDING_GRACE", "hosted.terraform.pending_grace"},
	{"KURRA_TERRAFORM_REAPER_INTERVAL", "hosted.terraform.reaper_interval"},
	{"KURRA_MAVEN_PENDING_GRACE", "hosted.maven.pending_grace"},
	{"KURRA_MAVEN_REAPER_INTERVAL", "hosted.maven.reaper_interval"},
	{"KURRA_APT_POOL_GRACE", "hosted.apt.pool_grace"},
	{"KURRA_APT_REAPER_INTERVAL", "hosted.apt.reaper_interval"},
	{"KURRA_APK_POOL_GRACE", "hosted.apk.pool_grace"},
	{"KURRA_APK_REAPER_INTERVAL", "hosted.apk.reaper_interval"},

	{"KURRA_APT_CACHE_IDLE", "mirror.apt.cache_idle"},
	{"KURRA_APT_BYHASH_IDLE", "mirror.apt.byhash_idle"},
	{"KURRA_APK_PACKAGE_CACHE_IDLE", "mirror.apk.package_cache_idle"},
	{"KURRA_APK_INDEX_CACHE_IDLE", "mirror.apk.index_cache_idle"},

	{"KURRA_HOMEBREW_METADATA_ENABLED", "homebrew.metadata.enabled"},
	{"KURRA_HOMEBREW_METADATA_DIR", "homebrew.metadata.dir"},
	{"KURRA_HOMEBREW_METADATA_BUDGET_BYTES", "homebrew.metadata.budget_bytes"},
	{"KURRA_HOMEBREW_METADATA_RATE", "homebrew.metadata.rate"},
	{"KURRA_HOMEBREW_METADATA_BURST", "homebrew.metadata.burst"},

	{"KURRA_REGISTRY_BASE_DOMAIN", "registry.base_domain"},
	{"KURRA_REGISTRY_LISTEN_ADDR", "registry.listen_addr"},
	{"KURRA_REGISTRY_TLS_CERT_FILE", "registry.tls_cert_file"},
	{"KURRA_REGISTRY_TLS_KEY_FILE", "registry.tls_key_file"},
	{"KURRA_REGISTRY_HOSTNAME_VERIFY", "registry.hostname.verify"},
	{"KURRA_REGISTRY_HOSTNAME_RECHECK_INTERVAL", "registry.hostname.recheck_interval"},
	{"KURRA_REGISTRY_HOSTNAME_RECHECK_GRACE", "registry.hostname.recheck_grace"},

	{"KURRA_TELEMETRY", "telemetry"},

	{"KURRA_TRACING_ENABLED", "tracing.enabled"},
	{"KURRA_OTEL_EXPORTER_ENDPOINT", "tracing.exporter_endpoint"},
	{"KURRA_TRACE_SAMPLE_RATIO", "tracing.sample_ratio"},
}
