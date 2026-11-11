package app

import (
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/config"
)

func TestCheckAuthMode(t *testing.T) {
	github := config.Config{GitHubClientID: "id", GitHubClientSecret: "s", AuthMode: config.AuthModeGitHub}
	if err := checkAuthMode(github, true); err != nil {
		t.Errorf("github mode with GitHub configured: %v", err)
	}
	both := config.Config{GitHubClientID: "id", AuthMode: "oidc", AuthModeSet: true}
	if err := checkAuthMode(both, true); err == nil || !strings.Contains(err.Error(), "one login type") {
		t.Errorf("GitHub configured beside oidc: %v, want refused", err)
	}
	if err := checkAuthMode(both, false); err != nil {
		t.Errorf("SaaS ignores auth.mode: %v", err)
	}
	if err := checkAuthMode(config.Config{}, true); err != nil {
		t.Errorf("no login configured: %v", err)
	}
}
