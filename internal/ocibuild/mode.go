package ocibuild

import (
	"github.com/kurra-dev/kurra/internal/ocimirror"
	"github.com/kurra-dev/kurra/internal/registries"
)

// Mode is how a mirror reads build provenance, its build_info setting with
// auto resolved.
type Mode string

const (
	// ModeFetch reads it from the cache, or from the upstream on a miss.
	ModeFetch Mode = "fetch"
	// ModeCache reads it only from the cache, where a client that pulled the
	// attestation manifest left it.
	ModeCache Mode = "cache"
	// ModeOff never reads it; annotations are still recorded.
	ModeOff Mode = "off"
)

// ModeOf resolves the mirror's build_info setting. auto reads only from the
// cache for a Docker Hub mirror without a credential, whose manifest pulls
// count against the limit every anonymous caller of the address shares, and
// fetches for any other mirror.
func ModeOf(m ocimirror.Mirror) Mode {
	switch m.BuildInfo {
	case registries.BuildInfoFetch:
		return ModeFetch
	case registries.BuildInfoCache:
		return ModeCache
	case registries.BuildInfoOff:
		return ModeOff
	}
	if m.CredentialID == "" && registries.IsDockerHubHost(m.Host) {
		return ModeCache
	}
	return ModeFetch
}
