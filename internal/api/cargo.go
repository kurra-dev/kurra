package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/registry"
)

const cargoIndexUpstream = "https://index.crates.io"

// withCargoAuth requires a token as cargo's raw Authorization header value
// — see cargoAuthToken for why this isn't bearerToken.
func withCargoAuth(tokens auth.TokenStore, h http.HandlerFunc) http.HandlerFunc {
	return withToken(tokens, cargoAuthToken, h)
}

// cargoAuthToken extracts cargo's Authorization header verbatim, with no
// scheme prefix to strip. Per RFC 3139 ("registry auth"): "The
// authorization token would be sent as an HTTP header... Authorization:
// <token>" — confirmed by the current Cargo Book
// (registry-web-api.html: "Cargo includes the Authorization header for
// requests that require authentication. The header value is the API
// token."), unlike npm/NuGet's "Bearer <token>" or PyPI's Basic password.
// Not verified against a real cargo binary — none is installed in this
// environment; see tests/cargo/README.md.
func cargoAuthToken(r *http.Request) (string, bool) {
	token := r.Header.Get("Authorization")
	return token, token != ""
}

// cargoConfigHandler proxies the sparse index's root config.json, live —
// same reasoning as every other ecosystem's metadata. "dl" is rewritten to
// cachegate's own download route; "auth-required" is forced to true so
// cargo keeps sending its token on every later index/download request to
// this registry (every cachegate route requires one regardless of what
// upstream crates.io itself demands). "api" is left pointing at the real
// crates.io: cachegate is a pull-through read cache, it doesn't implement
// the publish/yank/owners web API.
func cargoConfigHandler(w http.ResponseWriter, r *http.Request) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, cargoIndexUpstream+"/config.json", nil)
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

	if resp.StatusCode != http.StatusOK {
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
		return
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		http.Error(w, "upstream read failed", http.StatusBadGateway)
		return
	}

	rewritten, err := rewriteCargoConfig(body, r)
	if err != nil {
		// Fall back to the unmodified upstream body rather than failing
		// the request outright over a rewrite issue.
		rewritten = body
	}

	w.Header().Set("Content-Type", "application/json")
	w.Write(rewritten)
}

// rewriteCargoConfig points "dl" at cachegate's own download route and
// forces "auth-required" — see cargoConfigHandler.
func rewriteCargoConfig(body []byte, r *http.Request) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	doc["dl"] = selfBaseURL(r) + "/cargo/api/v1/crates"
	doc["auth-required"] = true

	return json.Marshal(doc)
}

// cargoIndexHandler live-proxies a per-crate sparse-index file. Treated as
// mutable — new versions get appended over time — same reasoning as npm's
// package doc: never cached. Index lines carry no upstream URLs (verified
// against real index.crates.io data), so there's nothing to rewrite.
func cargoIndexHandler(w http.ResponseWriter, r *http.Request) {
	path := r.PathValue("path")

	segments := strings.Split(path, "/")
	name := segments[len(segments)-1]
	if name == "" || cargoIndexPath(name) != path {
		http.NotFound(w, r)
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, cargoIndexUpstream+"/"+path, nil)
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

// cargoIndexPath computes a crate's sparse-index path from its name, per
// https://doc.rust-lang.org/cargo/reference/registry-index.html: 1- and
// 2-character names sit directly under a directory named for their
// length, 3-character names get an extra directory for their first
// character, and longer names nest under their first four characters
// split into two two-character directories. Always lowercase, regardless
// of the crate's own (case-sensitive) name. Verified against real
// index.crates.io paths for "libc" (li/bc/libc), "cfg-if" (cf/g-/cfg-if),
// and "io" (2/io).
func cargoIndexPath(name string) string {
	lower := strings.ToLower(name)
	switch len(lower) {
	case 0:
		return ""
	case 1:
		return "1/" + lower
	case 2:
		return "2/" + lower
	case 3:
		return "3/" + lower[:1] + "/" + lower
	default:
		return lower[:2] + "/" + lower[2:4] + "/" + lower
	}
}

// cargoDownloadHandler serves a .crate file through the cache. The route
// mirrors crates.io's own historical "dl" shape
// (/api/v1/crates/{crate}/{version}/download) — see rewriteCargoConfig.
func cargoDownloadHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("crate")
		version := r.PathValue("version")

		serveArtifact(w, r, deps, registry.Artifact{
			Ecosystem: "cargo",
			Name:      name,
			Version:   version,
			Path:      name + "-" + version + ".crate",
		})
	}
}
