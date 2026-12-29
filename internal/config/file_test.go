package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kurra.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func loadWith(t *testing.T, files ...string) Config {
	t.Helper()
	t.Setenv(FileEnv, strings.Join(files, ","))
	return Load()
}

func TestConfigFile_SetsSettings(t *testing.T) {
	path := writeConfig(t, `
server:
  addr: ":9999"
  base_url: https://kurra.example.com
  trusted_proxies: [10.0.0.0/8, 192.168.0.0/16]
  shutdown:
    drain_timeout: 2m
database:
  max_open_conns: 12
auth:
  github:
    allow_signup: true
    join:
      orgs: [acme]
upstream:
  fair_queuing: false
  host_limits:
    ghcr.io: {max_inflight: 16, rps: 50, burst: 100}
publish_limits:
  npm: 1048576
telemetry: enabled
`)
	cfg := loadWith(t, path)
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if cfg.Addr != ":9999" || cfg.BaseURL != "https://kurra.example.com" {
		t.Errorf("Addr, BaseURL = %q, %q", cfg.Addr, cfg.BaseURL)
	}
	if got := strings.Join(cfg.TrustedProxies, " "); got != "10.0.0.0/8 192.168.0.0/16" {
		t.Errorf("TrustedProxies = %q", got)
	}
	if cfg.ShutdownDrainTimeout != 2*time.Minute {
		t.Errorf("ShutdownDrainTimeout = %v", cfg.ShutdownDrainTimeout)
	}
	if cfg.DBMaxOpenConns != 12 {
		t.Errorf("DBMaxOpenConns = %d", cfg.DBMaxOpenConns)
	}
	if !cfg.GitHubAllowSignup || len(cfg.GitHubJoinOrgs) != 1 || cfg.GitHubJoinOrgs[0] != "acme" {
		t.Errorf("GitHub = %v %v", cfg.GitHubAllowSignup, cfg.GitHubJoinOrgs)
	}
	if cfg.UpstreamFairQueuing {
		t.Error("UpstreamFairQueuing = true, want false")
	}
	if l := cfg.UpstreamHostLimits["ghcr.io"]; l.MaxInflight != 16 || l.RPS != 50 || l.Burst != 100 {
		t.Errorf("UpstreamHostLimits = %+v", cfg.UpstreamHostLimits)
	}
	if cfg.PublishLimits.Npm != 1<<20 {
		t.Errorf("PublishLimits.Npm = %d", cfg.PublishLimits.Npm)
	}
	if !cfg.TelemetryEnabled {
		t.Error("TelemetryEnabled = false, want true")
	}
}

func TestConfigFile_Precedence(t *testing.T) {
	path := writeConfig(t, "server:\n  addr: \":7000\"\n  environment: staging\n")
	t.Setenv("KURRA_ADDR", ":8000")
	t.Setenv("KURRA_ENV", "")
	cfg := loadWith(t, path)
	if cfg.Addr != ":8000" {
		t.Errorf("Addr = %q, want the variable's :8000", cfg.Addr)
	}
	if cfg.Environment != "staging" {
		t.Errorf("Environment = %q, want the file's value under an empty variable", cfg.Environment)
	}
	if cfg.DatabaseURL == "" {
		t.Error("DatabaseURL lost its default")
	}
	if v, ok := Lookup("KURRA_ENV"); !ok || v != "staging" {
		t.Errorf("Lookup(KURRA_ENV) = %q, %v", v, ok)
	}
	if _, ok := Lookup("KURRA_BASE_URL"); ok {
		t.Error("Lookup(KURRA_BASE_URL) found a value nothing set")
	}
	if got := strings.Join(cfg.ShadowedFileSettings(), ";"); got != "KURRA_ADDR (server.addr)" {
		t.Errorf("ShadowedFileSettings() = %q", got)
	}
}

func TestConfigFile_MergeInOrder(t *testing.T) {
	base := writeConfig(t, "server:\n  addr: \":7000\"\n  base_url: https://a.example\ndatabase:\n  url: postgres://from-base\n")
	override := writeConfig(t, "server:\n  addr: \":7001\"\n  base_url: null\n")
	cfg := loadWith(t, base, override)
	if cfg.Addr != ":7001" {
		t.Errorf("Addr = %q, want the later file's", cfg.Addr)
	}
	if cfg.BaseURL != "" {
		t.Errorf("BaseURL = %q, want null in the later file to unset it", cfg.BaseURL)
	}
	if cfg.DatabaseURL != "postgres://from-base" {
		t.Errorf("DatabaseURL = %q, want the earlier file's", cfg.DatabaseURL)
	}
}

