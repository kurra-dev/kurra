package api

import (
	"context"
	"crypto/md5"  //nolint:gosec // a Maven checksum sidecar, not a security hash
	"crypto/sha1" //nolint:gosec // a Maven checksum sidecar, not a security hash
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"hash"
	"log/slog"
	"regexp"
	"strings"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
)

var (
	mavenVersionsBlockRe = regexp.MustCompile(`(?s)<versions>(.*?)</versions>`)
	mavenVersionItemRe   = regexp.MustCompile(`[ \t]*<version>\s*([^<]*?)\s*</version>[ \t]*(?:\r?\n)?`)
	mavenLatestRe        = regexp.MustCompile(`[ \t]*<latest>\s*([^<]*?)\s*</latest>[ \t]*(?:\r?\n)?`)
	mavenReleaseRe       = regexp.MustCompile(`[ \t]*<release>\s*([^<]*?)\s*</release>[ \t]*(?:\r?\n)?`)
)

// mavenChecksumHashes are the checksum sidecar suffixes of maven-metadata.xml.
var mavenChecksumHashes = map[string]func() hash.Hash{
	".sha1":   sha1.New, //nolint:gosec // a Maven checksum sidecar, not a security hash
	".md5":    md5.New,  //nolint:gosec // a Maven checksum sidecar, not a security hash
	".sha256": sha256.New,
	".sha512": sha512.New,
}

// mavenArtifactMetadataPath splits an artifact-level maven-metadata.xml path
// (or one of its checksum files) into the XML's path and the checksum suffix
// ("" for the XML itself). ok is false for any other path, including a
// snapshot's version-level metadata.
func mavenArtifactMetadataPath(path string) (xmlPath, sum string, ok bool) {
	const name = "/maven-metadata.xml"
	xmlPath = path
	if i := strings.LastIndex(path, name+"."); i >= 0 {
		xmlPath, sum = path[:i+len(name)], path[i+len(name):]
		if _, known := mavenChecksumHashes[sum]; !known {
			return "", "", false
		}
	}
	dir, file := cutLastSlash(xmlPath)
	if file != "maven-metadata.xml" || dir == "" || strings.HasSuffix(dir, "-SNAPSHOT") {
		return "", "", false
	}
	return xmlPath, sum, true
}

// mavenWithoutBlocked returns body without the versions the blocklist blocks
// for the artifact xmlPath describes, with <latest> and <release> moved off a
// blocked version (to the last remaining one in the upstream's own order).
// changed is false, and body is returned as it is, when nothing is removed or
// the blocklist cannot answer.
func mavenWithoutBlocked(ctx context.Context, gw *cache.Gateway, principal auth.Principal, reg registries.Registry, xmlPath string, body []byte) (out []byte, changed bool) {
	if !gw.HasBlocklist() {
		return body, false
	}
	block := mavenVersionsBlockRe.FindSubmatchIndex(body)
	if block == nil {
		return body, false
	}
	items := mavenVersionItemRe.FindAllSubmatch(body[block[2]:block[3]], -1)
	listed := make([]string, 0, len(items))
	for _, m := range items {
		listed = append(listed, string(m[1]))
	}
	// The artifact is named as the download gate names it.
	art := mavenMirrorArtifact(reg, xmlPath)
	art.Name = mavenMetadataName(xmlPath)
	blocked, err := gw.BlockedVersions(ctx, principal, art, listed)
	if err != nil {
		slog.WarnContext(ctx, "blocklist could not judge a maven listing; serving it unchanged", "name", art.Name, "err", err)
		return body, false
	}
	if len(blocked) == 0 {
		return body, false
	}
	isBlocked := func(v string) bool { _, ok := blocked[v]; return ok }

	inner := mavenVersionItemRe.ReplaceAllFunc(body[block[2]:block[3]], func(item []byte) []byte {
		if isBlocked(string(mavenVersionItemRe.FindSubmatch(item)[1])) {
			return nil
		}
		return item
	})
	var latest, release string
	for _, v := range listed {
		if isBlocked(v) {
			continue
		}
		latest = v
		if !strings.HasSuffix(v, "-SNAPSHOT") {
			release = v
		}
	}
	doc := string(body[:block[2]]) + string(inner) + string(body[block[3]:])
	doc = mavenMoveOffBlocked(doc, mavenLatestRe, latest, isBlocked)
	doc = mavenMoveOffBlocked(doc, mavenReleaseRe, release, isBlocked)
	return []byte(doc), true
}

// mavenMoveOffBlocked rewrites the element re matches when it names a blocked
// version: to repl, or away when repl is empty.
func mavenMoveOffBlocked(doc string, re *regexp.Regexp, repl string, isBlocked func(string) bool) string {
	m := re.FindStringSubmatchIndex(doc)
	if m == nil || !isBlocked(doc[m[2]:m[3]]) {
		return doc
	}
	if repl == "" {
		return doc[:m[0]] + doc[m[1]:]
	}
	return doc[:m[2]] + repl + doc[m[3]:]
}

// mavenChecksumOf is the hex digest of body for a checksum suffix known to
// mavenChecksumHashes.
func mavenChecksumOf(sum string, body []byte) string {
	h := mavenChecksumHashes[sum]()
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}
