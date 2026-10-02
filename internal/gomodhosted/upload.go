package gomodhosted

import (
	"context"
	"crypto/sha1" //nolint:gosec // catalog checksum display parity, not a security boundary // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
	"golang.org/x/mod/zip"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// uploadRetryAfter is the Retry-After (seconds) of an upload that found
// another upload of the same version in flight.
const uploadRetryAfter = "5"

// RegistryLookup finds a registry of a tenant by id (registries.Store).
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// RegisterRoutes registers the admin-API upload endpoint for the modules of a
// hosted Go registry: GOPROXY has no public write protocol to mimic.
func (e *Handler) RegisterRoutes(admin *gin.RouterGroup, regs RegistryLookup) {
	if regs == nil {
		return
	}
	modules := admin.Group("/tenants/:tenant_id/registries/:registry_id/go-modules")
	modules.POST("",
		api.RequireAdminPermission(rbac.PermissionGoModulesWrite),
		e.uploadHandler(regs))
}

// goFormAllowance bounds the upload's "module" and "version" fields and the
// multipart framing.
const goFormAllowance int64 = 64 << 10

// spooledZip is the module zip of an upload, streamed to a temporary file
// while it was hashed.
type spooledZip struct {
	file *os.File
	size int64

	sha256, sha1 string // hex digests of the zip
	sri          string // sha512 as "sha512-<base64>"
}

// close removes the temporary file.
func (z *spooledZip) close() {
	if z.file != nil {
		_ = z.file.Close()
		_ = os.Remove(z.file.Name())
	}
}

// spool copies r into a temporary file, hashing as it goes. The caller closes
// the spooledZip, also after an error.
func (z *spooledZip) spool(r io.Reader) error {
	if z.file != nil {
		return errors.New("more than one zip part")
	}
	tmp, err := os.CreateTemp("", "kurra-gomod-upload-*.zip")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	z.file = tmp

	h256, h1, h512 := sha256.New(), sha1.New(), sha512.New() //nolint:gosec // see the sha1 import
	sinks := []io.Writer{tmp}
	for _, h := range []hash.Hash{h256, h1, h512} {
		sinks = append(sinks, h)
	}
	n, err := io.Copy(io.MultiWriter(sinks...), r)
	if err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	z.size = n
	z.sha256, z.sha1 = hex.EncodeToString(h256.Sum(nil)), hex.EncodeToString(h1.Sum(nil))
	z.sri = "sha512-" + base64.StdEncoding.EncodeToString(h512.Sum(nil))
	return nil
}

// moduleUpload is a parsed upload form: its "module" and "version" fields and
// the "zip" file.
type moduleUpload struct {
	modulePath, version string
	zip                 spooledZip
}

// readModuleUpload streams the multipart body, writing the "zip" file to a
// temporary file as it arrives (at most maxZip bytes) and holding at most
// goFormAllowance for everything else. Writes 413 (or 400) and returns false
// when it can't. The caller closes up.zip, also after a failure.
func readModuleUpload(c *gin.Context, maxZip int64, up *moduleUpload) bool {
	tooLarge := func() bool {
		api.WriteError(c, http.StatusRequestEntityTooLarge, api.CodeBadRequest, fmt.Sprintf("module zip too large: limit is %d bytes", maxZip))
		return false
	}
	badRequest := func(err error) bool {
		api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("invalid multipart upload: %v", err))
		return false
	}
	bodyLimit := maxZip + goFormAllowance
	if c.Request.ContentLength > bodyLimit {
		return tooLarge()
	}
	c.Request.Body = io.NopCloser(registry.NewBoundedReader(c.Request.Body, bodyLimit))
	mr, err := c.Request.MultipartReader()
	if err != nil {
		return badRequest(err)
	}

	haveZip := false
	formBytes := int64(0)
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return true
		}
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge()
		}
		if err != nil {
			return badRequest(err)
		}

		if part.FormName() == "zip" && part.FileName() != "" && !haveZip {
			haveZip = true
			err = up.zip.spool(registry.NewBoundedReader(part, maxZip))
			if errors.Is(err, registry.ErrTooLarge) {
				return tooLarge()
			}
			if err != nil {
				return badRequest(err)
			}
			continue
		}

		data, err := registry.ReadAllBounded(part, -1, goFormAllowance-formBytes)
		formBytes += int64(len(data))
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge()
		}
		if err != nil {
			return badRequest(err)
		}
		switch {
		case part.FileName() != "":
		case part.FormName() == "module" && up.modulePath == "":
			up.modulePath = string(data)
		case part.FormName() == "version" && up.version == "":
			up.version = string(data)
		}
	}
}