func TestConfigFile_Errors(t *testing.T) {
	cases := map[string]struct {
		content string
		want    string
	}{
		"unknown key":           {"server:\n  adr: x\n", "server.adr is not a setting"},
		"unknown section":       {"databse:\n  url: x\n", "databse is not a setting"},
		"removed setting":       {"upstream:\n  queue_per_slot: 2\n", "upstream.queue_per_slot is not a setting"},
		"scalar for section":    {"server: x\n", "server holds settings, so it must be a mapping"},
		"list for scalar":       {"server:\n  addr: [a, b]\n", "server.addr takes a single value, not a list"},
		"mapping for scalar":    {"database:\n  url: {a: b}\n", "database.url takes a single value, not a mapping"},
		"comma in list item":    {"server:\n  trusted_proxies: [\"a,b\"]\n", "cannot contain a comma"},
		"top level not a map":   {"- a\n", "the top level must be a mapping"},
		"invalid yaml":          {"server: [\n", "config file"},
		"invalid value":         {"database:\n  max_open_conns: lots\n", "KURRA_DB_MAX_OPEN_CONNS is database.max_open_conns in the config file"},
		"nested list in a list": {"server:\n  trusted_proxies: [[a]]\n", "must be a list of plain values"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := loadWith(t, writeConfig(t, tc.content))
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() = %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

// A helper command built without some settings (the OSS migrate in an
// enterprise image) reads the server's file: it skips keys it does not
// know, while the server's Validate refuses them.
func TestConfigFile_UnknownKeyOnlyFailsValidate(t *testing.T) {
	cfg := loadWith(t, writeConfig(t, "database:\n  url: postgres://from-file\nvalkey:\n  addr: valkey:6379\n"))
	if err := cfg.FileError(); err != nil {
		t.Errorf("FileError() = %v, want nil for a key this binary does not know", err)
	}
	if cfg.DatabaseURL != "postgres://from-file" {
		t.Errorf("DatabaseURL = %q, want the file's", cfg.DatabaseURL)
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "valkey is not a setting") {
		t.Errorf("Validate() = %v, want the unknown key refused", err)
	}
	broken := loadWith(t, writeConfig(t, "server:\n  addr: [a, b]\n"))
	if broken.FileError() == nil {
		t.Error("FileError() = nil for a list where a single value belongs")
	}
}

func TestConfigFile_MissingFile(t *testing.T) {
	cfg := loadWith(t, filepath.Join(t.TempDir(), "absent.yaml"))
	if cfg.FileError() == nil || cfg.Validate() == nil {
		t.Fatalf("FileError, Validate = %v, %v; want both to report the missing file", cfg.FileError(), cfg.Validate())
	}
}

func TestConfigFile_EmptyAndUnset(t *testing.T) {
	for _, content := range []string{"", "# only a comment\n", "~\n", "server:\n"} {
		cfg := loadWith(t, writeConfig(t, content))
		if err := cfg.Validate(); err != nil {
			t.Errorf("%q: Validate() = %v", content, err)
		}
	}
	t.Setenv(FileEnv, "")
	if err := Load().Validate(); err != nil {
		t.Errorf("no file: Validate() = %v", err)
	}
}

func TestConfigFile_InvalidValues(t *testing.T) {
	cases := map[string]struct {
		content, want string
	}{
		"duration":           {"advisories:\n  cache_ttl: 6 hours\n", `KURRA_ADVISORY_CACHE_TTL: "6 hours" is not a duration`},
		"float":              {"upstream:\n  rate_limit: 2OO\n", `KURRA_UPSTREAM_RATE_LIMIT: "2OO" is not a number`},
		"int":                {"upstream:\n  rate_burst: lots\n", `KURRA_UPSTREAM_RATE_BURST: "lots" is not a whole number`},
		"bytes not positive": {"publish_limits:\n  npm: 0\n", `KURRA_NPM_MAX_PUBLISH_BYTES: "0" is not a positive number of bytes`},
		"bool":               {"security:\n  allow_private_upstreams: yes\n", `KURRA_ALLOW_PRIVATE_UPSTREAMS: "yes" is not true or false`},
		"choice":             {"telemetry: off\n", `KURRA_TELEMETRY: "off" is not one of enabled, disabled`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := loadWith(t, writeConfig(t, tc.content))
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "in the config file") {
				t.Fatalf("Validate() = %v, want an error containing %q naming the file key", err, tc.want)
			}
		})
	}
}

func TestEnv_InvalidValueWarns(t *testing.T) {
	t.Setenv(FileEnv, "")
	t.Setenv("KURRA_ADVISORY_CACHE_TTL", "6 hours")
	t.Setenv("KURRA_TELEMETRY", "false")
	cfg := Load()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want an environment variable's bad value to stay a warning", err)
	}
	if cfg.AdvisoryCacheTTL != 6*time.Hour || cfg.TelemetryEnabled {
		t.Errorf("AdvisoryCacheTTL, TelemetryEnabled = %v, %v; want the defaults", cfg.AdvisoryCacheTTL, cfg.TelemetryEnabled)
	}
	got := strings.Join(cfg.Warnings(), "\n")
	for _, want := range []string{`KURRA_ADVISORY_CACHE_TTL: "6 hours"`, `KURRA_TELEMETRY: "false"`} {
		if !strings.Contains(got, want) {
			t.Errorf("Warnings() = %q, want %q", got, want)
		}
	}
}

