// Package cargohosted serves the Cargo registries of kind hosted: kurra is the
// origin for the crates published to them, and a miss is a 404, never a fetch
// from index.crates.io. See kurra's docs/cargo/README.md. Handler satisfies
// api.CargoHosted.
package cargohosted

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// cargoPublishedEcosystem is the ecosystem name published crates carry in the
// catalog and usage records, distinct from the mirror's "cargo".
const cargoPublishedEcosystem = "cargo-published"

// Handler serves hosted Cargo registries from a Store, a Gateway (for .crate
// storage) and Usage (for metering).
type Handler struct {
	Store   cargopackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates publishing behind entitlement.FeatureHostedRegistry —
	// see requireHostedLicensed. Reads, yank, unyank and the owners
	// endpoints are never gated, so a lapsed organization keeps serving and
	// can still yank. Required: a nil Entitlement is a caller bug, not
	// "unlicensed."
	Entitlement entitlement.Checker
	// MaxPublishBytes caps an uploaded .crate; 0 means
	// config.DefaultCargoMaxPublishBytes.
	MaxPublishBytes int64
}

func (e *Handler) maxCrateBytes() int64 {
	if e.MaxPublishBytes > 0 {
		return e.MaxPublishBytes
	}
	return config.DefaultCargoMaxPublishBytes
}

var _ api.CargoHosted = (*Handler)(nil)

// requireHostedLicensed answers 403 (in Cargo's JSON error envelope, which
// cargo prints) when the organization isn't entitled to hosted registries.
func (e *Handler) requireHostedLicensed(c *gin.Context) bool {
	orgID := api.PrincipalFrom(c).OrganizationID
	licensed, err := e.Entitlement.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
	if err != nil {
		cargoError(c, http.StatusInternalServerError, fmt.Sprintf("entitlement lookup failed: %v", err))
		return false
	}
	if !licensed {
		cargoError(c, http.StatusForbidden, "hosted Cargo publishing is not licensed for this organization")
		return false
	}
	return true
}

// cargoError writes an error in Cargo's own registry-API envelope
// (`{"errors":[{"detail":"..."}]}`): cargo parses errors[].detail to show the
// user a real message rather than a raw HTTP status.
func cargoError(c *gin.Context, status int, detail string) {
	c.JSON(status, gin.H{"errors": []gin.H{{"detail": detail}}})
}

// lookupFailed answers a store error with a 502 and never falls back to a
// mirror.
func lookupFailed(c *gin.Context, what string, err error) {
	slog.WarnContext(c.Request.Context(), "cargo hosted lookup failed", "what", what, "err", err)
	cargoError(c, http.StatusBadGateway, "lookup failed")
}

// ServeIndex serves name's sparse-index file from the hosted registry reg. The
// file exists only at the crate's own lowercase name, as on crates.io (cargo
// probes the other '-'/'_' spelling itself when a crate is missing). It is
// built from the rows on every read. A crate with no ready version, or none,
// is a 404; it never reaches an upstream.
func (e *Handler) ServeIndex(c *gin.Context, reg registries.Registry, name string) {
	pkg, versions, err := e.Store.ListVersions(c.Request.Context(), reg.TenantID, reg.ID, name)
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
	var buf bytes.Buffer
	for _, v := range versions {
		line, err := json.Marshal(cargoIndexLine(pkg.Name, v))
		if err != nil {
			slog.WarnContext(c.Request.Context(), "cargo index line encode failed", "name", name, "version", v.Version, "err", err)
			continue
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	c.Data(http.StatusOK, "text/plain; charset=utf-8", buf.Bytes())
}

// cargoIndexLine builds one sparse-index NDJSON line for v — the fields a real
// `cargo` client's dependency resolver actually reads. The crate is named by
// the spelling it was published under. "deps"'s per-dependency objects are
// remapped from the publish payload's own "version_req" key to the index
// format's "req" (see cargoRemapDepsForIndex): Cargo uses different key names
// for the same concept in the two documents.
func cargoIndexLine(name string, v cargopackage.Version) map[string]any {
	line := map[string]any{
		"name":     name,
		"vers":     v.Version,
		"deps":     cargoRemapDepsForIndex(v.Metadata["deps"]),
		"cksum":    v.ContentDigest,
		"features": orEmptyMap(v.Metadata["features"]),
		"yanked":   v.Yanked,
		"links":    v.Metadata["links"],
	}
	if rv, ok := v.Metadata["rust_version"]; ok && rv != nil {
		line["rust_version"] = rv
	}
	if f2, ok := v.Metadata["features2"]; ok {
		line["features2"] = f2
		line["v"] = 2
	}
	return line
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

func orEmptyMap(v any) any {
	if v == nil {
		return map[string]any{}
	}
	return v
}

// ServeDownload serves name's version .crate from the hosted registry reg.
// Only a ready version is served, whatever is still in storage; a miss is a
// 404 and never reaches an upstream. A storage failure is not a miss: it is
// answered as the failure it is.
func (e *Handler) ServeDownload(c *gin.Context, reg registries.Registry, name, version string) {
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)

	v, err := e.Store.GetVersion(ctx, reg.TenantID, reg.ID, name, version)
	switch {
	case errors.Is(err, cargopackage.ErrNotFound):
		cargoError(c, http.StatusNotFound, "crate version not found")
		return
	case err != nil:
		lookupFailed(c, "download "+name+" "+version, err)
		return
	}
	rc, err := e.Gateway.GetDirect(ctx, principal, crateArtifact(reg, name, v))
	switch {
	case errors.Is(err, storage.ErrNotFound):
		cargoError(c, http.StatusNotFound, "crate version not found")
		return
	case api.IsBucketNotConfigured(err):
		cargoError(c, api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	case err != nil:
		slog.WarnContext(ctx, "cargo hosted crate read failed", "name", name, "version", version, "err", err)
		cargoError(c, http.StatusBadGateway, "crate storage unavailable")
		return
	}
	defer func() { _ = rc.Close() }()

	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Length", strconv.FormatInt(v.SizeBytes, 10))
	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "cargo published crate copy interrupted", "name", name, "version", version, "err", copyErr)
	}
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, cargoPublishedEcosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// crateArtifact is the gateway artifact for a published .crate: its key is
// derived from the content digest, under the registry's storage prefix.
func crateArtifact(reg registries.Registry, name string, v cargopackage.Version) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  cargoPublishedEcosystem,
		Name:       name,
		Version:    v.Version,
		Path:       name + "-" + v.Version + ".crate",
		StorageKey: cargopackage.BlobKey(reg.ID, v.ContentDigest),
	}
}

