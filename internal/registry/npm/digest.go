package npm

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/registry"
)

// DigestMetadata implements registry.DigestAdapter: a tarball's digest is in
// its package's packument.
func (a *Adapter) DigestMetadata(art registry.Artifact) (registry.Artifact, bool) {
	if _, ok := fileversion.NPM(art.Name, art.Path); !ok {
		return registry.Artifact{}, false
	}
	meta := art
	meta.Path, meta.Version = "", ""
	meta.ExpectedSHA256, meta.ExpectedSHA512 = "", ""
	return meta, true
}

var _ registry.ClientVerifier = (*Adapter)(nil)

// ClientVerifies implements registry.ClientVerifier: npm checks a tarball
// against the dist.integrity of the packument it resolved it from, the digest
// the fill looked up.
func (a *Adapter) ClientVerifies(art registry.Artifact) bool {
	_, tarball := fileversion.NPM(art.Name, art.Path)
	return tarball && (art.ExpectedSHA256 != "" || art.ExpectedSHA512 != "")
}

// ExpectedDigests implements registry.DigestAdapter from the packument's
// dist.integrity for the tarball's version: a Subresource Integrity string
// of one or more space-separated "<algorithm>-<base64>" tokens. Only sha256
// and sha512 are returned; the legacy sha1 shasum is not strong enough to
// hold bytes to.
func (a *Adapter) ExpectedDigests(art registry.Artifact, body []byte) (sha256Hex, sha512Hex string) {
	version, ok := fileversion.NPM(art.Name, art.Path)
	if !ok {
		return "", ""
	}
	var doc struct {
		Versions map[string]struct {
			Dist struct {
				Integrity string `json:"integrity"`
			} `json:"dist"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return "", ""
	}
	for _, token := range strings.Fields(doc.Versions[version].Dist.Integrity) {
		algorithm, encoded, found := strings.Cut(token, "-")
		if !found {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(strings.SplitN(encoded, "?", 2)[0])
		if err != nil {
			continue
		}
		switch {
		case algorithm == "sha512" && len(raw) == 64 && sha512Hex == "":
			sha512Hex = hex.EncodeToString(raw)
		case algorithm == "sha256" && len(raw) == 32 && sha256Hex == "":
			sha256Hex = hex.EncodeToString(raw)
		}
	}
	return sha256Hex, sha512Hex
}

var _ registry.DigestAdapter = (*Adapter)(nil)
