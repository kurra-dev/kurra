package pypi

import (
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/pypiindex"
	"github.com/kurra-dev/kurra/internal/registry"
)

// DigestMetadata implements registry.DigestAdapter: a file's digest is in its
// project's simple index, the page the client resolved the file from.
func (a *Adapter) DigestMetadata(art registry.Artifact) (registry.Artifact, bool) {
	if _, _, _, ok := splitFilePath(art.Path); !ok {
		return registry.Artifact{}, false
	}
	meta := art
	meta.Path, meta.Version, meta.Platform, meta.StorageKey = "", "", "", ""
	meta.ExpectedSHA256, meta.ExpectedSHA512 = "", ""
	return meta, true
}

// ExpectedDigests implements registry.DigestAdapter from the index entry
// whose URL is art's file: its hashes, or for a PEP 658 ".metadata" file the
// hashes the entry states for its core metadata. Only sha256 and sha512 are
// returned. A file the index does not list, or lists without a hash, has
// none.
func (a *Adapter) ExpectedDigests(art registry.Artifact, body []byte) (sha256Hex, sha512Hex string) {
	scheme, host, rest, ok := splitFilePath(art.Path)
	if !ok {
		return "", ""
	}
	page, err := url.Parse(a.IndexURL(art.Name))
	if err != nil {
		return "", ""
	}
	doc, err := pypiindex.Parse("", body, page, art.Name)
	if err != nil {
		return "", ""
	}
	wantPath := "/" + rest
	for _, f := range pypiindex.Files(doc) {
		raw, _ := f["url"].(string)
		abs, err := page.Parse(raw)
		if err != nil || !strings.EqualFold(abs.Scheme, scheme) || !strings.EqualFold(abs.Host, host) {
			continue
		}
		var hashes any
		if abs.Path == wantPath {
			hashes = f["hashes"]
		} else if abs.Path+".metadata" == wantPath {
			if hashes = f["core-metadata"]; hashes == nil {
				hashes = f["dist-info-metadata"]
			}
		}
		if h, ok := hashes.(map[string]any); ok {
			sha256Hex, _ = h["sha256"].(string)
			sha512Hex, _ = h["sha512"].(string)
			return strings.ToLower(sha256Hex), strings.ToLower(sha512Hex)
		}
	}
	return "", ""
}

var _ registry.DigestAdapter = (*Adapter)(nil)