// HandleYank serves `cargo yank` — DELETE
// /cargo/{slug}/api/v1/crates/{crate}/{version}/yank.
//
// @Summary		cargo yank
// @Description	Marks a version yanked: it stays downloadable and listed in the index with
// @Description	yanked set, so existing lockfiles keep building. Not gated by the license.
// @Tags			cargo
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			crate	path	string	true	"Crate name"
// @Param			version	path	string	true	"Semver version"
// @Success		200	{object}	object	"{ok: true}"
// @Failure		404	{object}	object	"{errors: [{detail}]}: unknown registry or version"
// @Failure		405	{object}	object	"{errors: [{detail}]}: the registry is a mirror"
// @Router			/cargo/{slug}/api/v1/crates/{crate}/{version}/yank [delete]
func (e *Handler) HandleYank(c *gin.Context, crate, version string) {
	e.setYanked(c, crate, version, true)
}

// HandleUnyank serves `cargo yank --undo` — PUT
// /cargo/{slug}/api/v1/crates/{crate}/{version}/unyank.
//
// @Summary		cargo unyank
// @Tags			cargo
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			crate	path	string	true	"Crate name"
// @Param			version	path	string	true	"Semver version"
// @Success		200	{object}	object	"{ok: true}"
// @Failure		404	{object}	object	"{errors: [{detail}]}: unknown registry or version"
// @Failure		405	{object}	object	"{errors: [{detail}]}: the registry is a mirror"
// @Router			/cargo/{slug}/api/v1/crates/{crate}/{version}/unyank [put]
func (e *Handler) HandleUnyank(c *gin.Context, crate, version string) {
	e.setYanked(c, crate, version, false)
}

func (e *Handler) setYanked(c *gin.Context, crate, version string, yanked bool) {
	reg := api.RegistryFrom(c)
	if _, err := e.Store.SetYanked(c.Request.Context(), reg.TenantID, reg.ID, crate, version, yanked); err != nil {
		if errors.Is(err, cargopackage.ErrNotFound) {
			cargoError(c, http.StatusNotFound, "no such published version")
			return
		}
		slog.WarnContext(c.Request.Context(), "cargo yank/unyank failed", "crate", crate, "version", version, "yanked", yanked, "err", err)
		cargoError(c, http.StatusBadGateway, "yank/unyank failed")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// HandleOwnersGet serves `cargo owner --list` — GET
// /cargo/{slug}/api/v1/crates/{crate}/owners. kurra has no per-crate
// ownership model of its own (its RBAC already governs who may publish at
// all), so this always reports the calling principal's tenant as the crate's
// sole synthetic owner, without checking the crate actually exists.
//
// @Summary		cargo owner --list
// @Tags			cargo
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			crate	path	string	true	"Crate name"
// @Success		200	{object}	object	"{users: [{id, login, name}]}"
// @Router			/cargo/{slug}/api/v1/crates/{crate}/owners [get]
func (e *Handler) HandleOwnersGet(c *gin.Context, crate string) {
	tenantID := api.PrincipalFrom(c).TenantID
	c.JSON(http.StatusOK, gin.H{"users": []gin.H{
		{"id": 1, "login": tenantID, "name": "Tenant " + tenantID},
	}})
}

// HandleOwnersMutate serves `cargo owner --add`/`--remove` — PUT/DELETE
// /cargo/{slug}/api/v1/crates/{crate}/owners. A documented no-op, not a
// multi-owner model (see HandleOwnersGet): it always reports success so
// scripted `cargo owner` calls don't fail on exit code, but persists nothing.
//
// @Summary		cargo owner --add / --remove
// @Tags			cargo
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			crate	path	string	true	"Crate name"
// @Success		200	{object}	object	"{ok: true, msg}"
// @Router			/cargo/{slug}/api/v1/crates/{crate}/owners [put]
func (e *Handler) HandleOwnersMutate(c *gin.Context, crate string) {
	c.JSON(http.StatusOK, gin.H{
		"ok":  true,
		"msg": "kurra doesn't model per-crate ownership separately from tenant RBAC — this call is a no-op.",
	})
}
