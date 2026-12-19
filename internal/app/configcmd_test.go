package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/config"
)

func runConfig(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	t.Setenv(config.FileEnv, "")
	var out, errOut bytes.Buffer
	code = runConfigCommand(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func configFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kurra.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestConfigCommand_Check(t *testing.T) {
	good := configFile(t, "version: 1\nserver:\n  addr: \":9000\"\n")
	if code, out, errOut := runConfig(t, "check", good); code != 0 || !strings.Contains(out, "ok: "+good) {
		t.Errorf("check good file = %d, %q, %q", code, out, errOut)
	}
	typo := configFile(t, "server:\n  adress: x\n")
	if code, _, errOut := runConfig(t, "check", typo); code != 1 || !strings.Contains(errOut, "server.adress is not a setting") {
		t.Errorf("check typo = %d, %q", code, errOut)
	}
	bad := configFile(t, "advisories:\n  cache_ttl: soon\n")
	if code, _, errOut := runConfig(t, "check", bad); code != 1 || !strings.Contains(errOut, `"soon" is not a duration`) {
		t.Errorf("check bad value = %d, %q", code, errOut)
	}
	join := configFile(t, "auth:\n  github:\n    join:\n      orgs: [\"not a valid org!\"]\n")
	if code, _, errOut := runConfig(t, "check", join); code != 1 || !strings.Contains(errOut, "invalid configuration") {
		t.Errorf("check join policy = %d, %q", code, errOut)
	}
	dsn := configFile(t, "database:\n  url: \"postgres://kurra:s3cr3tPW%zz@db/kurra\"\n")
	if code, out, errOut := runConfig(t, "check", dsn); code != 1 || !strings.Contains(errOut, "KURRA_DATABASE_URL") || strings.Contains(out+errOut, "s3cr3tPW") {
		t.Errorf("check database url = %d, %q, %q", code, out, errOut)
	}
}

func TestConfigCommand_Print(t *testing.T) {
	path := configFile(t, "server:\n  addr: \":9000\"\nauth:\n  github:\n    client_secret: hunter2\n")
	t.Setenv("KURRA_ENV", "staging")
	code, out, errOut := runConfig(t, "print", path)
	if code != 0 {
		t.Fatalf("print = %d, %q", code, errOut)
	}
	for _, want := range []*struct{ path, source, value string }{
		{"server.addr", "file", ":9000"},
		{"server.environment", "env", "staging"},
		{"database.max_open_conns", "default", "64"},
		{"auth.github.client_secret", "file", "(set, hidden)"},
	} {
		if !hasRow(out, want.path, want.source, want.value) {
			t.Errorf("print has no row %s %s %s:\n%s", want.path, want.source, want.value, out)
		}
	}
	if strings.Contains(out, "hunter2") {
		t.Error("print shows a secret")
	}
}

func hasRow(out, path, source, value string) bool {
	for line := range strings.SplitSeq(out, "\n") {
		f := strings.Fields(line)
		if len(f) >= 4 && f[0] == path && f[2] == source && strings.Join(f[3:], " ") == value {
			return true
		}
	}
	return false
}

func TestConfigCommand_Example(t *testing.T) {
	code, out, _ := runConfig(t, "example")
	if code != 0 || !strings.HasPrefix(strings.SplitN(out, "\nversion: 1\n", 2)[0], "# Every setting") || !strings.Contains(out, "addr: # KURRA_ADDR") {
		t.Fatalf("example = %d, %q", code, out[:min(len(out), 300)])
	}
}

func TestConfigCommand_Usage(t *testing.T) {
	if code, _, errOut := runConfig(t); code != 2 || !strings.Contains(errOut, "usage: kurra config") {
		t.Errorf("no command = %d, %q", code, errOut)
	}
	if code, _, _ := runConfig(t, "frobnicate"); code != 2 {
		t.Errorf("unknown command = %d", code)
	}
}