func TestConfigFile_CheckedValueReportedOnce(t *testing.T) {
	cfg := loadWith(t, writeConfig(t, "database:\n  max_open_conns: lots\n"))
	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil")
	}
	if strings.Count(err.Error(), "\n") != 0 || strings.Contains(err.Error(), `"lots" is not`) {
		t.Errorf("Validate() = %q, want only the setting's own message", err)
	}
}

func TestConfigFile_Version(t *testing.T) {
	for _, ok := range []string{"version: 1\n", "version: \"1\"\n", "version: null\n", "server:\n  addr: \":1\"\n"} {
		if err := loadWith(t, writeConfig(t, ok)).Validate(); err != nil {
			t.Errorf("%q: Validate() = %v", ok, err)
		}
	}
	for _, bad := range []string{"version: 2\n", "version: v1\n", "version: [1]\n"} {
		err := loadWith(t, writeConfig(t, bad)).Validate()
		if err == nil || !strings.Contains(err.Error(), "this kurra reads version 1") {
			t.Errorf("%q: Validate() = %v, want an unsupported version error", bad, err)
		}
	}
}

func TestConfigFile_RetiredKeyWarns(t *testing.T) {
	retiredPaths["upstream.old_knob"] = "use upstream.rate_limit"
	defer delete(retiredPaths, "upstream.old_knob")
	cfg := loadWith(t, writeConfig(t, "upstream:\n  old_knob: 3\n  rate_limit: 5\n"))
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want a retired key to be a warning", err)
	}
	if cfg.UpstreamRateLimit != 5 {
		t.Errorf("UpstreamRateLimit = %v, want the file's 5", cfg.UpstreamRateLimit)
	}
	got := strings.Join(cfg.Warnings(), "\n")
	if !strings.Contains(got, "upstream.old_knob is no longer read and is ignored: use upstream.rate_limit") {
		t.Errorf("Warnings() = %q", got)
	}
}

func TestDefaults_Recorded(t *testing.T) {
	t.Setenv(FileEnv, "")
	Load()
	for key, want := range map[string]string{
		"KURRA_DB_MAX_OPEN_CONNS":           "64",
		"KURRA_SESSION_MAX_LIFETIME":        "720h",
		"KURRA_DB_CONN_MAX_IDLE_TIME":       "5m",
		"KURRA_OSV_SYNC_ENABLED":            "true",
		"KURRA_TELEMETRY":                   "disabled",
		"KURRA_SPOOL_DIR":                   "the system temp directory",
		"KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL": "derived from the memory limit",
	} {
		if got, ok := Default(key); !ok || got != want {
			t.Errorf("Default(%s) = %q, %v; want %q", key, got, ok, want)
		}
	}
	for _, s := range coreSettings {
		if _, ok := Default(s.Env); !ok && !s.JSON {
			t.Errorf("%s records no default; give it a DefaultDoc", s.Env)
		}
	}
}

func TestFormatDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0s", 50 * time.Millisecond: "50ms", 90 * time.Second: "1m30s", 5 * time.Minute: "5m",
		time.Hour: "1h", 90 * time.Minute: "1h30m", 720 * time.Hour: "720h", 25 * time.Second: "25s",
	} {
		if got := formatDuration(d); got != want {
			t.Errorf("formatDuration(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestRegisterSettings_RejectsCollisions(t *testing.T) {
	for name, s := range map[string]Setting{
		"env taken":      {Env: "KURRA_ADDR", Path: "other.addr", Description: "x"},
		"path taken":     {Env: "KURRA_OTHER_ADDR", Path: "server.addr", Description: "x"},
		"under a value":  {Env: "KURRA_OTHER_X", Path: "telemetry.x", Description: "x"},
		"over a section": {Env: "KURRA_OTHER_Y", Path: "server", Description: "x"},
		"no prefix":      {Env: "OTHER", Path: "other.path", Description: "x"},
		"no description": {Env: "KURRA_OTHER_Z", Path: "other.z"},
		"version":        {Env: "KURRA_OTHER_V", Path: "version", Description: "x"},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("RegisterSettings(%+v) did not panic", s)
				}
			}()
			RegisterSettings(s)
		})
	}
}

var settingLiteral = regexp.MustCompile(`"(KURRA_[A-Z0-9_]+)"`)

// notSettings are KURRA_ names in the server's sources that are not settings
// a config file can hold.
var notSettings = map[string]string{
	FileEnv:                                  "names the config files",
	"KURRA_DEV_QUOTA_WINDOW":                 "dev-build switch",
	"KURRA_TEST_DATABASE_URL":                "test switch",
	"KURRA_TEST_HOMEBREW_UPSTREAM":           "test-build switch",
	"KURRA_LICENSE_TELEMETRY":                "retired, fails startup when set",
	"KURRA_LICENSE_TELEMETRY_ENDPOINT":       "retired, fails startup when set",
	"KURRA_UPSTREAM_MAX_INFLIGHT_PER_TENANT": "removed, warned about when set",
	"KURRA_UPSTREAM_QUEUE_PER_SLOT":          "removed, warned about when set",
	"KURRA_UPSTREAM_RATE":                    "prefix in a validation message",
	"KURRA_UPSTREAM_METADATA_RATE":           "prefix in a validation message",
}

// TestSettings_CoverEveryName fails when server code reads a KURRA_ name
// that is neither registered nor listed in notSettings.
func TestSettings_CoverEveryName(t *testing.T) {
	for _, dir := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, m := range settingLiteral.FindAllStringSubmatch(string(src), -1) {
				if _, ok := pathOf(m[1]); ok {
					continue
				}
				if _, ok := notSettings[m[1]]; !ok {
					t.Errorf("%s: %s is not a registered setting; add it to coreSettings or notSettings", path, m[1])
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestSettings_EveryCoreSettingIsRead fails on a registered setting Load no
// longer reads.
func TestSettings_EveryCoreSettingIsRead(t *testing.T) {
	src, err := os.ReadFile("config.go")
	if err != nil {
		t.Fatal(err)
	}
	read := map[string]bool{}
	for _, m := range settingLiteral.FindAllStringSubmatch(string(src), -1) {
		read[m[1]] = true
	}
	for _, s := range coreSettings {
		if !read[s.Env] {
			t.Errorf("%s (%s) is registered but config.go never reads it", s.Env, s.Path)
		}
	}
}

func TestConfigFiles_AndNoConfigFileHint(t *testing.T) {
	t.Setenv("KURRA_DATABASE_URL", "")
	none := loadWith(t)
	if len(none.ConfigFiles()) != 0 || !strings.Contains(none.NoConfigFileHint(), FileEnv) {
		t.Errorf("no file: files %v, hint %q", none.ConfigFiles(), none.NoConfigFileHint())
	}

	path := writeConfig(t, "version: 1\n")
	withFile := loadWith(t, path)
	if got := withFile.ConfigFiles(); len(got) != 1 || got[0] != path || withFile.NoConfigFileHint() != "" {
		t.Errorf("one file: files %v, hint %q", got, withFile.NoConfigFileHint())
	}

	t.Setenv("KURRA_DATABASE_URL", "postgres://db.example/kurra")
	if hint := loadWith(t).NoConfigFileHint(); hint != "" {
		t.Errorf("database URL in the environment: hint %q, want none", hint)
	}
}
