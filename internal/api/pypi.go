package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/registry"
)

const (
	pypiIndexUpstream = "https://pypi.org"
	pypiFilesUpstream = "https://files.pythonhosted.org"
)

// withPypiAuth requires a token as the HTTP Basic password — pip's
// user:token@host index-url syntax; pip has no native bearer support.
func withPypiAuth(tokens auth.TokenStore) gin.HandlerFunc {
	return withToken(tokens, basicPasswordToken)
}

// pypiSimpleHandler proxies PyPI's PEP 691 JSON simple-index protocol.
// HTML-only clients (pip before 21.2) aren't supported.
func pypiSimpleHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		name := c.Param("name")

		req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, pypiIndexUpstream+"/simple/"+name+"/", nil)
		if err != nil {
			c.String(http.StatusInternalServerError, "bad upstream request")
			return
		}
		req.Header.Set("Accept", "application/vnd.pypi.simple.v1+json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			c.String(http.StatusBadGateway, "upstream unavailable")
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			c.AbortWithStatus(resp.StatusCode)
			io.Copy(c.Writer, resp.Body)
			return
		}

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			c.String(http.StatusBadGateway, "upstream read failed")
			return
		}

		rewritten, err := rewritePypiFileURLs(body, c, name)
		if err != nil {
			rewritten = body
		}

		c.Data(http.StatusOK, "application/vnd.pypi.simple.v1+json", rewritten)
	}
}

// rewritePypiFileURLs points every file's url at cachegate, carrying name
// as its own path segment — see the architecture doc.
func rewritePypiFileURLs(body []byte, c *gin.Context, name string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	base := selfBaseURL(c) + "/pypi/files/" + name + "/"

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

// pypiFileHandler serves a package file through the cache.
func pypiFileHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		serveArtifact(c, deps, registry.Artifact{
			Ecosystem: "pypi",
			Name:      c.Param("name"),
			Path:      strings.TrimPrefix(c.Param("path"), "/"),
		})
	}
}
