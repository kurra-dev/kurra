package config

import (
	"slices"
	"strings"
	"testing"
)

func withAuthModes(t *testing.T, modes ...string) {
	t.Helper()
	registryMu.Lock()
	saved := slices.Clone(authModes)
	registryMu.Unlock()
	RegisterAuthModes(modes...)
	t.Cleanup(func() {
		registryMu.Lock()
		authModes = saved
		registryMu.Unlock()
	})
}

func TestAuthMode_DerivedFromGitHub(t *testing.T) {
	t.Setenv(FileEnv, "")
	t.Setenv("KURRA_GITHUB_CLIENT_ID", "id")
	t.Setenv("KURRA_GITHUB_CLIENT_SECRET", "secret")
	cfg := Load()
	if cfg.AuthMode != AuthModeGitHub || cfg.AuthModeSet {
		t.Fatalf("AuthMode, AuthModeSet = %q, %v; want github derived", cfg.AuthMode, cfg.AuthModeSet)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestAuthMode_UnsetWithoutGitHubIsEmpty(t *testing.T) {
	t.Setenv(FileEnv, "")
	if cfg := Load(); cfg.AuthMode != "" || cfg.AuthModeSet {
		t.Fatalf("AuthMode, AuthModeSet = %q, %v", cfg.AuthMode, cfg.AuthModeSet)
	}
}

func TestAuthMode_Validate(t *testing.T) {
	cases := map[string]struct {
		env  map[string]string
		want string
	}{
		"sso without the enterprise build": {map[string]string{"KURRA_AUTH_MODE": "oidc"}, "oidc sign-in needs the enterprise build"},
		"unknown mode":                     {map[string]string{"KURRA_AUTH_MODE": "ldap"}, `"ldap" is not one of github`},
		"github without credentials":       {map[string]string{"KURRA_AUTH_MODE": "github"}, "needs KURRA_GITHUB_CLIENT_ID"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv(FileEnv, "")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			err := Load().Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestAuthMode_RegisteredModeFromFile(t *testing.T) {
	withAuthModes(t, "oidc", "saml")
	cfg := loadWith(t, writeConfig(t, "auth:\n  mode: saml\n"))
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
	if cfg.AuthMode != "saml" || !cfg.AuthModeSet {
		t.Fatalf("AuthMode, AuthModeSet = %q, %v", cfg.AuthMode, cfg.AuthModeSet)
	}
}
