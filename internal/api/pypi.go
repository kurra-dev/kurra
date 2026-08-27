package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/therealgambo/cachegate/internal/registry"
)

const (
	pypiIndexUpstream = "https://pypi.org"
	pypiFilesUpstream = "https://files.pythonhosted.org"
)

// pypiSimpleHandler proxies PyPI's PEP 691 JSON simple-index protocol,
// rewriting each file's url to route back through cachegate. Older
// HTML-only clients (pip before 21.2) aren't supported — a deliberate
// simplification for this milestone.
func pypiSimpleHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")

		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, pypiIndexUpstream+"/simple/"+name+"/", nil)
		if err != nil {
			http.Error(w, "bad upstream request", http.StatusInternalServerError)
			return
		}
		req.Header.Set("Accept", "application/vnd.pypi.simple.v1+json")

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

		rewritten, err := rewritePypiFileURLs(body, r, name)
		if err != nil {
			rewritten = body
		}

		w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
		w.Write(rewritten)
	}
}

// rewritePypiFileURLs points every file's url at cachegate instead of
// files.pythonhosted.org. The rewritten URL carries the package name as its
// own path segment (rather than trying to recover it from the
// hash-addressed file path, which starts with a literal "packages/" and
// contains no package name at all) so pypiFileHandler can build an
// accurate, non-colliding cache key.
func rewritePypiFileURLs(body []byte, r *http.Request, name string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	base := selfBaseURL(r) + "/pypi/files/" + name + "/"

	if files, ok := doc["files"].([]any); ok {
		for _, f := range files {
			file, ok := f.(map[string]any)
			if !ok {
				continue
			}
			url, ok := file["url"].(string)
			if !ok {
				continue
			}
			if rel, found := strings.CutPrefix(url, pypiFilesUpstream+"/"); found {
				file["url"] = base + rel
			}
		}
	}

	return json.Marshal(doc)
}

// pypiFileHandler serves a package file through the cache. name comes from
// the route (threaded through by rewritePypiFileURLs); path is the full
// relative path under files.pythonhosted.org, which already uniquely
// identifies the file on its own (PyPI's file paths are hash-addressed),
// so no separate version segment is needed.
func pypiFileHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		serveArtifact(w, r, deps, registry.Artifact{
			Ecosystem: "pypi",
			Name:      r.PathValue("name"),
			Path:      r.PathValue("path"),
		})
	}
}
