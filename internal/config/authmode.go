package config

import (
	"fmt"
	"slices"
	"strings"
)

// validateAuthMode checks auth.mode against the login types this build
// registers and the settings that type needs. Which other login settings may
// be set beside it is the edition's to check (SaaS ignores the mode).
func validateAuthMode(c Config) []error {
	if !c.AuthModeSet {
		return nil
	}
	modes := AuthModes()
	if !slices.Contains(modes, c.AuthMode) {
		msg := fmt.Sprintf("KURRA_AUTH_MODE: %q is not one of %s", c.AuthMode, strings.Join(modes, ", "))
		if c.AuthMode == "oidc" || c.AuthMode == "saml" {
			msg += "; " + c.AuthMode + " sign-in needs the enterprise build"
		}
		return []error{fmt.Errorf("%s", msg)}
	}
	if c.AuthMode == AuthModeGitHub && (c.GitHubClientID == "" || c.GitHubClientSecret == "") {
		return []error{fmt.Errorf("KURRA_AUTH_MODE is github, which needs KURRA_GITHUB_CLIENT_ID and KURRA_GITHUB_CLIENT_SECRET")}
	}
	return nil
}
