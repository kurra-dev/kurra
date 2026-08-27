package api

import (
	"io"
	"net/http"
	"strings"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/registry"
)

// mavenUpstream is Maven Central's repository root. Var, not const, so
// tests can point it at a fake server.
var mavenUpstream = "https://repo1.maven.org/maven2"

// withMavenAuth requires a token as the HTTP Basic password — the
// ~/.m2/settings.xml <server><username>/<password> convention that
// Maven's wagon-http transport sends for a private repository. Unlike
// nuget.go's bearer choice (see tests/nuget/README.md's caveat), this one
// is a well-established convention; still unverified against a real `mvn`
// in this environment (see tests/maven/README.md).
func withMavenAuth(tokens auth.TokenStore, h http.HandlerFunc) http.HandlerFunc {
	return withToken(tokens, basicPasswordToken, h)
}

// mavenIsMetadataPath reports whether path's filename is maven-metadata.xml
// or one of its checksum siblings (.sha1/.md5/.sha256/...). Metadata lists
// available versions and is updated as new versions publish, so it's
// live-proxied rather than cached — same reasoning as npm's package doc.
func mavenIsMetadataPath(path string) bool {
	filename := path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		filename = path[i+1:]
	}
	return filename == "maven-metadata.xml" || strings.HasPrefix(filename, "maven-metadata.xml.")
}

// mavenParsePath splits a Maven 2 layout path (groupPath/artifactId/version/
// filename) into an Artifact's Name (groupId:artifactId) and Version. Only
// called for non-metadata paths, which always have a version directory.
func mavenParsePath(path string) (name, version string, ok bool) {
	segs := strings.Split(path, "/")
	if len(segs) < 4 {
		return "", "", false
	}
	version = segs[len(segs)-2]
	artifactID := segs[len(segs)-3]
	groupID := strings.Join(segs[:len(segs)-3], ".")
	if groupID == "" || artifactID == "" || version == "" {
		return "", "", false
	}
	return groupID + ":" + artifactID, version, true
}

// mavenHandler serves the Maven 2 repository layout: maven-metadata.xml
// (and its checksums) live-proxied, everything else — a specific version's
// jar/pom/checksum, immutable once published — cache-through.
func mavenHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := strings.Trim(r.PathValue("path"), "/")
		if path == "" || strings.Contains(path, "..") {
			http.Error(w, "invalid maven path", http.StatusBadRequest)
			return
		}

		if mavenIsMetadataPath(path) {
			mavenProxyMetadata(w, r, path)
			return
		}

		name, version, ok := mavenParsePath(path)
		if !ok {
			http.Error(w, "invalid maven artifact path", http.StatusBadRequest)
			return
		}

		serveArtifact(w, r, deps, registry.Artifact{
			Ecosystem: "maven",
			Name:      name,
			Version:   version,
			Path:      path,
		})
	}
}

// mavenProxyMetadata live-proxies maven-metadata.xml (and its checksums)
// with no caching — see mavenIsMetadataPath.
func mavenProxyMetadata(w http.ResponseWriter, r *http.Request, path string) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, mavenUpstream+"/"+path, nil)
	if err != nil {
		http.Error(w, "bad upstream request", http.StatusInternalServerError)
		return
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}
