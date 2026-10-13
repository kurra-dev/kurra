package rpm

import (
	"context"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
)

var _ registry.DigestLookupAdapter = (*Adapter)(nil)

// LooksUpDigest implements registry.DigestLookupAdapter: an .rpm file, which
// the repository's primary metadata lists with a checksum, as it lists it with
// a time (see ReleaseVersion).
func (a *Adapter) LooksUpDigest(art registry.Artifact) bool {
	return strings.HasSuffix(art.Path, ".rpm") && ValidPath(art.Path)
}

// LookupDigests implements registry.DigestLookupAdapter with the checksum the
// repository's primary metadata lists for the package file. repomd.xml lists
// the checksum of the primary file, so the package is held to a chain the
// repository states; the signature on repomd.xml is not judged here (that is
// the package's own signature, checked after the fetch with the mirror's
// keys), so this holds the file to what the repository's metadata says whether
// or not keys are registered.
//
// SHA-256 and SHA-512 are held; a package listed with SHA-1 or MD5, a package
// the primary metadata does not list, or primary metadata that is not the file
// repomd.xml lists (a repository caught mid-sync) has no digest, and is served
// as before. Metadata that could not be read is an error, so a package is not
// stored unchecked because the repository was failing when it was asked for.
func (a *Adapter) LookupDigests(ctx context.Context, art registry.Artifact, cred *registry.Credential) (sha256Hex, sha512Hex string, err error) {
	idx, err := a.primaryRecords(ctx, cred, art.Path)
	if err != nil {
		return "", "", err
	}
	if !idx.matchesList {
		return "", "", nil
	}
	sha256Hex, sha512Hex = idx.packages[art.Path].sum.hexes()
	return sha256Hex, sha512Hex, nil
}
