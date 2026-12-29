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

func TestSecureConsoleOrigin(t *testing.T) {
	for url, want := range map[string]bool{
		"https://kurra.example.com":   true,
		"HTTPS://kurra.example.com":   true,
		"http://localhost:8080":       true,
		"http://LOCALHOST:8080":       true,
		"http://127.0.0.1:8080":       true,
		"http://[::1]:8080":           true,
		"http://203.0.113.7:8080":     false,
		"http://kurra.internal:8080":  false,
		"http://localhost.evil.test/": false,
		"":                            false,
		"://bad":                      false,
	} {
		if got := secureConsoleOrigin(url); got != want {
			t.Errorf("secureConsoleOrigin(%q) = %v, want %v", url, got, want)
		}
	}
}
