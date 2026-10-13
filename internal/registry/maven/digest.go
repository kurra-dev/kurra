package maven

import (
	"context"
	"net/http"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
)

var _ registry.DigestLookupAdapter = (*Adapter)(nil)

// maxChecksumBytes bounds a downloaded checksum file; a SHA-512 in hex, with a
// file name after it, is well under this.
const maxChecksumBytes = 4 << 10

// LooksUpDigest implements registry.DigestLookupAdapter: the released files of
// a version, which are the ones a repository publishes checksums beside. The
// checksums and signatures themselves, maven-metadata.xml and snapshots (which
// change in place, so a checksum beside one is only as old as its last deploy)
// have none to look up.
func (a *Adapter) LooksUpDigest(art registry.Artifact) bool {
	_, ok := a.ReleaseVersion(art)
	return ok
}

// LookupDigests implements registry.DigestLookupAdapter with the <file>.sha256
// the repository publishes beside the file. Maven Central publishes it for
// recent releases only, and Nexus and Artifactory publish it for what they
// host; SHA-1 and MD5, which every repository publishes, are not strong enough
// to hold bytes to. Only one checksum is asked for, because each one is a
// request to the repository for every cold file and most releases on Central
// have neither, so a repository that publishes only a .sha512 is not covered.
// A file with no .sha256 has no digest. A checksum that cannot be read is an
// error, so a file is not stored unchecked because the repository was failing
// when it was asked for.
func (a *Adapter) LookupDigests(ctx context.Context, art registry.Artifact, cred *registry.Credential) (sha256Hex, sha512Hex string, err error) {
	sum, found, err := a.fetchChecksum(ctx, art, art.Path+".sha256", cred)
	if err != nil || !found || !validHex(sum, 64) {
		return "", "", err
	}
	return sum, "", nil
}

// fetchChecksum reads the hex digest at path: the first word of the file, as
// repositories write the hash alone or followed by the file's name. found is
// false when the repository has none.
func (a *Adapter) fetchChecksum(ctx context.Context, art registry.Artifact, path string, cred *registry.Credential) (sum string, found bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.upstreamURL(path), nil)
	if err != nil {
		return "", false, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}
	resp, err := a.clientFor(cred).Do(req)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusGone:
		return "", false, nil
	default:
		return "", false, registry.NewErrUpstreamStatus(art, resp)
	}
	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, maxChecksumBytes)
	if err != nil {
		return "", false, err
	}
	words := strings.Fields(string(body))
	if len(words) == 0 {
		return "", true, nil
	}
	return strings.ToLower(words[0]), true, nil
}

func validHex(s string, length int) bool {
	if len(s) != length {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
