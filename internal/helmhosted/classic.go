package helmhosted

import (
	"io"
	"log/slog"
	"maps"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/gin-gonic/gin"
	"github.com/goccy/go-yaml"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/registries"
)

// ServeIndex answers GET /helm/<slug>/index.yaml: the chart repository index
// that `helm repo add` and `helm repo update` read. It lists the live chart
// versions of the registry, each with the chart layer's sha256 as its digest
// and a URL relative to the repository, and it is built from the registry's
// state on every request, so a removal or a restore shows at once.
//
// @Summary		Classic Helm repository index
// @Description	Requires the `helm:read` permission. Served under `/helm/{slug}/` of the API host,
// @Description	with HTTP Basic (any user name, a token as the password) or a bearer token. It
// @Description	lists the live chart versions of a hosted Helm registry, whether they were pushed with
// @Description	`helm push` or uploaded; a removed version is absent at once. Use it with
// @Description	`helm repo add <name> <url> --username x --password <token>`.
// @Description	A classic mirror registry (a mirror without `settings.oci`) serves the index of its
// @Description	own upstream instead: every chart URL is rewritten to this registry's chart route, charts
// @Description	that a reservation of the organisation's hosted registries covers are left out, and with the
// @Description	setting `merge_pruned_versions` the versions it has cached that the upstream no longer lists
// @Description	are added. It is served stale (`Warning: 110`, `X-Kurra-Stale: true`) while the upstream is
// @Description	down. An OCI mirror has no classic repository.
// @Tags			helm-classic
// @Security		BasicAuth
// @Produce		plain
// @Param			slug	path	string	true	"Registry slug"
// @Success		200		{string}	string	"index.yaml"
// @Failure		401		{string}	string	"missing or invalid token"
// @Failure		403		{string}	string	"insufficient permission"
// @Failure		404		{string}	string	"unknown or removed registry, an OCI mirror, or an upstream with no index"
// @Failure		429		{string}	string	"a mirror's upstream is throttling kurra and no copy exists; carries Retry-After"
// @Failure		502		{string}	string	"a mirror's upstream, credential or storage is unavailable, or its document is not an index"
// @Router			/helm/{slug}/index.yaml [get]
func (h *Handler) ServeIndex(c *gin.Context, reg registries.Registry) {
	ctx := c.Request.Context()
	live, err := h.cfg.Charts.Live(ctx, reg.TenantID, reg.ID)
	if err != nil {
		slog.ErrorContext(ctx, "helm index: listing the charts failed", "registry_id", reg.ID, "err", err)
		c.String(http.StatusInternalServerError, "could not build the index")
		return
	}
	entries := map[string][]map[string]any{}
	for _, v := range live {
		// The chart's own metadata (keywords, maintainers, icon and the
		// rest) first, then what kurra is authoritative for.
		entry := make(map[string]any, len(v.Metadata)+4)
		maps.Copy(entry, v.Metadata)
		entry["name"] = v.Name
		entry["version"] = v.Version
		entry["digest"] = strings.TrimPrefix(v.ChartDigest, "sha256:")
		entry["created"] = v.PushedAt.UTC().Format(time.RFC3339Nano)
		entry["urls"] = []string{ChartPath(v.Name, v.Version)}
		entries[v.Name] = append(entries[v.Name], entry)
	}
	for _, list := range entries {
		sortNewestFirst(list)
	}
	out, err := yaml.Marshal(map[string]any{
		"apiVersion": "v1",
		"entries":    entries,
		"generated":  time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		slog.ErrorContext(ctx, "helm index: marshal failed", "registry_id", reg.ID, "err", err)
		c.String(http.StatusInternalServerError, "could not build the index")
		return
	}
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "text/yaml; charset=utf-8", out)
}

// ChartPath is where the classic repository serves a chart version, relative to
// the repository URL. The file is named <name>-<version>.tgz, the way
// repositories name charts, because Helm saves a downloaded chart under the file
// name of its URL; the chart name in the directory above makes the name and the
// version unambiguous to split, which a hyphenated chart name in a flat file
// name would not.
func ChartPath(name, version string) string {
	return "charts/" + name + "/" + name + "-" + version + ".tgz"
}

