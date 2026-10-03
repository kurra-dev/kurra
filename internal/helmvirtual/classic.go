package helmvirtual

import (
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/goccy/go-yaml"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/helmchart"
	"github.com/kurra-dev/kurra/internal/helmregistry"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// withHelmClassicAuth requires HTTP Basic auth (username ignored, password
// verified as a kurra token) — what `helm repo add <name> <url>
// --username x --password <token>` sends. Classic Helm repos have no
// bearer-challenge flow the way OCI does (see api.WithOCIAuth) — helm's
// own index.yaml client just retries with Basic once configured — so this
// calls kurra's shared withToken-equivalent directly via the token store,
// the same shape every ecosystem's with*Auth wrapper follows.
func withHelmClassicAuth(deps Deps) gin.HandlerFunc {
	return api.WithBasicAuth(deps.Tokens, deps.PermissionResolver)
}

// registerHelmClassicRoutes adds the classic index.yaml protocol
// (helm repo add / helm repo update / helm install repo/chart) to engine,
// alongside the OCI routes helmRegistryEngine already registered on it —
// one hostname, two independent protocols. See oci.go. idx is
// helmRegistryEngine's longer-lived indexCache, threaded through.
func registerHelmClassicRoutes(engine *gin.Engine, deps Deps, reg helmregistry.Registry, idx *indexCache) {
	engine.GET("/index.yaml", withHelmClassicAuth(deps), api.RequireHostTenant(reg.TenantID), api.TenantRateLimit(deps.Deps), helmIndexHandler(deps, reg, idx))
	engine.GET("/charts/:name/:versionfile", withHelmClassicAuth(deps), api.RequireHostTenant(reg.TenantID), api.TenantRateLimit(deps.Deps), helmChartDownloadHandler(deps, reg))
}

// helmIndexHandler generates index.yaml from the registry's classic chart
// catalog (internal/helmchart) — populated by the multipart chart-upload
// endpoint directly, and by `helm push oci://...` indirectly (see
// sync.go). Mirrors the shape of the official helm.sh/helm/v3/pkg/repo.
// IndexFile type (apiVersion/entries/generated) without taking that
// dependency. Cached in idx for indexCacheTTL — a full helm_charts scan
// (plus a YAML marshal) on every single `helm repo update` doesn't scale
// with catalog size the way a per-request generation does.
//
// @Summary		Classic Helm repo index
// @Description	Served on the tenant-configured virtual Helm registry's own hostname
// @Description	(Host-header dispatched), not on kurra's own host. What `helm repo
// @Description	add`/`helm repo update` fetch.
// @Tags			helm-classic
// @Security		BasicAuth
// @Success		200	{object}	object	"Helm repo index.yaml (apiVersion/entries/generated)"
// @Router			/index.yaml [get]
func helmIndexHandler(deps Deps, reg helmregistry.Registry, idx *indexCache) gin.HandlerFunc {
	return func(c *gin.Context) {
		if body, ok := idx.get(reg.ID); ok {
			c.Data(http.StatusOK, "text/yaml; charset=utf-8", body)
			return
		}

		charts, err := deps.HelmCharts.ListCharts(c.Request.Context(), reg.ID)
		if err != nil {
			c.String(http.StatusInternalServerError, "list charts failed")
			return
		}

		base := api.SelfBaseURL(c)
		entries := map[string][]map[string]any{}
		for _, ch := range charts {
			// Start from the chart's own Chart.yaml (keywords,
			// maintainers, home, icon, ...), then overlay the fields
			// kurra itself is authoritative for — guards against a
			// stale/duplicate copy of these same keys inside Metadata.
			entry := make(map[string]any, len(ch.Metadata)+5)
			maps.Copy(entry, ch.Metadata)
			entry["name"] = ch.Name
			entry["version"] = ch.Version
			entry["digest"] = ch.ContentDigest
			entry["created"] = ch.CreatedAt.UTC().Format(time.RFC3339)
			entry["urls"] = []string{base + "/charts/" + ch.Name + "/" + ch.Version + ".tgz"}
			entries[ch.Name] = append(entries[ch.Name], entry)
		}

		index := map[string]any{
			"apiVersion": "v1",
			"entries":    entries,
			"generated":  time.Now().UTC().Format(time.RFC3339),
		}
		out, err := yaml.Marshal(index)
		if err != nil {
			c.String(http.StatusInternalServerError, "index generation failed")
			return
		}
		idx.set(reg.ID, out)
		c.Data(http.StatusOK, "text/yaml; charset=utf-8", out)
	}
}

// helmChartDownloadHandler serves the URL helmIndexHandler generates for
// each entry: GET /charts/<name>/<version>.tgz. Not the traditional
// single-segment "<name>-<version>.tgz" filename some classic repos use —
// a real Helm client fetches whatever URL an index.yaml entry gives it
// verbatim, so kurra is free to pick an unambiguous shape for URLs it
// generates itself rather than heuristically splitting a chart name that
// may itself contain hyphens back out of one filename.
//
// @Summary		Fetch a classic Helm chart
// @Description	Served on the tenant-configured virtual Helm registry's own hostname
// @Description	(Host-header dispatched), not on kurra's own host. May 307-redirect to
// @Description	a presigned storage URL instead of streaming.
// @Tags			helm-classic
// @Security		BasicAuth
// @Param			name		path	string	true	"Chart name"
// @Param			versionfile	path	string	true	"{version}.tgz"
// @Success		200	{file}		binary
// @Failure		307	"redirect to a presigned storage URL"
// @Failure		404	{string}	string	"chart not found"
// @Router			/charts/{name}/{versionfile} [get]
func helmChartDownloadHandler(deps Deps, reg helmregistry.Registry) gin.HandlerFunc {
	return func(c *gin.Context) {
		name := c.Param("name")
		version, ok := strings.CutSuffix(c.Param("versionfile"), ".tgz")
		if !ok || version == "" {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}

		principal := api.PrincipalFrom(c)
		ctx := c.Request.Context()

		chart, err := deps.HelmCharts.GetChart(ctx, reg.ID, name, version)
		if errors.Is(err, helmchart.ErrNotFound) {
			c.String(http.StatusNotFound, "chart not found")
			return
		}
		if err != nil {
			c.String(http.StatusInternalServerError, "chart lookup failed")
			return
		}

		art := registry.Artifact{Ecosystem: "helm", Name: name, Path: "blobs/" + chart.ContentDigest, UpstreamID: reg.ID}
		if url, ok, err := deps.Gateway.PresignGet(ctx, principal, art, deps.PresignTTL); err == nil && ok {
			c.Header("Location", url)
			c.AbortWithStatus(http.StatusTemporaryRedirect)
			return
		}

		rc, err := deps.Gateway.GetDirect(ctx, principal, art)
		if errors.Is(err, storage.ErrNotFound) {
			c.String(http.StatusNotFound, "chart blob not found")
			return
		}
		if err != nil {
			c.String(http.StatusInternalServerError, "chart read failed")
			return
		}
		defer func() { _ = rc.Close() }()

		n, copyErr := io.Copy(c.Writer, rc)
		if copyErr != nil {
			slog.WarnContext(ctx, "chart copy interrupted", "name", name, "version", version, "err", copyErr)
		}
		if err := deps.Usage.RecordRequest(ctx, principal.TenantID, "helm", n, true); err != nil {
			slog.WarnContext(ctx, "usage record failed", "err", err)
		}
	}
}
