package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/therealgambo/cachegate/internal/cache"
	"github.com/therealgambo/cachegate/internal/registry"
)

// serveArtifact resolves art through deps.Gateway, streams it to w, and
// records usage. Uses FetchWithMode so a tenant's configured fetch_mode
// (see cache.ResolveFetchMode) is honored — cache_first (the default) or
// direct.
func serveArtifact(w http.ResponseWriter, r *http.Request, deps Deps, art registry.Artifact) {
	principal := principalFrom(r)

	rc, hit, err := deps.Gateway.FetchWithMode(r.Context(), principal, art)
	if !handleFetchError(w, r, art, err) {
		return
	}
	defer rc.Close()

	n, copyErr := io.Copy(w, rc)
	if copyErr != nil {
		slog.WarnContext(r.Context(), "artifact copy interrupted", "ecosystem", art.Ecosystem, "name", art.Name, "err", copyErr)
	}

	if err := deps.Usage.RecordRequest(r.Context(), principal.TenantID, principal.ProjectID, art.Ecosystem, n, hit); err != nil {
		slog.WarnContext(r.Context(), "usage record failed", "err", err)
	}
}

// serveArtifactWithAdapter is like serveArtifact, but fetches through a
// specific adapter rather than Registry's static ecosystem lookup — see
// cache.Gateway.FetchWithAdapterAndMode.
func serveArtifactWithAdapter(w http.ResponseWriter, r *http.Request, deps Deps, art registry.Artifact, adapter registry.Adapter) {
	principal := principalFrom(r)

	rc, hit, err := deps.Gateway.FetchWithAdapterAndMode(r.Context(), principal, art, adapter)
	if !handleFetchError(w, r, art, err) {
		return
	}
	defer rc.Close()

	n, copyErr := io.Copy(w, rc)
	if copyErr != nil {
		slog.WarnContext(r.Context(), "artifact copy interrupted", "ecosystem", art.Ecosystem, "name", art.Name, "err", copyErr)
	}

	if err := deps.Usage.RecordRequest(r.Context(), principal.TenantID, principal.ProjectID, art.Ecosystem, n, hit); err != nil {
		slog.WarnContext(r.Context(), "usage record failed", "err", err)
	}
}

// handleFetchError writes the right response for a Gateway fetch error and
// reports whether the caller should keep going (err was nil). Shared by
// serveArtifact/serveArtifactWithAdapter since both map the same set of
// cache errors the same way.
func handleFetchError(w http.ResponseWriter, r *http.Request, art registry.Artifact, err error) bool {
	if err == nil {
		return true
	}
	if errors.Is(err, cache.ErrUnknownEcosystem) {
		http.Error(w, "unknown ecosystem", http.StatusNotFound)
		return false
	}
	var blocked *cache.ErrArtifactBlocked
	if errors.As(err, &blocked) {
		slog.WarnContext(r.Context(), "artifact blocked by policy", "ecosystem", art.Ecosystem, "name", art.Name, "decision", blocked.Verdict.Decision, "reasons", blocked.Verdict.Reasons)
		http.Error(w, blocked.Error(), http.StatusForbidden)
		return false
	}
	slog.ErrorContext(r.Context(), "artifact fetch failed", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
	http.Error(w, "fetch failed", http.StatusBadGateway)
	return false
}

// selfBaseURL reconstructs this server's own base URL, for rewriting
// upstream metadata to point back at cachegate.
func selfBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
		scheme = proto
	}
	return scheme + "://" + r.Host
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
