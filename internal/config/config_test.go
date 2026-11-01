package config

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLoad_DatabasePool(t *testing.T) {
	c := Load()
	if c.DBMaxOpenConns != 64 || c.DBMaxIdleConns != 64 || c.DBConnMaxIdleTime != 5*time.Minute {
		t.Errorf("defaults = %d, %d, %s", c.DBMaxOpenConns, c.DBMaxIdleConns, c.DBConnMaxIdleTime)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}

	cases := []struct{ key, value string }{
		{"KURRA_DB_MAX_OPEN_CONNS", "0"},
		{"KURRA_DB_MAX_OPEN_CONNS", "lots"},
		{"KURRA_DB_MAX_IDLE_CONNS", "-1"},
		{"KURRA_DB_MAX_IDLE_CONNS", "2.5"},
		{"KURRA_DB_CONN_MAX_IDLE_TIME", "0s"},
		{"KURRA_DB_CONN_MAX_IDLE_TIME", "5 minutes"},
	}
	for _, tc := range cases {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if err := Load().Validate(); err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Errorf("Validate() = %v, want an error naming %s", err, tc.key)
			}
		})
	}

	t.Setenv("KURRA_DB_MAX_OPEN_CONNS", "20")
	t.Setenv("KURRA_DB_MAX_IDLE_CONNS", "10")
	t.Setenv("KURRA_DB_CONN_MAX_IDLE_TIME", "1m")
	if c := Load(); c.DBMaxOpenConns != 20 || c.DBMaxIdleConns != 10 || c.DBConnMaxIdleTime != time.Minute {
		t.Errorf("set = %d, %d, %s", c.DBMaxOpenConns, c.DBMaxIdleConns, c.DBConnMaxIdleTime)
	}
}

func TestLoad_PublishLimitsDefaults(t *testing.T) {
	t.Setenv("KURRA_NPM_MAX_PUBLISH_BYTES", "")
	t.Setenv("KURRA_PYPI_MAX_UPLOAD_BYTES", "")
	t.Setenv("KURRA_CARGO_MAX_PUBLISH_BYTES", "")
	t.Setenv("KURRA_MAVEN_MAX_DEPLOY_BYTES", "")
	t.Setenv("KURRA_NUGET_MAX_PUSH_BYTES", "")
	t.Setenv("KURRA_GO_MAX_UPLOAD_BYTES", "")
	t.Setenv("KURRA_RUBYGEMS_MAX_PUSH_BYTES", "")
	t.Setenv("KURRA_TERRAFORM_MODULE_MAX_UPLOAD_BYTES", "")
	t.Setenv("KURRA_TERRAFORM_PROVIDER_MAX_UPLOAD_BYTES", "")
	t.Setenv("KURRA_COMPOSER_MAX_UPLOAD_BYTES", "")
	t.Setenv("KURRA_RPM_MAX_UPLOAD_BYTES", "")
	t.Setenv("KURRA_APT_MAX_UPLOAD_BYTES", "")
	t.Setenv("KURRA_APK_MAX_UPLOAD_BYTES", "")
	t.Setenv("KURRA_OCI_MAX_BLOB_BYTES", "")
	t.Setenv("KURRA_HELM_MAX_CHART_BYTES", "")

	got := Load().PublishLimits
	want := PublishLimits{Npm: 100 << 20, PyPI: 100 << 20, Cargo: 10 << 20, Maven: 1 << 30, NuGet: 250 << 20, Go: 500 << 20, RubyGems: 100 << 20, TerraformModule: 100 << 20, TerraformProvider: 512 << 20, Composer: 100 << 20, RPM: 1 << 30, Apt: 1 << 30, Apk: 1 << 30, OCIBlob: 50 << 30, HelmChart: 100 << 20}
	if got != want {
		t.Fatalf("PublishLimits = %+v, want %+v", got, want)
	}
}

// A GitHub sign-in that joins a tenant gets the least-privileged role that
// can still pull, unless the operator chooses otherwise.
func TestLoad_GitHubDefaultRoleIsReader(t *testing.T) {
	t.Setenv("KURRA_GITHUB_DEFAULT_ROLE", "")
	if got := Load().GitHubDefaultRole; got != "reader" {
		t.Fatalf("GitHubDefaultRole = %q, want reader", got)
	}
	t.Setenv("KURRA_GITHUB_DEFAULT_ROLE", "publisher")
	if got := Load().GitHubDefaultRole; got != "publisher" {
		t.Fatalf("GitHubDefaultRole = %q, want publisher", got)
	}
}

