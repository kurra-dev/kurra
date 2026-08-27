package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/therealgambo/cachegate/internal/registry"
)

const npmUpstream = "https://registry.npmjs.org"

// npmHandler serves the npm registry protocol. Package metadata is proxied
// live from upstream, with dist.tarball URLs rewritten to point back at
// cachegate — otherwise the npm client would fetch tarballs directly from
// registry.npmjs.org and bypass the cache entirely. Tarball requests
// (matched by the "/-/" separator npm itself uses) go through
// deps.Gateway, which is what's actually cached.
func npmHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pkgPath := r.PathValue("pkg")

		if name, tarball, ok := strings.Cut(pkgPath, "/-/"); ok {
			serveArtifact(w, r, deps, registry.Artifact{
				Ecosystem: "npm",
				Name:      name,
				Path:      tarball,
			})
			return
		}

		proxyNpmMetadata(w, r, pkgPath)
	}
}

func proxyNpmMetadata(w http.ResponseWriter, r *http.Request, name string) {
	upstreamURL := fmt.Sprintf("%s/%s", npmUpstream, name)

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, upstreamURL, nil)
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

	rewritten, err := rewriteNpmTarballURLs(body, r)
	if err != nil {
		// Fall back to the unmodified upstream body rather than failing
		// the request outright over a rewrite issue.
		rewritten = body
	}

	w.Header().Set("Content-Type", "application/json")
	w.Write(rewritten)
}

// rewriteNpmTarballURLs points every version's dist.tarball at cachegate's
// own npm route instead of registry.npmjs.org.
func rewriteNpmTarballURLs(body []byte, r *http.Request) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	base := selfBaseURL(r) + "/npm/"

	if versions, ok := doc["versions"].(map[string]any); ok {
		for _, v := range versions {
			version, ok := v.(map[string]any)
			if !ok {
				continue
			}
			dist, ok := version["dist"].(map[string]any)
			if !ok {
				continue
			}
			tarball, ok := dist["tarball"].(string)
			if !ok {
				continue
			}
			if rel, found := strings.CutPrefix(tarball, npmUpstream+"/"); found {
				dist["tarball"] = base + rel
			}
		}
	}

	return json.Marshal(doc)
}
