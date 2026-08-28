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
// records usage.
func serveArtifact(w http.ResponseWriter, r *http.Request, deps Deps, art registry.Artifact) {
	principal := principalFrom(r)

	rc, hit, err := deps.Gateway.Fetch(r.Context(), principal, art)
	if err != nil {
		if errors.Is(err, cache.ErrUnknownEcosystem) {
			http.Error(w, "unknown ecosystem", http.StatusNotFound)
			return
		}
		slog.ErrorContext(r.Context(), "artifact fetch failed", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
		http.Error(w, "fetch failed", http.StatusBadGateway)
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
// cache.Gateway.FetchWithAdapter.
func serveArtifactWithAdapter(w http.ResponseWriter, r *http.Request, deps Deps, art registry.Artifact, adapter registry.Adapter) {
	principal := principalFrom(r)

	rc, hit, err := deps.Gateway.FetchWithAdapter(r.Context(), principal, art, adapter)
	if err != nil {
		slog.ErrorContext(r.Context(), "artifact fetch failed", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
		http.Error(w, "fetch failed", http.StatusBadGateway)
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
