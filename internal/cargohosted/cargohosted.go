// Package cargohosted implements api.CargoHosted — a tenant's own
// published Cargo crates, kurra's origin (not a mirror of
// index.crates.io) for that crate name. See kurra's docs/cargo/README.md
// for the tenant-published-vs-mirror split this makes on every request.
package cargohosted

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/usage"
)

// cargoPublishedEcosystem scopes a tenant's own published crates' storage
// keys away from the index.crates.io mirror's ("cargo"), even though
// content-addressing alone would usually be enough.
const cargoPublishedEcosystem = "cargo-published"

// Handler implements api.CargoHosted against a Store, Gateway (for .crate
// storage), and Usage (for metering).
type Handler struct {
	Store   cargopackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates publishing behind entitlement.FeatureHostedRegistry
	// — see requireHostedLicensed. Reads, yank, unyank and the owners
	// endpoints are never gated, so a lapsed organization keeps serving
	// and can still yank. Required: a nil Entitlement is a caller bug, not
	// "unlicensed."
	Entitlement entitlement.Checker
	// MaxPublishBytes caps an uploaded .crate; 0 means
	// config.DefaultCargoMaxPublishBytes.
	MaxPublishBytes int64
}

// cargoMaxMetadataBytes bounds the publish metadata JSON, which carries the
// crate's README text. UNVERIFIED against crates.io.
const cargoMaxMetadataBytes int64 = 8 << 20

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
// (`{"errors":[{"detail":"..."}]}`) — unlike npm/Maven/NuGet's plain-text
// errors, Cargo's real registry API always responds with this JSON
// shape, and `cargo` itself parses `errors[].detail` to show the user a
// real message rather than a raw HTTP status.
func cargoError(c *gin.Context, status int, detail string) {
	c.JSON(status, gin.H{"errors": []gin.H{{"detail": detail}}})
}

// ServeIndex tries to serve name's sparse-index document from a tenant's
// own published crate; reports false (caller falls through to the
// mirror) if none exists by this name. Server-built from Store rows on
// every read — same posture as npm's packument and Maven's
// maven-metadata.xml — rather than a literal stored/appended index file.
func (e *Handler) ServeIndex(c *gin.Context, principal auth.Principal, name string) bool {
	versions, err := e.Store.ListVersions(c.Request.Context(), principal.TenantID, name)
	switch {
	case err == nil:
		var buf bytes.Buffer
		for _, v := range versions {
			line, err := json.Marshal(cargoIndexLine(name, v))
			if err != nil {
				slog.WarnContext(c.Request.Context(), "cargo index line encode failed", "name", name, "version", v.Version, "err", err)
				continue
			}
			buf.Write(line)
			buf.WriteByte('\n')
		}
		c.Data(http.StatusOK, "text/plain; charset=utf-8", buf.Bytes())
		return true
	case errors.Is(err, cargopackage.ErrNotFound):
		return false
	default:
		slog.WarnContext(c.Request.Context(), "cargo published-package lookup failed", "name", name, "err", err)
		return false
	}
}

// cargoIndexLine builds one sparse-index NDJSON line for v — the fields
// a real `cargo` client's dependency resolver actually reads. "deps"'s
// per-dependency objects are remapped from the publish payload's own
// "version_req" key to the index format's "req" (see
// cargoRemapDepsForIndex's doc) — Cargo genuinely uses different key
// names for the same concept in the two documents. A dependency renamed
// via `package = "..."` has its name/package pair swapped to the index's
// convention, see cargoRemapDepsForIndex.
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
	if f2, ok := v.Metadata["features2"]; ok {
		line["features2"] = f2
		line["v"] = 2
	}
	return line
}

