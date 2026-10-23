package composerhosted

import (
	"archive/zip"
	"context"
	"crypto/sha1" //nolint:gosec // the dist shasum Composer verifies is a sha1, not a security boundary // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// uploadRetryAfter is the Retry-After (seconds) of an upload that found
// another upload of the same version in flight.
const uploadRetryAfter = "5"

// formAllowance bounds the upload's "version" field and the multipart framing.
const formAllowance int64 = 64 << 10

// maxComposerJSONBytes bounds the composer.json read out of a zip. Composer's
// own manifests are a few kilobytes; the limit stops a zip that claims a huge
// one.
const maxComposerJSONBytes = 1 << 20

// RegistryLookup finds a registry of a tenant by id (registries.Store). GetAny
// also finds a removed registry, for purging its content.
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
	GetAny(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// RegisterRoutes registers the admin-API endpoints for the packages of a
// hosted Composer registry: the upload, which Composer has no public write
// protocol for, the abandoned flag, and the removal, restore and purge of
// uploaded content.
func (e *Handler) RegisterRoutes(admin *gin.RouterGroup, regs RegistryLookup) {
	if regs == nil {
		return
	}
	packages := admin.Group("/tenants/:tenant_id/registries/:registry_id/composer-packages")
	// The composer:publish check is in the handlers, so a refused
	// attempt is audited with the registry it named.
	packages.POST("", e.uploadHandler(regs))
	packages.PUT("/:vendor/:name/abandoned", e.abandonHandler(regs))
	packages.DELETE("/:vendor/:name/abandoned", e.unabandonHandler(regs))
	e.registerAdminRoutes(packages, regs)
}

// uploadCall is one write request: it audits every refusal, so no attempt
// goes unrecorded.
type uploadCall struct {
	h         *Handler
	c         *gin.Context
	reg       registries.Registry
	principal auth.Principal
	// operation is what the request does, for the audit line.
	operation string
	// name and version are what the request named, once they have been read.
	name, version string
}

// refuse answers with the admin API's error shape and audits the attempt as
// having changed nothing.
func (u *uploadCall) refuse(status int, code, outcome, message string) {
	api.WriteError(u.c, status, code, message)
	u.h.report(u.c.Request.Context(), u.reg, u.principal, hosted.Event{
		Kind:    hosted.EventRefused,
		Name:    u.name,
		Version: u.version,
		Outcome: outcome,
		Detail:  "operation=" + strconv.Quote(u.operation) + " status=" + strconv.Itoa(status) + " reason=" + strconv.Quote(message),
	})
}

// invalid refuses a request whose content is not acceptable.
func (u *uploadCall) invalid(message string) {
	u.refuse(http.StatusBadRequest, api.CodeBadRequest, hosted.OutcomeRefused, message)
}

// conflict refuses a request that clashes with what the registry holds.
func (u *uploadCall) conflict(message string) {
	u.refuse(http.StatusConflict, api.CodeConflict, hosted.OutcomeConflict, message)
}

// failed refuses a request that hit an internal error: the cause is logged,
// and the client sees the generic message.
func (u *uploadCall) failed(err error, what string) {
	slog.ErrorContext(u.c.Request.Context(), what, "error", err)
	u.refuse(http.StatusInternalServerError, api.CodeInternalError, hosted.OutcomeFailed, "internal error")
}

// auditText bounds text the uploader supplied before it reaches the audit
// line.
func auditText(s string) string {
	const limit = 256
	if len(s) > limit {
		return s[:limit]
	}
	return s
}

// spooledZip is the package zip of an upload, streamed to a temporary file
// while it was hashed.
type spooledZip struct {
	file *os.File
	size int64

	sha256, sha1 string // hex digests of the zip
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
	tmp, err := os.CreateTemp("", "kurra-composer-upload-*.zip")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	z.file = tmp

	h256, h1 := sha256.New(), sha1.New() //nolint:gosec // see the sha1 import // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	sinks := []io.Writer{tmp}
	for _, h := range []hash.Hash{h256, h1} {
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
	return nil
}

// packageUpload is a parsed upload form: its "version" field and the "zip"
// file.
type packageUpload struct {
	version string
	zip     spooledZip
}

// readPackageUpload streams the multipart body, writing the "zip" file to a
// temporary file as it arrives (at most maxZip bytes) and holding at most
// formAllowance for everything else. Writes 413 (or 400) and returns false
// when it can't. The caller closes up.zip, also after a failure.
func readPackageUpload(u *uploadCall, maxZip int64, up *packageUpload) bool {
	c := u.c
	tooLarge := func() bool {
		u.refuse(http.StatusRequestEntityTooLarge, api.CodeBadRequest, hosted.OutcomeRefused, fmt.Sprintf("package zip too large: limit is %d bytes", maxZip))
		return false
	}
	badRequest := func(err error) bool {
		u.invalid(fmt.Sprintf("invalid multipart upload: %v", err))
		return false
	}
	bodyLimit := maxZip + formAllowance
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

		data, err := registry.ReadAllBounded(part, -1, formAllowance-formBytes)
		formBytes += int64(len(data))
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge()
		}
		if err != nil {
			return badRequest(err)
		}
		if part.FormName() == "version" && part.FileName() == "" && up.version == "" {
			up.version = strings.TrimSpace(string(data))
		}
	}
}

// hostedComposerRegistry loads the hosted Composer registry of the request,
// writing the error and returning false when there is none. includeRemoved
// also finds a removed registry, for purging.
func hostedComposerRegistry(c *gin.Context, regs RegistryLookup, includeRemoved bool) (registries.Registry, bool) {
	tenantID := c.Param("tenant_id")
	if !api.SameAdminTenant(c, tenantID) {
		return registries.Registry{}, false
	}
	id := c.Param("registry_id")
	if uuid.Validate(id) != nil {
		api.RegistryNotFound(c)
		return registries.Registry{}, false
	}
	lookup := regs.Get
	if includeRemoved {
		lookup = regs.GetAny
	}
	reg, err := lookup(c.Request.Context(), tenantID, id)
	if err != nil || reg.Ecosystem != ecosystem.Composer {
		if err != nil && !errors.Is(err, registries.ErrNotFound) {
			api.WriteInternalError(c, err, "composer registry lookup")
			return reg, false
		}
		api.RegistryNotFound(c)
		return reg, false
	}
	if reg.Kind != registries.KindHosted {
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry is a mirror; only hosted registries hold uploaded packages")
		return reg, false
	}
	return reg, true
}

// @Summary		Upload a Composer package to a hosted registry
// @Description	Requires the `composer:publish` permission on `tenant_id`, and a license
// @Description	that includes hosted registries for the organization. Every attempt, refused
// @Description	ones included, is audited. Multipart form: "version" (e.g. "1.2.3",
// @Description	"v1.2.3-beta1" or "dev-main"), "zip" (the package source, a zip with
// @Description	composer.json at its root or exactly one directory deep, the layout a GitHub
// @Description	archive download or `composer archive` produces). The composer.json must name
// @Description	the package as lowercase vendor/name and, when it carries a "version", that
// @Description	version must equal the form's. A release cannot be uploaded twice (not even
// @Description	as another spelling of it, such as v1.2.3 for 1.2.3), nor again after it was
// @Description	removed. A dev version (dev-main, 2.x-dev) is a branch and moves: uploading it
// @Description	again replaces the earlier upload, which stays downloadable by its reference
// @Description	for the registry's retention window so a composer.lock that pins it keeps
// @Description	installing. The response carries the upload's `reference`, the dist reference
// @Description	Composer records in the lock. With strict mode on (the default) the package's
// @Description	vendor must be covered by one of the registry's reservations, or the upload is
// @Description	a 403. The first upload of a name the tenant's hosted registries have not
// @Description	recorded is checked against the tenant's Composer mirrors: when one serves the
// @Description	package the upload is a 409, unless a `registries:admin` user recorded an
// @Description	override for the name. Once the version is stored the name is recorded as
// @Description	hosted, and the tenant's mirrors stop serving it.
// @Tags			publish
// @Accept			mpfd
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Hosted Composer registry ID"
// @Param			version			formData	string	true	"Composer version"
// @Param			zip				formData	file	true	"Package zip"
// @Success		201	{object}	UploadResponse
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid version or zip"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: missing the composer:publish permission, not licensed, or strict mode is on and no reservation covers the vendor"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: release already published or removed, upload in progress, the registry is a mirror, or the name is already served by a mirror of the tenant and has no override"
// @Failure		413	{object}	api.ErrorEnvelope	"package zip too large"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/composer-packages [post]
func (e *Handler) uploadHandler(regs RegistryLookup) gin.HandlerFunc {
	maxZip := e.maxZipBytes()
	return func(c *gin.Context) {
		reg, ok := hostedComposerRegistry(c, regs, false)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		u := &uploadCall{h: e, c: c, reg: reg, principal: principal, operation: "upload"}
		if !api.HasPermission(principal, rbac.PermissionComposerPublish) {
			u.refuse(http.StatusForbidden, api.CodeForbidden, hosted.OutcomeRefused, "this token lacks the "+string(rbac.PermissionComposerPublish)+" permission")
			return
		}
		licensed, err := e.Entitlement.HasFeature(c.Request.Context(), principal.OrganizationID, entitlement.FeatureHostedRegistry)
		if err != nil {
			u.failed(err, "entitlement lookup")
			return
		}
		if !licensed {
			u.refuse(http.StatusForbidden, api.CodeForbidden, hosted.OutcomeRefused, "hosted Composer package publishing is not licensed for this organization")
			return
		}

		var up packageUpload
		defer up.zip.close()
		if !readPackageUpload(u, maxZip, &up) {
			return
		}
		u.version = auditText(up.version)
		if up.version == "" {
			u.invalid("missing \"version\" form field")
			return
		}
		if up.zip.file == nil {
			u.invalid("missing \"zip\" form field")
			return
		}
		versionKey, dev, err := composerpackage.ParseVersion(up.version)
		if err != nil {
			u.invalid(fmt.Sprintf("invalid version: %v", err))
			return
		}

		composerJSON, err := extractComposerJSON(up.zip.file.Name())
		if err != nil {
			u.invalid(fmt.Sprintf("invalid package zip: %v", err))
			return
		}
		name, _ := composerJSON["name"].(string)
		u.name = auditText(name)
		vendor, pkgName, err := composerpackage.ParseName(name)
		if err != nil {
			u.invalid(fmt.Sprintf("composer.json \"name\" is invalid: %v", err))
			return
		}
		if declared, ok := composerJSON["version"].(string); ok {
			if declaredKey, _, err := composerpackage.ParseVersion(declared); err != nil || declaredKey != versionKey {
				u.invalid(fmt.Sprintf("composer.json declares version %q but the upload is for %q", declared, up.version))
				return
			}
		}

		// Checked once the zip has been read and validated, so the refusal
		// names the package the zip really holds.
		if !u.checkReserved(name) || !u.checkGuardrail(name) || !u.checkGovernance(name, up.version, up.zip.size, up.zip.sha256) {
			return
		}

		v := composerpackage.Version{
			Version:       up.version,
			VersionKey:    versionKey,
			Dev:           dev,
			ComposerJSON:  composerJSON,
			ContentDigest: up.zip.sha256,
			ContentSHA1:   up.zip.sha1,
			SizeBytes:     up.zip.size,
			PublishedBy:   principal.UserID,
		}
		art := zipArtifact(reg, name, up.version, v.ContentDigest)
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
			info := cache.BlobInfo{Size: up.zip.size, SHA256: up.zip.sha256, SHA1: up.zip.sha1}
			return e.Gateway.PutBlob(ctx, principal, art, f, info)
		}
		_, published, err := e.Store.PublishVersion(c.Request.Context(), reg.TenantID, reg.ID, vendor, pkgName, v, storeZip)
		switch {
		case err == nil:
		case errors.Is(err, composerpackage.ErrVersionExists):
			// A re-run of an upload heals a name whose recording failed.
			u.recordEverHosted(name)
			u.conflict("cannot publish over the previously published version")
			return
		case errors.Is(err, composerpackage.ErrVersionPending):
			c.Header("Retry-After", uploadRetryAfter)
			u.conflict("another upload of this version is in progress; retry shortly")
			return
		case errors.Is(err, composerpackage.ErrVersionRemoved):
			u.conflict("this version was removed and cannot be published again; publish a new version")
			return
		case errors.Is(err, composerpackage.ErrClaimLost):
			c.Header("Retry-After", uploadRetryAfter)
			u.conflict("the upload took too long and was abandoned; nothing was published, run it again")
			return
		case api.IsBucketNotConfigured(err):
			u.refuse(api.BucketNotConfiguredStatus, api.CodeBucketNotConfigured, hosted.OutcomeRefused, api.BucketNotConfiguredMessage)
			return
		default:
			slog.WarnContext(c.Request.Context(), "composer package upload failed", "package", name, "version", up.version, "err", err)
			u.failed(err, "publish composer package")
			return
		}

		u.recordEverHosted(name)
		detail := "sha256=" + up.zip.sha256 + " size=" + strconv.FormatInt(up.zip.size, 10) + " reference=" + published.Reference()
		if published.Supersedes != "" {
			detail += " supersedes=" + composerpackage.Reference(published.Supersedes)
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventPublish, Name: name, Version: up.version, Bytes: up.zip.size,
			Outcome: hosted.OutcomeSuccess, Detail: detail,
		})
		c.JSON(http.StatusCreated, UploadResponse{OK: true, Name: name, Version: up.version, Reference: published.Reference()})
	}
}

