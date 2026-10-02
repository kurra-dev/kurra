package cargohosted

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// pubtimeLayout is the RFC 3339 form the index's pubtime takes.
const pubtimeLayout = "2006-01-02T15:04:05Z"

// indexETag is the entity tag of a crate's index file. The file is built from
// the crate's rows and the crate's revision counts every change to them, so
// the tag follows from the crate row alone. It is strong: equal tags mean
// equal bytes.
func indexETag(pkg cargopackage.Package) string {
	sum := sha256.Sum256([]byte(pkg.ID + "/" + strconv.FormatInt(pkg.Revision, 10)))
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// ServeIndex serves name's sparse-index file from the hosted registry reg. The
// file exists only at the crate's own lowercase name, as on crates.io (cargo
// probes the other '-'/'_' spelling itself when a crate is missing). It is
// built from the rows on every read and carries an ETag and Last-Modified, so
// an If-None-Match or If-Modified-Since that still matches is a 304 after one
// indexed read of the crate row. A crate with no ready version, or none, is a
// 404; it never reaches an upstream. Removed versions are listed as yanked.
// https://doc.rust-lang.org/cargo/reference/registry-index.html#index-files
func (e *Handler) ServeIndex(c *gin.Context, reg registries.Registry, name string) {
	ctx := c.Request.Context()
	pkg, err := e.Store.GetPackage(ctx, reg.TenantID, reg.ID, name)
	switch {
	case errors.Is(err, cargopackage.ErrNotFound):
		cargoError(c, http.StatusNotFound, "crate not found")
		return
	case err != nil:
		lookupFailed(c, "index "+name, err)
		return
	}
	if strings.ToLower(pkg.Name) != name {
		cargoError(c, http.StatusNotFound, "crate not found")
		return
	}
	etag := indexETag(pkg)
	c.Header("Cache-Control", "private, no-cache")
	if api.WriteNotModified(c, etag, pkg.UpdatedAt) {
		return
	}
	_, versions, err := e.Store.ListVersions(ctx, reg.TenantID, reg.ID, name)
	switch {
	case errors.Is(err, cargopackage.ErrNotFound):
		c.Writer.Header().Del("ETag")
		c.Writer.Header().Del("Last-Modified")
		cargoError(c, http.StatusNotFound, "crate not found")
		return
	case err != nil:
		c.Writer.Header().Del("ETag")
		c.Writer.Header().Del("Last-Modified")
		lookupFailed(c, "index "+name, err)
		return
	}
	var buf bytes.Buffer
	for _, v := range versions {
		line, err := json.Marshal(cargoIndexLine(pkg.Name, v))
		if err != nil {
			slog.WarnContext(ctx, "cargo index line encode failed", "name", name, "version", v.Version, "err", err)
			continue
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	api.ServeBuffered(c, "text/plain; charset=utf-8", etag, pkg.UpdatedAt, buf.Bytes())
}

// cargoIndexLine builds one sparse-index NDJSON line for v. The crate is named
// by the spelling it was published under; each dependency is converted from
// the publish payload's form to the index's (cargoRemapDepsForIndex); features
// that use the "dep:" or "?/" syntax move to features2 with v set to 2, so
// cargo older than 1.60 skips the entry instead of misreading it; pubtime is
// when the version was published and never changes afterwards. A version an
// administrator removed (or purged) keeps its line, marked yanked, so clients
// stop resolving it while a lockfile that pins it learns why the download
// fails; restoring it brings back the author's own yank flag.
// https://doc.rust-lang.org/cargo/reference/registry-index.html#json-schema
func cargoIndexLine(name string, v cargopackage.Version) map[string]any {
	features, features2 := splitFeatures(v.Metadata)
	line := map[string]any{
		"name":     name,
		"vers":     v.Version,
		"deps":     cargoRemapDepsForIndex(v.Metadata["deps"]),
		"cksum":    v.ContentDigest,
		"features": features,
		"yanked":   v.Yanked || v.IsGone(),
		"links":    v.Metadata["links"],
		"v":        1,
	}
	if len(features2) > 0 {
		line["features2"] = features2
		line["v"] = 2
	}
	if rv, ok := v.Metadata["rust_version"]; ok && rv != nil {
		line["rust_version"] = rv
	}
	if !v.PublishedAt.IsZero() {
		line["pubtime"] = v.PublishedAt.UTC().Format(pubtimeLayout)
	}
	return line
}

// splitFeatures returns the feature table of the publish metadata split as the
// index wants it: features that only name other features and optional
// dependencies stay in features, those using "dep:" or "?/" go to features2.
// A features2 already present in the metadata is merged first.
func splitFeatures(meta map[string]any) (features, features2 map[string]any) {
	features, features2 = map[string]any{}, map[string]any{}
	for _, key := range []string{"features", "features2"} {
		table, _ := meta[key].(map[string]any)
		for name, values := range table {
			if usesNewSyntax(values) {
				features2[name] = values
			} else {
				features[name] = values
			}
		}
	}
	return features, features2
}

func usesNewSyntax(values any) bool {
	list, _ := values.([]any)
	for _, v := range list {
		if s, _ := v.(string); strings.HasPrefix(s, "dep:") || strings.Contains(s, "?/") {
			return true
		}
	}
	return false
}

// cargoRemapDepsForIndex renames each dependency object's "version_req" key
// (the publish payload's own convention) to "req" (the sparse index's). A
// dependency renamed with `package = "..."` has its name and package swapped
// to the index's convention: the publish payload's "name" is the real package
// and "explicit_name_in_toml" the rename, while the index wants "name" to be
// the name in Cargo.toml and "package" the real package. Anything not shaped
// as a list of objects is dropped rather than propagated into a served line.
func cargoRemapDepsForIndex(raw any) []any {
	deps, ok := raw.([]any)
	if !ok {
		return []any{}
	}
	out := make([]any, 0, len(deps))
	for _, d := range deps {
		dep, ok := d.(map[string]any)
		if !ok {
			continue
		}
		remapped := make(map[string]any, len(dep))
		for k, v := range dep {
			switch k {
			case "version_req":
				k = "req"
			case "explicit_name_in_toml":
				continue // folded into name/package below
			}
			remapped[k] = v
		}
		if alias, _ := dep["explicit_name_in_toml"].(string); alias != "" {
			remapped["package"] = dep["name"]
			remapped["name"] = alias
		}
		out = append(out, remapped)
	}
	return out
}