// cargoRemapDepsForIndex renames each dependency object's "version_req"
// key (the publish payload's own convention) to "req" (the sparse
// index's) — see cargoIndexLine's doc. Anything not shaped as
// []any/map[string]any (a malformed or absent "deps") is returned as an
// empty list rather than propagating garbage into a served index line.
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
		// Publish: name = real package, explicit_name_in_toml = rename.
		// Index: name = the Cargo.toml name, package = the real package.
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

// ServeDownload tries to serve name's version .crate from a tenant's own
// published crate; reports false if no file was published at this exact
// (name, version).
func (e *Handler) ServeDownload(c *gin.Context, principal auth.Principal, name, version string) bool {
	ctx := c.Request.Context()

	_, err := e.Store.GetVersion(ctx, principal.TenantID, name, version)
	switch {
	case err == nil:
		art := registry.Artifact{Ecosystem: cargoPublishedEcosystem, Name: name, Version: version, Path: name + "-" + version + ".crate"}
		rc, err := e.Gateway.GetDirect(ctx, principal, art)
		if err != nil {
			c.String(http.StatusNotFound, "crate not found")
			return true
		}
		defer func() { _ = rc.Close() }()

		n, copyErr := io.Copy(c.Writer, rc)
		if copyErr != nil {
			slog.WarnContext(ctx, "cargo published crate copy interrupted", "name", name, "version", version, "err", copyErr)
		}
		if err := e.Usage.RecordRequest(ctx, principal.TenantID, cargoPublishedEcosystem, n, true); err != nil {
			slog.WarnContext(ctx, "usage record failed", "err", err)
		}
		return true
	case errors.Is(err, cargopackage.ErrNotFound):
		return false
	default:
		slog.WarnContext(ctx, "cargo published-package lookup failed", "name", name, "version", version, "err", err)
		return false
	}
}

// publishMetadata is the JSON object cargo publish sends as the first
// framed block of PUT /api/v1/crates/new's body — see
// https://doc.rust-lang.org/cargo/reference/registry-web-api.html#publish.
// Only the two fields kurra actually needs to route/validate the request
// are named explicitly; everything else round-trips through rawMetadata
// (below) into Version.Metadata verbatim.
type publishMetadata struct {
	Name    string `json:"name"`
	Version string `json:"vers"`
}