// sortNewestFirst orders the entries of one chart by version, highest first,
// as `helm repo index` does.
func sortNewestFirst(list []map[string]any) {
	sort.SliceStable(list, func(i, j int) bool {
		a, aerr := semver.NewVersion(list[i]["version"].(string))
		b, berr := semver.NewVersion(list[j]["version"].(string))
		if aerr != nil || berr != nil {
			return list[i]["version"].(string) > list[j]["version"].(string)
		}
		return a.GreaterThan(b)
	})
}

// ServeChart answers GET /helm/<slug>/charts/<name>/<name>-<version>.tgz, and
// with prov the provenance file at <name>-<version>.tgz.prov, which Helm
// fetches next to the chart for `--verify`. Both are served as stored.
//
// @Summary		Fetch a chart from the classic Helm repository
// @Description	Requires the `helm:read` permission. Streams the chart archive of a live version,
// @Description	or its provenance file when the file name ends in `.tgz.prov`; a removed version,
// @Description	or a provenance file the version has none of, is a 404. The file name is
// @Description	`{name}-{version}.tgz`, the URL the index entries carry.
// @Description	A classic mirror registry downloads the chart from the URL its upstream's index lists,
// @Description	checks it against the entry's digest (a mismatch is a 502 and nothing is cached), and
// @Description	stores it under the registry's own prefix; a chart already cached is served without asking
// @Description	the upstream. A chart a reservation covers is a 403, and so is one on a host the
// @Description	mirror's `chart_hosts` setting does not list.
// @Tags			helm-classic
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			name	path	string	true	"Chart name"
// @Param			file	path	string	true	"{name}-{version}.tgz or {name}-{version}.tgz.prov"
// @Success		200		{file}	binary
// @Failure		403		{string}	string	"a mirror's chart is reserved or on a host the mirror does not list"
// @Failure		404		{string}	string	"no such live chart version, or one the mirror's upstream does not list"
// @Failure		502		{string}	string	"a mirror's upstream, credential or storage is unavailable, or the bytes do not match the index's digest"
// @Router			/helm/{slug}/charts/{name}/{file} [get]
func (h *Handler) ServeChart(c *gin.Context, reg registries.Registry, name, version string, prov bool) {
	ctx := c.Request.Context()
	v, ok, err := h.cfg.Charts.LiveVersion(ctx, reg.TenantID, reg.ID, name, version)
	if err != nil {
		slog.ErrorContext(ctx, "helm download: lookup failed", "registry_id", reg.ID, "err", err)
		c.String(http.StatusInternalServerError, "chart lookup failed")
		return
	}
	digest, contentType := v.ChartDigest, "application/gzip"
	if prov {
		digest, contentType = v.ProvDigest, "text/plain; charset=utf-8"
	}
	if !ok || digest == "" {
		c.String(http.StatusNotFound, "chart not found")
		return
	}
	eng, err := h.oci.NewEngine(ctx, reg)
	if api.IsBucketNotConfigured(err) {
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "helm download: building the engine failed", "registry_id", reg.ID, "err", err)
		c.String(http.StatusInternalServerError, "chart read failed")
		return
	}
	blob, err := eng.StatBlob(ctx, v.Repo, digest)
	if err != nil {
		if status, _, known := statusOf(err); known && status == http.StatusNotFound {
			c.String(http.StatusNotFound, "chart not found")
			return
		}
		slog.ErrorContext(ctx, "helm download: blob lookup failed", "registry_id", reg.ID, "err", err)
		c.String(http.StatusInternalServerError, "chart read failed")
		return
	}
	hd := c.Writer.Header()
	hd.Set("Content-Type", contentType)
	hd.Set("Content-Length", strconv.FormatInt(blob.Size, 10))
	hd.Set("ETag", strconv.Quote(digest))
	if c.Request.Method == http.MethodHead {
		c.Status(http.StatusOK)
		return
	}
	rc, err := eng.OpenBlob(ctx, blob, 0, -1)
	if err != nil {
		slog.ErrorContext(ctx, "helm download: opening the blob failed", "registry_id", reg.ID, "err", err)
		c.String(http.StatusInternalServerError, "chart read failed")
		return
	}
	defer func() { _ = rc.Close() }()
	c.Status(http.StatusOK)
	n, err := io.Copy(c.Writer, rc)
	if err != nil {
		slog.WarnContext(ctx, "helm download interrupted", "name", name, "version", version, "err", err)
	}
	h.oci.Report(ctx, reg, api.PrincipalFrom(c), hosted.Event{Kind: hosted.EventRead, Name: name, Version: version, Bytes: n})
}