func TestLoad_GitHubJoinSettings(t *testing.T) {
	for _, k := range []string{"KURRA_GITHUB_JOIN_ORGS", "KURRA_GITHUB_JOIN_EMAIL_DOMAINS", "KURRA_GITHUB_JOIN_USERS", "KURRA_GITHUB_JOIN_ANY"} {
		t.Setenv(k, "")
	}
	c := Load()
	if len(c.GitHubJoinOrgs)+len(c.GitHubJoinEmailDomains)+len(c.GitHubJoinUsers) != 0 || c.GitHubJoinAny {
		t.Fatalf("defaults admit someone: %+v", c)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}

	t.Setenv("KURRA_GITHUB_JOIN_ORGS", " acme , id:7,,")
	t.Setenv("KURRA_GITHUB_JOIN_EMAIL_DOMAINS", "acme.com")
	t.Setenv("KURRA_GITHUB_JOIN_USERS", ",")
	c = Load()
	if !slices.Equal(c.GitHubJoinOrgs, []string{"acme", "id:7"}) || !slices.Equal(c.GitHubJoinEmailDomains, []string{"acme.com"}) || len(c.GitHubJoinUsers) != 0 {
		t.Fatalf("lists = %v %v %v", c.GitHubJoinOrgs, c.GitHubJoinEmailDomains, c.GitHubJoinUsers)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestValidate_GitHubJoinAny(t *testing.T) {
	cases := map[string]struct {
		env     map[string]string
		wantErr string
	}{
		"alone with the reader role": {map[string]string{"KURRA_GITHUB_JOIN_ANY": "true"}, ""},
		"with a list": {map[string]string{"KURRA_GITHUB_JOIN_ANY": "true", "KURRA_GITHUB_JOIN_USERS": "octocat"},
			"cannot be combined"},
		"with a non-reader role": {map[string]string{"KURRA_GITHUB_JOIN_ANY": "true", "KURRA_GITHUB_DEFAULT_ROLE": "publisher"},
			"KURRA_GITHUB_DEFAULT_ROLE=reader"},
		"unparseable":  {map[string]string{"KURRA_GITHUB_JOIN_ANY": "yes"}, "must be true or false"},
		"explicit off": {map[string]string{"KURRA_GITHUB_JOIN_ANY": "false", "KURRA_GITHUB_DEFAULT_ROLE": "publisher"}, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			for _, k := range []string{"KURRA_GITHUB_JOIN_ORGS", "KURRA_GITHUB_JOIN_EMAIL_DOMAINS", "KURRA_GITHUB_JOIN_USERS", "KURRA_GITHUB_JOIN_ANY", "KURRA_GITHUB_DEFAULT_ROLE"} {
				t.Setenv(k, tc.env[k])
			}
			err := Load().Validate()
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("Validate() = %v, want nil", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("Validate() = %v, want an error containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestLoad_OSVSyncEnabled(t *testing.T) {
	cases := map[string]struct {
		value   string
		want    bool
		wantErr bool
	}{
		"unset":   {"", true, false},
		"true":    {"true", true, false},
		"false":   {"false", false, false},
		"zero":    {"0", false, false},
		"invalid": {"ture", true, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("KURRA_OSV_SYNC_ENABLED", tc.value)
			c := Load()
			if c.OSVSyncEnabled != tc.want {
				t.Errorf("OSVSyncEnabled = %v, want %v", c.OSVSyncEnabled, tc.want)
			}
			err := c.Validate()
			if tc.wantErr != (err != nil) || (err != nil && !strings.Contains(err.Error(), "KURRA_OSV_SYNC_ENABLED")) {
				t.Errorf("Validate() = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestLoad_EPSSEnabled(t *testing.T) {
	cases := map[string]struct {
		value   string
		want    bool
		wantErr bool
	}{
		"unset":   {"", true, false},
		"true":    {"true", true, false},
		"false":   {"false", false, false},
		"zero":    {"0", false, false},
		"invalid": {"ture", true, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("KURRA_EPSS_ENABLED", tc.value)
			c := Load()
			if c.EPSSEnabled != tc.want {
				t.Errorf("EPSSEnabled = %v, want %v", c.EPSSEnabled, tc.want)
			}
			err := c.Validate()
			if tc.wantErr != (err != nil) || (err != nil && !strings.Contains(err.Error(), "KURRA_EPSS_ENABLED")) {
				t.Errorf("Validate() = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestLoad_KEVEnabled(t *testing.T) {
	cases := map[string]struct {
		value   string
		want    bool
		wantErr bool
	}{
		"unset":   {"", true, false},
		"true":    {"true", true, false},
		"false":   {"false", false, false},
		"zero":    {"0", false, false},
		"invalid": {"ture", true, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("KURRA_KEV_ENABLED", tc.value)
			c := Load()
			if c.KEVEnabled != tc.want {
				t.Errorf("KEVEnabled = %v, want %v", c.KEVEnabled, tc.want)
			}
			err := c.Validate()
			if tc.wantErr != (err != nil) || (err != nil && !strings.Contains(err.Error(), "KURRA_KEV_ENABLED")) {
				t.Errorf("Validate() = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestLoad_SettingsCacheTTL(t *testing.T) {
	t.Setenv("KURRA_SETTINGS_CACHE_TTL", "")
	if c := Load(); c.SettingsCacheTTL != DefaultSettingsCacheTTL || c.Validate() != nil {
		t.Fatalf("default = %v (validate: %v)", c.SettingsCacheTTL, c.Validate())
	}
	t.Setenv("KURRA_SETTINGS_CACHE_TTL", "1s")
	if c := Load(); c.SettingsCacheTTL != time.Second {
		t.Fatalf("override = %v", c.SettingsCacheTTL)
	}
	t.Setenv("KURRA_SETTINGS_CACHE_TTL", "soon")
	if c := Load(); c.Validate() == nil {
		t.Fatal("an unparseable TTL must fail validation")
	}
}

func TestLoad_UsageFlushInterval(t *testing.T) {
	t.Setenv("KURRA_USAGE_FLUSH_INTERVAL", "")
	if c := Load(); c.UsageFlushInterval != DefaultUsageFlushInterval || c.Validate() != nil {
		t.Fatalf("default = %v (validate: %v)", c.UsageFlushInterval, c.Validate())
	}
	t.Setenv("KURRA_USAGE_FLUSH_INTERVAL", "1s")
	if c := Load(); c.UsageFlushInterval != time.Second || c.Validate() != nil {
		t.Fatalf("override = %v (validate: %v)", c.UsageFlushInterval, c.Validate())
	}
	for _, bad := range []string{"soon", "0s", "2m"} {
		t.Setenv("KURRA_USAGE_FLUSH_INTERVAL", bad)
		if err := Load().Validate(); err == nil || !strings.Contains(err.Error(), "KURRA_USAGE_FLUSH_INTERVAL") {
			t.Fatalf("%q: Validate() = %v, want an error naming KURRA_USAGE_FLUSH_INTERVAL", bad, err)
		}
	}
}

func TestLoad_MetadataFreshness(t *testing.T) {
	t.Setenv("KURRA_METADATA_FRESHNESS", "")
	t.Setenv("KURRA_METADATA_STALE_WHILE_REVALIDATE", "")
	if c := Load(); c.MetadataFreshness != time.Minute || c.MetadataStaleWhileRevalidate != time.Minute || c.Validate() != nil {
		t.Fatalf("defaults = %v, %v (validate: %v)", c.MetadataFreshness, c.MetadataStaleWhileRevalidate, c.Validate())
	}
	t.Setenv("KURRA_METADATA_FRESHNESS", "0")
	t.Setenv("KURRA_METADATA_STALE_WHILE_REVALIDATE", "0s")
	if c := Load(); c.MetadataFreshness != 0 || c.MetadataStaleWhileRevalidate != 0 || c.Validate() != nil {
		t.Fatalf("zero = %v, %v (validate: %v)", c.MetadataFreshness, c.MetadataStaleWhileRevalidate, c.Validate())
	}
	for _, key := range []string{"KURRA_METADATA_FRESHNESS", "KURRA_METADATA_STALE_WHILE_REVALIDATE"} {
		for _, bad := range []string{"soon", "-1s"} {
			t.Run(key+"="+bad, func(t *testing.T) {
				t.Setenv(key, bad)
				if c := Load(); c.Validate() == nil {
					t.Fatalf("%s=%s passed validation", key, bad)
				}
			})
		}
	}
}

func TestValidate_ShutdownTimeout(t *testing.T) {
	cases := []struct {
		name, env string
		want      time.Duration
		wantErr   bool
	}{
		{"unset uses the default", "", DefaultShutdownTimeout, false},
		{"explicit", "40s", 40 * time.Second, false},
		{"exactly the minimum", "10s", MinShutdownTimeout, false},
		{"below the minimum", "9s", 9 * time.Second, true},
		{"zero", "0", 0, true},
		{"negative", "-5s", -5 * time.Second, true},
		{"unparseable", "soon", -1, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KURRA_SHUTDOWN_TIMEOUT", tc.env)
			c := Load()
			if c.ShutdownTimeout != tc.want {
				t.Fatalf("ShutdownTimeout = %v, want %v", c.ShutdownTimeout, tc.want)
			}
			err := c.Validate()
			switch {
			case tc.wantErr && (err == nil || !strings.Contains(err.Error(), "KURRA_SHUTDOWN_TIMEOUT")):
				t.Fatalf("Validate() = %v, want an error naming KURRA_SHUTDOWN_TIMEOUT", err)
			case !tc.wantErr && err != nil:
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestLoad_UpstreamRateLimits(t *testing.T) {
	vars := []string{"KURRA_UPSTREAM_RATE_LIMIT", "KURRA_UPSTREAM_RATE_BURST", "KURRA_UPSTREAM_METADATA_RATE_LIMIT", "KURRA_UPSTREAM_METADATA_RATE_BURST"}
	for _, k := range vars {
		t.Setenv(k, "")
	}
	c := Load()
	if c.UpstreamRateLimit != 200 || c.UpstreamRateBurst != 400 || c.UpstreamMetadataRateLimit != 200 || c.UpstreamMetadataRateBurst != 400 {
		t.Fatalf("defaults = %v/%d artifacts, %v/%d metadata; want 200/400 each",
			c.UpstreamRateLimit, c.UpstreamRateBurst, c.UpstreamMetadataRateLimit, c.UpstreamMetadataRateBurst)
	}

	t.Setenv("KURRA_UPSTREAM_METADATA_RATE_LIMIT", "50")
	t.Setenv("KURRA_UPSTREAM_METADATA_RATE_BURST", "100")
	if c := Load(); c.UpstreamMetadataRateLimit != 50 || c.UpstreamMetadataRateBurst != 100 || c.UpstreamRateLimit != 200 {
		t.Fatalf("metadata override = %v/%d, artifacts %v", c.UpstreamMetadataRateLimit, c.UpstreamMetadataRateBurst, c.UpstreamRateLimit)
	}
}

func TestLoad_UpstreamInflight(t *testing.T) {
	for _, k := range []string{"KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST", "KURRA_UPSTREAM_QUEUE_WAIT", "KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL", "KURRA_UPSTREAM_FAIR_QUEUING", "KURRA_UPSTREAM_HOST_LIMITS"} {
		t.Setenv(k, "")
	}
	c := Load()
	if c.UpstreamMaxInflightPerHost != 64 || c.UpstreamQueueWait != 5*time.Second || !c.UpstreamFairQueuing || c.UpstreamHostLimits != nil {
		t.Fatalf("defaults = %d per host, %s wait, fair queuing %v, host limits %v; want 64, 5s, on, none",
			c.UpstreamMaxInflightPerHost, c.UpstreamQueueWait, c.UpstreamFairQueuing, c.UpstreamHostLimits)
	}
	if c.UpstreamMaxInflightTotal != UpstreamMaxInflightTotalFromMemory {
		t.Fatalf("total unset = %d, want UpstreamMaxInflightTotalFromMemory", c.UpstreamMaxInflightTotal)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("defaults: %v", err)
	}

	t.Setenv("KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL", "40")
	if c := Load(); c.UpstreamMaxInflightTotal != 40 {
		t.Fatalf("total = %d, want 40", c.UpstreamMaxInflightTotal)
	}

	t.Setenv("KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST", "0")
	t.Setenv("KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL", "0")
	t.Setenv("KURRA_UPSTREAM_QUEUE_WAIT", "0")
	t.Setenv("KURRA_UPSTREAM_FAIR_QUEUING", "false")
	c = Load()
	if err := c.Validate(); err != nil {
		t.Fatalf("all off: %v", err)
	}
	if c.UpstreamMaxInflightTotal != 0 || c.UpstreamFairQueuing {
		t.Fatalf("total = %d, fair queuing %v; want 0 and off", c.UpstreamMaxInflightTotal, c.UpstreamFairQueuing)
	}

	for _, tc := range []struct{ key, value string }{
		{"KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST", "-1"},
		{"KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST", "many"},
		{"KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL", "-1"},
		{"KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL", "lots"},
		{"KURRA_UPSTREAM_QUEUE_WAIT", "-1s"},
		{"KURRA_UPSTREAM_QUEUE_WAIT", "soon"},
		{"KURRA_UPSTREAM_FAIR_QUEUING", "maybe"},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if err := Load().Validate(); err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("Validate() = %v, want an error naming %s", err, tc.key)
			}
		})
	}
}

// KURRA_UPSTREAM_HOST_LIMITS is a JSON object of hosts to limits, each field
// checked; a malformed value names the setting.
func TestLoad_UpstreamHostLimits(t *testing.T) {
	t.Setenv("KURRA_UPSTREAM_HOST_LIMITS", `{"ghcr.io": {"max_inflight": 16, "rps": 50, "burst": 100}, "Registry-1.Docker.io:443": {"cluster_max_inflight": 128}}`)
	c := Load()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	want := map[string]UpstreamHostLimit{
		"ghcr.io":                  {MaxInflight: 16, RPS: 50, Burst: 100},
		"Registry-1.Docker.io:443": {ClusterMaxInflight: 128},
	}
	if len(c.UpstreamHostLimits) != len(want) {
		t.Fatalf("limits = %+v, want %+v", c.UpstreamHostLimits, want)
	}
	for host, l := range want {
		if c.UpstreamHostLimits[host] != l {
			t.Fatalf("%s = %+v, want %+v", host, c.UpstreamHostLimits[host], l)
		}
	}
	for _, bad := range []string{
		`[1]`,
		`{"ghcr.io": {"max_inflight": "many"}}`,
		`{"ghcr.io": {"max_inflite": 4}}`,
		`{"ghcr.io": {"max_inflight": -1}}`,
		`{"ghcr.io": {"max_inflight": 4, "cluster_max_inflight": 8}}`,
		`{"ghcr.io": {"rps": 5}}`,
		`{"ghcr.io": {"burst": 5}}`,
		`{"https://ghcr.io": {"max_inflight": 4}}`,
		`{"ghcr.io/v2": {"max_inflight": 4}}`,
		`{"": {"max_inflight": 4}}`,
		`{"ghcr.io": {}} {}`,
	} {
		t.Run(bad, func(t *testing.T) {
			t.Setenv("KURRA_UPSTREAM_HOST_LIMITS", bad)
			if err := Load().Validate(); err == nil || !strings.Contains(err.Error(), "KURRA_UPSTREAM_HOST_LIMITS") {
				t.Fatalf("Validate() = %v, want an error naming KURRA_UPSTREAM_HOST_LIMITS", err)
			}
		})
	}
}

// A retired setting still set is listed for a warning, and refuses nothing.
func TestLoad_RemovedUpstreamSettings(t *testing.T) {
	t.Setenv("KURRA_UPSTREAM_MAX_INFLIGHT_PER_TENANT", "32")
	t.Setenv("KURRA_UPSTREAM_QUEUE_PER_SLOT", "-3")
	c := Load()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.RemovedSettings, ","); got != "KURRA_UPSTREAM_MAX_INFLIGHT_PER_TENANT,KURRA_UPSTREAM_QUEUE_PER_SLOT" {
		t.Fatalf("removed settings = %q", got)
	}
}

func TestValidate_UpstreamRateLimits(t *testing.T) {
	cases := []struct {
		name, prefix, limit, burst string
		wantErr                    bool
	}{
		{"disabled", "KURRA_UPSTREAM_RATE", "0", "0", false},
		{"artifact rate negative", "KURRA_UPSTREAM_RATE", "-1", "10", true},
		{"artifact burst zero", "KURRA_UPSTREAM_RATE", "10", "0", true},
		{"metadata rate negative", "KURRA_UPSTREAM_METADATA_RATE", "-1", "10", true},
		{"metadata burst zero", "KURRA_UPSTREAM_METADATA_RATE", "10", "0", true},
		{"metadata disabled", "KURRA_UPSTREAM_METADATA_RATE", "0", "0", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.prefix+"_LIMIT", tc.limit)
			t.Setenv(tc.prefix+"_BURST", tc.burst)
			err := Load().Validate()
			switch {
			case tc.wantErr && (err == nil || !strings.Contains(err.Error(), tc.prefix)):
				t.Fatalf("Validate() = %v, want an error naming %s", err, tc.prefix)
			case !tc.wantErr && err != nil:
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestValidate_ShutdownAcceptGrace(t *testing.T) {
	cases := []struct {
		name, env string
		want      time.Duration
		wantErr   bool
	}{
		{"unset uses the default", "", DefaultShutdownAcceptGrace, false},
		{"explicit", "15s", 15 * time.Second, false},
		{"zero turns it off", "0", 0, false},
		{"negative", "-1s", -time.Second, true},
		{"unparseable", "soon", -1, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KURRA_SHUTDOWN_ACCEPT_GRACE", tc.env)
			c := Load()
			if c.ShutdownAcceptGrace != tc.want {
				t.Fatalf("ShutdownAcceptGrace = %v, want %v", c.ShutdownAcceptGrace, tc.want)
			}
			err := c.Validate()
			switch {
			case tc.wantErr && (err == nil || !strings.Contains(err.Error(), "KURRA_SHUTDOWN_ACCEPT_GRACE")):
				t.Fatalf("Validate() = %v, want an error naming KURRA_SHUTDOWN_ACCEPT_GRACE", err)
			case !tc.wantErr && err != nil:
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestValidate_ShutdownDrainTimeout(t *testing.T) {
	cases := []struct {
		name, env string
		want      time.Duration
		wantErr   bool
	}{
		{"unset uses the default", "", DefaultShutdownDrainTimeout, false},
		{"explicit", "15m", 15 * time.Minute, false},
		{"zero keeps the shutdown timeout's window", "0", 0, false},
		{"negative", "-1s", -time.Second, true},
		{"unparseable", "soon", -1, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KURRA_SHUTDOWN_DRAIN_TIMEOUT", tc.env)
			c := Load()
			if c.ShutdownDrainTimeout != tc.want {
				t.Fatalf("ShutdownDrainTimeout = %v, want %v", c.ShutdownDrainTimeout, tc.want)
			}
			err := c.Validate()
			switch {
			case tc.wantErr && (err == nil || !strings.Contains(err.Error(), "KURRA_SHUTDOWN_DRAIN_TIMEOUT")):
				t.Fatalf("Validate() = %v, want an error naming KURRA_SHUTDOWN_DRAIN_TIMEOUT", err)
			case !tc.wantErr && err != nil:
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestValidate_MemoryLimitRatio(t *testing.T) {
	cases := []struct {
		name, env string
		want      float64
		wantErr   bool
	}{
		{"unset uses the default", "", DefaultMemoryLimitRatio, false},
		{"explicit", "0.7", 0.7, false},
		{"zero turns it off", "0", 0, false},
		{"one", "1", 1, false},
		{"over one", "1.2", 1.2, true},
		{"negative", "-0.1", -0.1, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KURRA_MEMORY_LIMIT_RATIO", tc.env)
			c := Load()
			if c.MemoryLimitRatio != tc.want {
				t.Fatalf("MemoryLimitRatio = %v, want %v", c.MemoryLimitRatio, tc.want)
			}
			err := c.Validate()
			switch {
			case tc.wantErr && (err == nil || !strings.Contains(err.Error(), "KURRA_MEMORY_LIMIT_RATIO")):
				t.Fatalf("Validate() = %v, want an error naming KURRA_MEMORY_LIMIT_RATIO", err)
			case !tc.wantErr && err != nil:
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
	t.Run("unparseable", func(t *testing.T) {
		t.Setenv("KURRA_MEMORY_LIMIT_RATIO", "most")
		if err := Load().Validate(); err == nil || !strings.Contains(err.Error(), "KURRA_MEMORY_LIMIT_RATIO") {
			t.Fatalf("Validate() = %v, want an error naming KURRA_MEMORY_LIMIT_RATIO", err)
		}
	})
}

func TestValidate_HTTPLimits(t *testing.T) {
	cases := []struct {
		name, key, env, wantErr string
	}{
		{"defaults", "", "", ""},
		{"idle timeout explicit", "KURRA_HTTP_IDLE_TIMEOUT", "90s", ""},
		{"idle timeout zero", "KURRA_HTTP_IDLE_TIMEOUT", "0", "KURRA_HTTP_IDLE_TIMEOUT"},
		{"idle timeout unparseable", "KURRA_HTTP_IDLE_TIMEOUT", "long", "KURRA_HTTP_IDLE_TIMEOUT"},
		{"header bytes explicit", "KURRA_HTTP_MAX_HEADER_BYTES", "65536", ""},
		{"header bytes at the minimum", "KURRA_HTTP_MAX_HEADER_BYTES", "4096", ""},
		{"header bytes below the minimum", "KURRA_HTTP_MAX_HEADER_BYTES", "4095", "KURRA_HTTP_MAX_HEADER_BYTES"},
		{"header bytes unparseable", "KURRA_HTTP_MAX_HEADER_BYTES", "64k", "KURRA_HTTP_MAX_HEADER_BYTES"},
		{"write idle timeout explicit", "KURRA_HTTP_WRITE_IDLE_TIMEOUT", "5m", ""},
		{"write idle timeout zero", "KURRA_HTTP_WRITE_IDLE_TIMEOUT", "0", "KURRA_HTTP_WRITE_IDLE_TIMEOUT"},
		{"write idle timeout negative", "KURRA_HTTP_WRITE_IDLE_TIMEOUT", "-1s", "KURRA_HTTP_WRITE_IDLE_TIMEOUT"},
		{"write idle timeout unparseable", "KURRA_HTTP_WRITE_IDLE_TIMEOUT", "a while", "KURRA_HTTP_WRITE_IDLE_TIMEOUT"},
		{"body idle timeout explicit", "KURRA_HTTP_BODY_IDLE_TIMEOUT", "5m", ""},
		{"body idle timeout zero", "KURRA_HTTP_BODY_IDLE_TIMEOUT", "0", "KURRA_HTTP_BODY_IDLE_TIMEOUT"},
		{"body idle timeout unparseable", "KURRA_HTTP_BODY_IDLE_TIMEOUT", "soon", "KURRA_HTTP_BODY_IDLE_TIMEOUT"},
		{"body min rate explicit", "KURRA_HTTP_BODY_MIN_RATE", "1024", ""},
		{"body min rate negative", "KURRA_HTTP_BODY_MIN_RATE", "-5", "KURRA_HTTP_BODY_MIN_RATE"},
		{"body min rate unparseable", "KURRA_HTTP_BODY_MIN_RATE", "1k", "KURRA_HTTP_BODY_MIN_RATE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KURRA_HTTP_IDLE_TIMEOUT", "")
			t.Setenv("KURRA_HTTP_MAX_HEADER_BYTES", "")
			t.Setenv("KURRA_HTTP_WRITE_IDLE_TIMEOUT", "")
			t.Setenv("KURRA_HTTP_BODY_IDLE_TIMEOUT", "")
			t.Setenv("KURRA_HTTP_BODY_MIN_RATE", "")
			if tc.key != "" {
				t.Setenv(tc.key, tc.env)
			}
			c := Load()
			if tc.key == "" && (c.HTTPIdleTimeout != DefaultHTTPIdleTimeout || c.HTTPMaxHeaderBytes != DefaultHTTPMaxHeaderBytes || c.HTTPWriteIdleTimeout != DefaultHTTPWriteIdleTimeout ||
				c.HTTPBodyIdleTimeout != DefaultHTTPBodyIdleTimeout || c.HTTPBodyMinRate != 0) {
				t.Fatalf("defaults = %v, %d, %v, %v, %d", c.HTTPIdleTimeout, c.HTTPMaxHeaderBytes, c.HTTPWriteIdleTimeout, c.HTTPBodyIdleTimeout, c.HTTPBodyMinRate)
			}
			err := c.Validate()
			switch {
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("Validate() = %v, want an error naming %s", err, tc.wantErr)
			case tc.wantErr == "" && err != nil:
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestValidate_StorageStallLimits(t *testing.T) {
	cases := []struct {
		name, key, env, wantErr string
	}{
		{"defaults", "", "", ""},
		{"read idle explicit", "KURRA_STORAGE_READ_IDLE_TIMEOUT", "45s", ""},
		{"read idle zero", "KURRA_STORAGE_READ_IDLE_TIMEOUT", "0", "KURRA_STORAGE_READ_IDLE_TIMEOUT"},
		{"read idle unparseable", "KURRA_STORAGE_READ_IDLE_TIMEOUT", "soon", "KURRA_STORAGE_READ_IDLE_TIMEOUT"},
		{"write stall explicit", "KURRA_STORAGE_WRITE_STALL_TIMEOUT", "5m", ""},
		{"write stall negative", "KURRA_STORAGE_WRITE_STALL_TIMEOUT", "-1s", "KURRA_STORAGE_WRITE_STALL_TIMEOUT"},
		{"write stall unparseable", "KURRA_STORAGE_WRITE_STALL_TIMEOUT", "later", "KURRA_STORAGE_WRITE_STALL_TIMEOUT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KURRA_STORAGE_READ_IDLE_TIMEOUT", "")
			t.Setenv("KURRA_STORAGE_WRITE_STALL_TIMEOUT", "")
			if tc.key != "" {
				t.Setenv(tc.key, tc.env)
			}
			c := Load()
			if tc.key == "" && (c.StorageReadIdleTimeout != DefaultStorageReadIdleTimeout || c.StorageWriteStallTimeout != DefaultStorageWriteStallTimeout) {
				t.Fatalf("defaults = %v, %v", c.StorageReadIdleTimeout, c.StorageWriteStallTimeout)
			}
			err := c.Validate()
			switch {
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("Validate() = %v, want an error naming %s", err, tc.wantErr)
			case tc.wantErr == "" && err != nil:
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestValidate_Spool(t *testing.T) {
	cases := []struct {
		name, key, env, wantErr string
	}{
		{"defaults", "", "", ""},
		{"dir explicit", "KURRA_SPOOL_DIR", "/var/spool/kurra", ""},
		{"dir relative", "KURRA_SPOOL_DIR", "spool", "KURRA_SPOOL_DIR"},
		{"budget explicit", "KURRA_SPOOL_BUDGET_BYTES", "1073741824", ""},
		{"budget zero", "KURRA_SPOOL_BUDGET_BYTES", "0", "KURRA_SPOOL_BUDGET_BYTES"},
		{"budget unparseable", "KURRA_SPOOL_BUDGET_BYTES", "4GiB", "KURRA_SPOOL_BUDGET_BYTES"},
		{"file cap explicit", "KURRA_SPOOL_MAX_FILE_BYTES", "536870912", ""},
		{"file cap negative", "KURRA_SPOOL_MAX_FILE_BYTES", "-1", "KURRA_SPOOL_MAX_FILE_BYTES"},
		{"file cap unparseable", "KURRA_SPOOL_MAX_FILE_BYTES", "big", "KURRA_SPOOL_MAX_FILE_BYTES"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range []string{"KURRA_SPOOL_DIR", "KURRA_SPOOL_BUDGET_BYTES", "KURRA_SPOOL_MAX_FILE_BYTES"} {
				t.Setenv(k, "")
			}
			if tc.key != "" {
				t.Setenv(tc.key, tc.env)
			}
			c := Load()
			if tc.key == "" && (c.SpoolDir != os.TempDir() || c.SpoolBudgetBytes != 4<<30 || c.SpoolMaxFileBytes != 1<<30) {
				t.Fatalf("defaults = %q, %d, %d; want the temp directory, 4 GiB and 1 GiB", c.SpoolDir, c.SpoolBudgetBytes, c.SpoolMaxFileBytes)
			}
			if tc.key == "KURRA_SPOOL_DIR" && tc.wantErr == "" && c.SpoolDir != tc.env {
				t.Fatalf("SpoolDir = %q, want %q", c.SpoolDir, tc.env)
			}
			err := c.Validate()
			switch {
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("Validate() = %v, want an error naming %s", err, tc.wantErr)
			case tc.wantErr == "" && err != nil:
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestLoad_MirrorCachePrune(t *testing.T) {
	for _, k := range []string{"KURRA_MIRROR_CACHE_PRUNE_INTERVAL", "KURRA_APT_CACHE_IDLE", "KURRA_APT_BYHASH_IDLE"} {
		t.Setenv(k, "")
	}
	c := Load()
	if c.MirrorCachePruneInterval != 6*time.Hour || c.AptCacheIdle != 30*24*time.Hour || c.AptByHashIdle != 72*time.Hour {
		t.Fatalf("defaults = %v %v %v", c.MirrorCachePruneInterval, c.AptCacheIdle, c.AptByHashIdle)
	}
	t.Setenv("KURRA_MIRROR_CACHE_PRUNE_INTERVAL", "30m")
	t.Setenv("KURRA_APT_CACHE_IDLE", "0") // keep forever
	t.Setenv("KURRA_APT_BYHASH_IDLE", "24h")
	c = Load()
	if c.MirrorCachePruneInterval != 30*time.Minute || c.AptCacheIdle != 0 || c.AptByHashIdle != 24*time.Hour {
		t.Fatalf("overrides = %v %v %v", c.MirrorCachePruneInterval, c.AptCacheIdle, c.AptByHashIdle)
	}
}

func TestLoad_RegistryBaseDomain(t *testing.T) {
	t.Setenv("KURRA_REGISTRY_BASE_DOMAIN", "")
	if got := Load().RegistryBaseDomain; got != "" {
		t.Fatalf("default RegistryBaseDomain = %q, want empty", got)
	}
	t.Setenv("KURRA_REGISTRY_BASE_DOMAIN", "registry.example.com")
	if got := Load().RegistryBaseDomain; got != "registry.example.com" {
		t.Fatalf("RegistryBaseDomain = %q", got)
	}
}

func TestLoad_RegistryListener(t *testing.T) {
	for _, k := range []string{"KURRA_REGISTRY_LISTEN_ADDR", "KURRA_REGISTRY_TLS_CERT_FILE", "KURRA_REGISTRY_TLS_KEY_FILE"} {
		t.Setenv(k, "")
	}
	if c := Load(); c.RegistryListenAddr != "" || c.RegistryTLSCertFile != "" || c.RegistryTLSKeyFile != "" {
		t.Fatalf("registry listener must default to disabled: %+v", c)
	}
	t.Setenv("KURRA_REGISTRY_LISTEN_ADDR", ":8443")
	t.Setenv("KURRA_REGISTRY_TLS_CERT_FILE", "/c.pem")
	t.Setenv("KURRA_REGISTRY_TLS_KEY_FILE", "/k.pem")
	c := Load()
	if c.RegistryListenAddr != ":8443" || c.RegistryTLSCertFile != "/c.pem" || c.RegistryTLSKeyFile != "/k.pem" {
		t.Fatalf("registry listener = %q %q %q", c.RegistryListenAddr, c.RegistryTLSCertFile, c.RegistryTLSKeyFile)
	}
}

func TestLoad_RegistryHostnameVerify(t *testing.T) {
	t.Setenv("KURRA_REGISTRY_HOSTNAME_VERIFY", "")
	if got := Load().RegistryHostnameVerify; got != "cname" {
		t.Fatalf("default RegistryHostnameVerify = %q, want cname", got)
	}
	t.Setenv("KURRA_REGISTRY_HOSTNAME_VERIFY", "off")
	if got := Load().RegistryHostnameVerify; got != "off" {
		t.Fatalf("RegistryHostnameVerify = %q", got)
	}
}

func TestLoad_RegistryHostnameRecheck(t *testing.T) {
	t.Setenv("KURRA_REGISTRY_HOSTNAME_RECHECK_INTERVAL", "")
	t.Setenv("KURRA_REGISTRY_HOSTNAME_RECHECK_GRACE", "")
	c := Load()
	if c.RegistryHostnameRecheckInterval != 6*time.Hour || c.RegistryHostnameRecheckGrace != 7*24*time.Hour {
		t.Fatalf("defaults = %v / %v, want 6h / 168h", c.RegistryHostnameRecheckInterval, c.RegistryHostnameRecheckGrace)
	}
	t.Setenv("KURRA_REGISTRY_HOSTNAME_RECHECK_INTERVAL", "30m")
	t.Setenv("KURRA_REGISTRY_HOSTNAME_RECHECK_GRACE", "48h")
	c = Load()
	if c.RegistryHostnameRecheckInterval != 30*time.Minute || c.RegistryHostnameRecheckGrace != 48*time.Hour {
		t.Fatalf("set = %v / %v", c.RegistryHostnameRecheckInterval, c.RegistryHostnameRecheckGrace)
	}
}

func TestLoad_PublishLimitsOverride(t *testing.T) {
	t.Setenv("KURRA_NPM_MAX_PUBLISH_BYTES", "1234")
	t.Setenv("KURRA_PYPI_MAX_UPLOAD_BYTES", "0")       // non-positive falls back
	t.Setenv("KURRA_CARGO_MAX_PUBLISH_BYTES", "10MiB") // unparseable falls back
	t.Setenv("KURRA_MAVEN_MAX_DEPLOY_BYTES", "5678")
	t.Setenv("KURRA_NUGET_MAX_PUSH_BYTES", "-1") // non-positive falls back
	t.Setenv("KURRA_GO_MAX_UPLOAD_BYTES", "9012")
	t.Setenv("KURRA_RUBYGEMS_MAX_PUSH_BYTES", "7890")
	t.Setenv("KURRA_TERRAFORM_MODULE_MAX_UPLOAD_BYTES", "3456")
	t.Setenv("KURRA_TERRAFORM_PROVIDER_MAX_UPLOAD_BYTES", "4567")
	t.Setenv("KURRA_COMPOSER_MAX_UPLOAD_BYTES", "2345")
	t.Setenv("KURRA_RPM_MAX_UPLOAD_BYTES", "3210")
	t.Setenv("KURRA_APT_MAX_UPLOAD_BYTES", "2109")
	t.Setenv("KURRA_APK_MAX_UPLOAD_BYTES", "1098")
	t.Setenv("KURRA_OCI_MAX_BLOB_BYTES", "6789")
	t.Setenv("KURRA_HELM_MAX_CHART_BYTES", "4321")

	got := Load().PublishLimits
	want := PublishLimits{Npm: 1234, PyPI: DefaultPyPIMaxUploadBytes, Cargo: DefaultCargoMaxPublishBytes, Maven: 5678, NuGet: DefaultNuGetMaxPushBytes, Go: 9012, RubyGems: 7890, TerraformModule: 3456, TerraformProvider: 4567, Composer: 2345, RPM: 3210, Apt: 2109, Apk: 1098, OCIBlob: 6789, HelmChart: 4321}
	if got != want {
		t.Fatalf("PublishLimits = %+v, want %+v", got, want)
	}
}

func TestValidate_DefaultConfigIsValid(t *testing.T) {
	if err := Load().Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestLoad_TrustedProxies(t *testing.T) {
	t.Setenv("KURRA_TRUSTED_PROXIES", "")
	if got := Load().TrustedProxies; len(got) != 0 {
		t.Fatalf("default TrustedProxies = %v, want none", got)
	}

	t.Setenv("KURRA_TRUSTED_PROXIES", " 10.0.0.0/8, 192.0.2.1 ,,fd00::/8 ")
	c := Load()
	if want := []string{"10.0.0.0/8", "192.0.2.1", "fd00::/8"}; !slices.Equal(c.TrustedProxies, want) {
		t.Fatalf("TrustedProxies = %v, want %v", c.TrustedProxies, want)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate on addresses and CIDRs: %v", err)
	}

	t.Setenv("KURRA_TRUSTED_PROXIES", "10.0.0.0/8,not-an-address")
	err := Load().Validate()
	if err == nil || !strings.Contains(err.Error(), "not-an-address") {
		t.Fatalf("Validate = %v, want the bad entry named", err)
	}
}

func TestLoad_DeliveryDefaults(t *testing.T) {
	for _, k := range []string{"KURRA_PRESIGN_TTL", "KURRA_REDIRECT_MIN_BYTES", "KURRA_ALLOW_HTTP_PUBLIC_ENDPOINT"} {
		t.Setenv(k, "")
	}
	c := Load()
	if c.PresignTTL != 15*time.Minute || c.RedirectMinBytes != 1<<20 || c.AllowHTTPPublicEndpoint {
		t.Fatalf("defaults = %v %d %v, want 15m, 1 MiB and https-only", c.PresignTTL, c.RedirectMinBytes, c.AllowHTTPPublicEndpoint)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate on the defaults: %v", err)
	}
}

func TestLoad_DeliveryOverrides(t *testing.T) {
	t.Setenv("KURRA_PRESIGN_TTL", "2h")
	t.Setenv("KURRA_REDIRECT_MIN_BYTES", "4096")
	t.Setenv("KURRA_ALLOW_HTTP_PUBLIC_ENDPOINT", "true")
	c := Load()
	if c.PresignTTL != 2*time.Hour || c.RedirectMinBytes != 4096 || !c.AllowHTTPPublicEndpoint {
		t.Fatalf("overrides = %v %d %v", c.PresignTTL, c.RedirectMinBytes, c.AllowHTTPPublicEndpoint)
	}

	t.Setenv("KURRA_REDIRECT_MIN_BYTES", "-5") // non-positive falls back
	if got := Load().RedirectMinBytes; got != 1<<20 {
		t.Fatalf("RedirectMinBytes = %d, want the 1 MiB default", got)
	}
}

func TestConfigValidate_PresignTTL(t *testing.T) {
	cases := []struct {
		name    string
		env     string // KURRA_PRESIGN_TTL as set; "" is unset
		wantErr bool
	}{
		{"unset uses the default", "", false},
		{"one second", "1s", false},
		{"the S3 maximum", "168h", false},
		{"over the S3 maximum", "169h", true},
		{"zero", "0s", true},
		{"negative", "-5m", true},
		{"unparseable", "soon", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KURRA_PRESIGN_TTL", tc.env)
			err := Load().Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