// HandlePublish serves `cargo publish` — PUT /api/v1/crates/new, body:
// <u32 LE metadata length><metadata JSON><u32 LE .crate length><.crate
// bytes>. cksum is never read from the metadata JSON (it isn't part of
// the publish payload's own schema to begin with — only the resulting
// index line has one) — always computed here from the uploaded .crate's
// actual bytes, so a client can never assert its own checksum.
//
// @Summary		cargo publish
// @Description	<u32 LE metadata length><metadata JSON><u32 LE .crate length><.crate bytes>.
// @Tags			cargo
// @Security		BearerAuth
// @Success		200	{object}	object	"{warnings: {...}}"
// @Failure		400	{object}	object	"{errors: [{detail}]}"
// @Failure		403	{object}	object	"{errors: [{detail}]}: not licensed"
// @Failure		409	{object}	object	"{errors: [{detail}]}: version already published"
// @Router			/cargo/api/v1/crates/new [put]
func (e *Handler) HandlePublish(c *gin.Context) {
	if !e.requireHostedLicensed(c) {
		return
	}

	maxCrate := e.maxCrateBytes()
	// Two u32 length prefixes frame the metadata and the .crate.
	body, err := registry.ReadAllBounded(c.Request.Body, c.Request.ContentLength, 8+cargoMaxMetadataBytes+maxCrate)
	if errors.Is(err, registry.ErrTooLarge) {
		cargoError(c, http.StatusRequestEntityTooLarge, fmt.Sprintf("max upload size is: %d", maxCrate))
		return
	}
	if err != nil {
		cargoError(c, http.StatusBadRequest, fmt.Sprintf("read body: %v", err))
		return
	}

	metaJSON, crateBytes, err := parsePublishBody(body, cargoMaxMetadataBytes, maxCrate)
	if errors.Is(err, registry.ErrTooLarge) {
		cargoError(c, http.StatusRequestEntityTooLarge, err.Error())
		return
	}
	if err != nil {
		cargoError(c, http.StatusBadRequest, fmt.Sprintf("invalid publish payload: %v", err))
		return
	}

	var meta publishMetadata
	if err := json.Unmarshal(metaJSON, &meta); err != nil {
		cargoError(c, http.StatusBadRequest, fmt.Sprintf("invalid metadata JSON: %v", err))
		return
	}
	if meta.Name == "" || meta.Version == "" {
		cargoError(c, http.StatusBadRequest, "metadata missing name or vers")
		return
	}
	if registry.HasPathTraversalSegment(meta.Name) || registry.HasPathTraversalSegment(meta.Version) {
		cargoError(c, http.StatusBadRequest, "invalid name or vers")
		return
	}

	var rawMetadata map[string]any
	if err := json.Unmarshal(metaJSON, &rawMetadata); err != nil {
		cargoError(c, http.StatusBadRequest, fmt.Sprintf("invalid metadata JSON: %v", err))
		return
	}
	delete(rawMetadata, "cksum") // not a real field of this payload, but strip defensively — never trusted either way

	sum := sha256.Sum256(crateBytes)
	principal := api.PrincipalFrom(c)
	filename := meta.Name + "-" + meta.Version + ".crate"
	art := registry.Artifact{Ecosystem: cargoPublishedEcosystem, Name: meta.Name, Version: meta.Version, Path: filename}

	v := cargopackage.Version{
		Version:       meta.Version,
		Metadata:      rawMetadata,
		ContentDigest: hex.EncodeToString(sum[:]),
		SizeBytes:     int64(len(crateBytes)),
	}
	// The version row is the claim: the .crate is written
	// only once it's held, so a duplicate gets 409 before touching storage
	// and nothing here ever deletes a key another publish owns.
	// PutFromBytes overwrites any orphan of an earlier failed attempt and
	// records the catalog row the console's package-detail page reads.
	storeCrate := func(ctx context.Context) error {
		return e.Gateway.PutFromBytes(ctx, principal, art, crateBytes)
	}
	if _, _, err := e.Store.PublishVersion(c.Request.Context(), principal.TenantID, meta.Name, v, storeCrate); err != nil {
		if errors.Is(err, cargopackage.ErrVersionExists) {
			cargoError(c, http.StatusConflict, "cannot publish over the previously published version")
			return
		}
		if api.IsBucketNotConfigured(err) {
			cargoError(c, api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
			return
		}
		slog.WarnContext(c.Request.Context(), "cargo publish failed", "name", meta.Name, "version", meta.Version, "err", err)
		cargoError(c, http.StatusBadGateway, "publish failed")
		return
	}

	c.JSON(http.StatusOK, gin.H{"warnings": gin.H{"invalid_categories": []string{}, "invalid_badges": []string{}, "other": []string{}}})
}

// parsePublishBody splits cargo publish's binary framing:
// <u32 LE metadata length><metadata JSON><u32 LE .crate length><.crate
// bytes> — see the Cargo Book's registry-web-api.html#publish. Each
// length is checked against its limit and the bytes left before use, and
// the parts are sub-slices of body, so a forged prefix never allocates.
func parsePublishBody(body []byte, maxMeta, maxCrate int64) (metaJSON, crateBytes []byte, err error) {
	rest := body
	metaJSON, rest, err = cutFramed(rest, "metadata", maxMeta)
	if err != nil {
		return nil, nil, err
	}
	crateBytes, _, err = cutFramed(rest, "crate", maxCrate)
	if err != nil {
		return nil, nil, err
	}
	return metaJSON, crateBytes, nil
}

// cutFramed reads one <u32 LE length><bytes> frame off the front of b.
func cutFramed(b []byte, what string, limit int64) (frame, rest []byte, err error) {
	if len(b) < 4 {
		return nil, nil, fmt.Errorf("read %s length: %w", what, io.ErrUnexpectedEOF)
	}
	n := int64(binary.LittleEndian.Uint32(b))
	b = b[4:]
	if n > limit {
		return nil, nil, fmt.Errorf("%w: %s length %d exceeds %d", registry.ErrTooLarge, what, n, limit)
	}
	if n > int64(len(b)) {
		return nil, nil, fmt.Errorf("read %s: length %d but %d bytes remain: %w", what, n, len(b), io.ErrUnexpectedEOF)
	}
	return b[:n:n], b[n:], nil
}

// HandleYank serves `cargo yank` — DELETE
// /api/v1/crates/{crate}/{version}/yank.
//
// @Summary		cargo yank
// @Tags			cargo
// @Security		BearerAuth
// @Param			crate	path	string	true	"Crate name"
// @Param			version	path	string	true	"Semver version"
// @Success		200	{object}	object	"{ok: true}"
// @Router			/cargo/api/v1/crates/{crate}/{version}/yank [delete]
func (e *Handler) HandleYank(c *gin.Context, crate, version string) {
	e.setYanked(c, crate, version, true)
}

// HandleUnyank serves `cargo unyank` — PUT
// /api/v1/crates/{crate}/{version}/unyank.
//
// @Summary		cargo unyank
// @Tags			cargo
// @Security		BearerAuth
// @Param			crate	path	string	true	"Crate name"
// @Param			version	path	string	true	"Semver version"
// @Success		200	{object}	object	"{ok: true}"
// @Router			/cargo/api/v1/crates/{crate}/{version}/unyank [put]
func (e *Handler) HandleUnyank(c *gin.Context, crate, version string) {
	e.setYanked(c, crate, version, false)
}

func (e *Handler) setYanked(c *gin.Context, crate, version string, yanked bool) {
	principal := api.PrincipalFrom(c)
	if _, err := e.Store.SetYanked(c.Request.Context(), principal.TenantID, crate, version, yanked); err != nil {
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
// /api/v1/crates/{crate}/owners. kurra has no per-crate ownership model
// of its own (its RBAC already governs who may publish at all), so
// this always reports the calling principal's tenant as the crate's
// sole synthetic owner, without checking the crate actually exists —
// same "don't invent state we don't track" posture as HandleOwnersMutate.
//
// @Summary		cargo owner --list
// @Tags			cargo
// @Security		BearerAuth
// @Param			crate	path	string	true	"Crate name"
// @Success		200	{object}	object	"{users: [{id, login, name}]}"
// @Router			/cargo/api/v1/crates/{crate}/owners [get]
func (e *Handler) HandleOwnersGet(c *gin.Context, crate string) {
	tenantID := api.PrincipalFrom(c).TenantID
	c.JSON(http.StatusOK, gin.H{"users": []gin.H{
		{"id": 1, "login": tenantID, "name": "Tenant " + tenantID},
	}})
}

// HandleOwnersMutate serves `cargo owner --add`/`--remove` — PUT/DELETE
// /api/v1/crates/{crate}/owners. A documented no-op stub, not a real
// multi-owner model (see HandleOwnersGet's doc) — always reports success
// so scripted `cargo owner` calls don't fail on exit code, but doesn't
// persist anything.
//
// @Summary		cargo owner --add / --remove
// @Tags			cargo
// @Security		BearerAuth
// @Param			crate	path	string	true	"Crate name"
// @Success		200	{object}	object	"{ok: true, msg}"
// @Router			/cargo/api/v1/crates/{crate}/owners [put]
func (e *Handler) HandleOwnersMutate(c *gin.Context, crate string) {
	c.JSON(http.StatusOK, gin.H{
		"ok":  true,
		"msg": "kurra doesn't model per-crate ownership separately from tenant RBAC — this call is a no-op.",
	})
}
