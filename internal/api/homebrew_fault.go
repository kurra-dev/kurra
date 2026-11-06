//go:build homebrewfault

package api

import (
	"net/url"
	"os"

	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
)

// A test build reaches ghcr.io through a fault-injecting proxy named by
// KURRA_TEST_HOMEBREW_UPSTREAM (http://host:port), so a functional run can
// make the upstream fail while a homebrew registry's stored upstream stays
// https://ghcr.io. The token exchange still goes to the realm ghcr.io names.
// Release builds never carry the homebrewfault tag.
func init() {
	raw := os.Getenv("KURRA_TEST_HOMEBREW_UPSTREAM")
	if raw == "" {
		return
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		panic("KURRA_TEST_HOMEBREW_UPSTREAM is not an http(s) URL: " + raw)
	}
	direct := homebrewUpstream
	homebrewUpstream = func(deps Deps) *ociregistry.Adapter {
		a := direct(deps)
		a.Upstream, a.Scheme = u.Host, u.Scheme
		return a
	}
}
