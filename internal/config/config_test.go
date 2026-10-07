package config

import (
	"slices"
	"strings"
	"testing"
	"time"
)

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

func TestLoad_OSVProactiveEcosystems(t *testing.T) {
	for _, tt := range []struct {
		raw  string
		want []string
	}{
		{"", nil},
		{" , ", nil},
		{"npm", []string{"npm"}},
		{"pypi, PyPI ,npm,cargo,,Go", []string{"Go", "PyPI", "crates.io", "npm"}},
		{"crates.io,MAVEN,nuget", []string{"Maven", "NuGet", "crates.io"}},
	} {
		t.Setenv("KURRA_OSV_PROACTIVE_ECOSYSTEMS", tt.raw)
		cfg := Load()
		if err := cfg.Validate(); err != nil {
			t.Fatalf("%q: Validate() = %v", tt.raw, err)
		}
		if !slices.Equal(cfg.OSVProactiveEcosystems, tt.want) {
			t.Errorf("%q: OSVProactiveEcosystems = %v, want %v", tt.raw, cfg.OSVProactiveEcosystems, tt.want)
		}
	}
}

// An unsupported ecosystem fails validation, naming the bad entries and the
// supported set, and never yields a partial list.
func TestLoad_OSVProactiveEcosystemsRejectsUnknown(t *testing.T) {
	t.Setenv("KURRA_OSV_PROACTIVE_ECOSYSTEMS", "npm,Alpine,docker")
	cfg := Load()
	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want an error for unsupported ecosystems")
	}
	for _, want := range []string{"KURRA_OSV_PROACTIVE_ECOSYSTEMS", `"Alpine"`, `"docker"`, "PyPI"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
	if cfg.OSVProactiveEcosystems != nil {
		t.Errorf("OSVProactiveEcosystems = %v, want none on a rejected value", cfg.OSVProactiveEcosystems)
	}
}

func TestValidate_DefaultConfigIsValid(t *testing.T) {
	t.Setenv("KURRA_OSV_PROACTIVE_ECOSYSTEMS", "")
	if err := Load().Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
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
