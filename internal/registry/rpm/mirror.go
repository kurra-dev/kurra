package rpm

import (
	"regexp"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// hashedRepodata matches a repodata/ file named by the sha256 of its own
// bytes, which is what createrepo's default (unique metadata file names)
// produces. Only such a file is immutable and verifiable.
var hashedRepodata = regexp.MustCompile(`^repodata/([0-9a-f]{64})-[A-Za-z0-9._+-]+$`)

// ChecksumName returns the sha256 a repodata/ path names itself by, and
// whether it does.
func ChecksumName(path string) (string, bool) {
	m := hashedRepodata.FindStringSubmatch(path)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// MirrorArtifact is the artifact a mirror fetches through: scoped to the
// registry for the cache key, stored under the registry's prefix and carrying
// the registry's own upstream credential.
func MirrorArtifact(reg registries.Registry, name, version, path string) registry.Artifact {
	art := registry.Artifact{
		Ecosystem:            "rpm",
		Name:                 name,
		Version:              version,
		Path:                 path,
		RegistryID:           reg.ID,
		UpstreamCredentialID: reg.UpstreamCredentialID,
		Release:              registries.OSVRelease(reg.Settings),
	}
	art.StorageKey = registries.MirrorPrefix(reg) + art.CacheKey()
	return art
}
