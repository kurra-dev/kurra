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

var _ registry.ClientVerifier = (*Adapter)(nil)

// ClientVerifies implements registry.ClientVerifier: pip checks a file against
// the hash its index link carries (#sha256=), the digest the fill looked up.
func (a *Adapter) ClientVerifies(art registry.Artifact) bool {
	_, _, _, ok := splitFilePath(art.Path)
	return ok && (art.ExpectedSHA256 != "" || art.ExpectedSHA512 != "")
}

// ExpectedDigests implements registry.DigestAdapter from the index entry
// whose URL is art's file: its hashes, or for a PEP 658 ".metadata" file the
// hashes the entry states for its core metadata. Only sha256 and sha512 are
// returned. A file the index does not list, or lists without a hash, has
// none.
func (a *Adapter) ExpectedDigests(art registry.Artifact, body []byte) (sha256Hex, sha512Hex string) {
	sha256Hex, sha512Hex, _ = a.ListedDigests(art, body)
	return sha256Hex, sha512Hex
}

// ListedDigests implements registry.ListingDigestAdapter. A file is listed
// when an index entry has exactly its scheme, host and path (no cleaning, no
// case folding of the path); a ".metadata" sibling only when the entry
// advertises core metadata, an ".asc" only when it states gpg-sig.
func (a *Adapter) ListedDigests(art registry.Artifact, body []byte) (sha256Hex, sha512Hex string, listed bool) {
	scheme, host, rest, ok := splitFilePath(art.Path)
	if !ok {
		return "", "", false
	}
	page, err := url.Parse(a.IndexURL(art.Name))
	if err != nil {
		return "", "", false
	}
	doc, err := pypiindex.Parse("", body, page, art.Name)
	if err != nil {
		return "", "", false
	}
	wantPath := "/" + rest
	for _, f := range pypiindex.Files(doc) {
		raw, _ := f["url"].(string)
		abs, err := page.Parse(raw)
		if err != nil || !strings.EqualFold(abs.Scheme, scheme) || !strings.EqualFold(abs.Host, host) {
			continue
		}
		var hashes any
		switch {
		case abs.Path == wantPath:
			hashes = f["hashes"]
		case abs.Path+".metadata" == wantPath:
			md := f["core-metadata"]
			if md == nil {
				md = f["dist-info-metadata"]
			}
			if md == nil || md == false {
				continue
			}
			hashes = md
		case abs.Path+".asc" == wantPath:
			if signed, _ := f["gpg-sig"].(bool); !signed {
				continue
			}
		default:
			continue
		}
		listed = true
		if h, ok := hashes.(map[string]any); ok {
			sha256Hex, _ = h["sha256"].(string)
			sha512Hex, _ = h["sha512"].(string)
			return strings.ToLower(sha256Hex), strings.ToLower(sha512Hex), true
		}
	}
	return "", "", listed
}

var (
	_ registry.DigestAdapter        = (*Adapter)(nil)
	_ registry.ListingDigestAdapter = (*Adapter)(nil)
)
