package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/therealgambo/cachegate/internal/registry"
)

const (
	nugetIndexUpstream         = "https://api.nuget.org/v3/index.json"
	nugetFlatContainerUpstream = "https://api.nuget.org/v3-flatcontainer"
)

// nugetIndexHandler proxies NuGet's v3 service index, rewriting only the
// PackageBaseAddress resource — the flat-container base clients use to
// download package content — to point at cachegate. That's the one
// resource that needs to route through the cache for `dotnet restore` /
// `nuget install` to benefit from it; search and registration metadata are
// left pointing upstream for this milestone.
func nugetIndexHandler(w http.ResponseWriter, r *http.Request) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, nugetIndexUpstream, nil)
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

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		http.Error(w, "upstream read failed", http.StatusBadGateway)
		return
	}

	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err == nil {
		if resources, ok := doc["resources"].([]any); ok {
			base := selfBaseURL(r) + "/nuget/v3-flatcontainer/"
			for _, res := range resources {
				entry, ok := res.(map[string]any)
				if !ok {
					continue
				}
				if t, _ := entry["@type"].(string); strings.HasPrefix(t, "PackageBaseAddress/") {
					entry["@id"] = base
				}
			}
		}
		if rewritten, err := json.Marshal(doc); err == nil {
			body = rewritten
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}

// nugetVersionsHandler proxies the flat-container version list, which
// contains no URLs to rewrite.
func nugetVersionsHandler(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(r.PathValue("id"))

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, nugetFlatContainerUpstream+"/"+id+"/index.json", nil)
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

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

// nugetPackageHandler serves a .nupkg file through the cache. NuGet
// requires flat-container ids to be lowercase.
func nugetPackageHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := strings.ToLower(r.PathValue("id"))
		version := r.PathValue("version")
		filename := r.PathValue("filename")

		serveArtifact(w, r, deps, registry.Artifact{
			Ecosystem: "nuget",
			Name:      id,
			Version:   version,
			Path:      version + "/" + filename,
		})
	}
}