// hostedGoRegistry loads the hosted Go registry of the request, writing the
// error and returning false when there is none.
func hostedGoRegistry(c *gin.Context, regs RegistryLookup) (registries.Registry, bool) {
	tenantID := c.Param("tenant_id")
	if !api.SameAdminTenant(c, tenantID) {
		return registries.Registry{}, false
	}
	id := c.Param("registry_id")
	if uuid.Validate(id) != nil {
		api.RegistryNotFound(c)
		return registries.Registry{}, false
	}
	reg, err := regs.Get(c.Request.Context(), tenantID, id)
	if err != nil || reg.Ecosystem != registries.Go {
		if err != nil && !errors.Is(err, registries.ErrNotFound) {
			api.WriteInternalError(c, err, "go registry lookup")
			return reg, false
		}
		api.RegistryNotFound(c)
		return reg, false
	}
	if reg.Kind != registries.KindHosted {
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry is a mirror; modules can only be uploaded to a hosted registry")
		return reg, false
	}
	return reg, true
}

// @Summary		Upload a Go module to a hosted registry
// @Description	Requires the `admin` role on `tenant_id`, and a license that includes hosted
// @Description	registries for the organization. Multipart form: "module" (the module path,
// @Description	unescaped, e.g. "example.com/acme/foo"), "version" (canonical, e.g. "v1.0.0" or
// @Description	"v2.0.0+incompatible"), "zip" (the module source zip, following the standard Go
// @Description	module zip layout: files rooted under "<module>@<version>/"). The module path and
// @Description	version must be valid for each other, the zip must pass the checks `go` itself
// @Description	applies (size limits, no symlinks, no nested modules), and its go.mod must
// @Description	declare the module path; a +incompatible version may omit go.mod. A version
// @Description	cannot be uploaded twice, nor again after it was removed.
// @Tags			publish
// @Accept			mpfd
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Hosted Go registry ID"
// @Param			module			formData	string	true	"Module path"
// @Param			version			formData	string	true	"Canonical version"
// @Param			zip				formData	file	true	"Module zip"
// @Success		201	{object}	object	"{ok: true, module, version}"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid module/version/zip"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: not licensed"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: version already published or removed, upload in progress, or the registry is a mirror"
// @Failure		413	{object}	api.ErrorEnvelope	"module zip too large"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/go-modules [post]
func (e *Handler) uploadHandler(regs RegistryLookup) gin.HandlerFunc {
	maxZip := e.maxZipBytes()
	return func(c *gin.Context) {
		reg, ok := hostedGoRegistry(c, regs)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		licensed, err := e.Entitlement.HasFeature(c.Request.Context(), principal.OrganizationID, entitlement.FeatureHostedRegistry)
		if err != nil {
			api.WriteInternalError(c, err, "entitlement lookup")
			return
		}
		if !licensed {
			api.WriteError(c, http.StatusForbidden, api.CodeForbidden, "hosted Go module publishing is not licensed for this organization")
			return
		}

		var up moduleUpload
		defer up.zip.close()
		if !readModuleUpload(c, maxZip, &up) {
			return
		}
		modulePath, version := up.modulePath, up.version
		if err := module.Check(modulePath, version); err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("invalid module/version: %v", err))
			return
		}
		if canon := module.CanonicalVersion(version); canon != version {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("invalid module/version: version must be canonical, use %q", canon))
			return
		}
		if strings.HasSuffix(version, "+incompatible") && (semver.Major(version) == "v0" || semver.Major(version) == "v1") {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "invalid module/version: +incompatible only applies to v2 and later")
			return
		}
		versionKey, err := gomodpackage.VersionKey(version)
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("invalid module/version: %v", err))
			return
		}
		escapedModule, err := module.EscapePath(modulePath)
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("escape module path: %v", err))
			return
		}
		if up.zip.file == nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "missing \"zip\" form field")
			return
		}

		goModContent, err := validateZip(up.zip.file.Name(), modulePath, version)
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("invalid module zip: %v", err))
			return
		}

		v := gomodpackage.Version{
			Version:       version,
			VersionKey:    versionKey,
			GoModContent:  goModContent,
			ContentDigest: up.zip.sha256,
			SizeBytes:     up.zip.size,
			PublishedBy:   principal.UserID,
		}
		art := zipArtifact(reg, escapedModule, version, v.ContentDigest)
		// The pending version row is the claim: the zip is written only once
		// it is held, so a duplicate is refused before touching storage. The
		// write holds no transaction or lock. PutBlob leaves an existing
		// object at the content-addressed key alone and never deletes it on
		// failure, because another version with the same bytes may rely on it.
		storeZip := func(ctx context.Context) error {
			f, err := os.Open(up.zip.file.Name())
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			info := cache.BlobInfo{Size: up.zip.size, SHA256: up.zip.sha256, SHA1: up.zip.sha1, SRI: up.zip.sri}
			return e.Gateway.PutBlob(ctx, principal, art, f, info)
		}
		_, _, err = e.Store.PublishVersion(c.Request.Context(), reg.TenantID, reg.ID, escapedModule, v, storeZip)
		switch {
		case err == nil:
		case errors.Is(err, gomodpackage.ErrVersionExists):
			api.WriteError(c, http.StatusConflict, api.CodeConflict, "cannot publish over the previously published version")
			return
		case errors.Is(err, gomodpackage.ErrVersionPending):
			c.Header("Retry-After", uploadRetryAfter)
			api.WriteError(c, http.StatusConflict, api.CodeConflict, "another upload of this version is in progress; retry shortly")
			return
		case errors.Is(err, gomodpackage.ErrVersionRemoved):
			api.WriteError(c, http.StatusConflict, api.CodeConflict, "this version was removed and cannot be published again; publish a new version")
			return
		case errors.Is(err, gomodpackage.ErrClaimLost):
			c.Header("Retry-After", uploadRetryAfter)
			api.WriteError(c, http.StatusConflict, api.CodeConflict, "the upload took too long and was abandoned; nothing was published, run it again")
			return
		case api.IsBucketNotConfigured(err):
			api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeConflict, api.BucketNotConfiguredMessage)
			return
		default:
			slog.WarnContext(c.Request.Context(), "go module upload failed", "module", modulePath, "version", version, "err", err)
			api.WriteInternalError(c, err, "publish go module")
			return
		}

		c.JSON(http.StatusCreated, gin.H{"ok": true, "module": modulePath, "version": version})
	}
}

// validateZip checks the spooled zip at path against golang.org/x/mod/zip's
// own module-zip rules (the "<module>@<version>/" path prefix, size limits,
// no symlinks, no nested modules, ...) and returns the text the version's
// .mod is served with (see goModFor).
func validateZip(path, modulePath, version string) (string, error) {
	checked, err := zip.CheckZip(module.Version{Path: modulePath, Version: version}, path)
	if err != nil {
		return "", err
	}
	if err := checked.Err(); err != nil {
		return "", err
	}
	return goModFor(path, modulePath, version)
}