// UploadResponse is the body of a successful upload.
type UploadResponse struct {
	OK      bool   `json:"ok"`
	Name    string `json:"name"`
	Version string `json:"version"`
	// Reference identifies this upload: it is the dist reference of the
	// version's entry and part of its download URL.
	Reference string `json:"reference"`
} //@name ComposerUploadResponse

// extractComposerJSON reads the composer.json of the zip at path: the entry
// named composer.json at the zip root or exactly one directory deep (a GitHub
// archive download or `composer archive` wraps everything in one top-level
// directory; a Satis-style flat zip has it at the root), the shallowest if
// there are several. At most maxComposerJSONBytes of it are read.
func extractComposerJSON(path string) (map[string]any, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("open zip: %w", err)
	}
	defer func() { _ = zr.Close() }()

	var best *zip.File
	bestDepth := -1
	for _, f := range zr.File {
		name := strings.TrimSuffix(f.Name, "/")
		if f.FileInfo().IsDir() || (name != "composer.json" && !strings.HasSuffix(name, "/composer.json")) {
			continue
		}
		depth := strings.Count(name, "/")
		if depth > 1 {
			continue // deeper than one directory down: not the package's own manifest
		}
		if best == nil || depth < bestDepth {
			best, bestDepth = f, depth
		}
	}
	if best == nil {
		return nil, errors.New("no composer.json found at the zip root or one directory deep")
	}

	rc, err := best.Open()
	if err != nil {
		return nil, fmt.Errorf("open composer.json: %w", err)
	}
	defer func() { _ = rc.Close() }()

	content, err := registry.ReadAllBounded(rc, -1, maxComposerJSONBytes)
	if errors.Is(err, registry.ErrTooLarge) {
		return nil, fmt.Errorf("composer.json is larger than %d bytes", maxComposerJSONBytes)
	}
	if err != nil {
		return nil, fmt.Errorf("read composer.json: %w", err)
	}

	var doc map[string]any
	if err := json.Unmarshal(content, &doc); err != nil {
		return nil, fmt.Errorf("parse composer.json: %w", err)
	}
	if doc == nil {
		return nil, errors.New("composer.json is not a JSON object")
	}
	return doc, nil
}
