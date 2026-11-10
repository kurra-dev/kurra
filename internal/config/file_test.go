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
telemetry: disabled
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
	if cfg.TelemetryEnabled {
		t.Error("TelemetryEnabled = true, want false")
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

func TestRegisterSettings_RejectsCollisions(t *testing.T) {
	for name, s := range map[string]Setting{
		"env taken":      {"KURRA_ADDR", "other.addr"},
		"path taken":     {"KURRA_OTHER_ADDR", "server.addr"},
		"under a value":  {"KURRA_OTHER_X", "telemetry.x"},
		"over a section": {"KURRA_OTHER_Y", "server"},
		"no prefix":      {"OTHER", "other.path"},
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
