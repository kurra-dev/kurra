// Package terraformhosted serves a tenant's own uploaded Terraform
// modules, kurra's origin (not a mirror of registry.terraform.io) for that
// namespace/name/system. Handler satisfies api.TerraformModuleHosted.
// Unlike npm, PyPI or Cargo, there's no public write protocol to
// implement: the module registry protocol is read-only by spec (as with
// Go modules), so the write side (RegisterRoutes) is an /api/v1 admin
// endpoint, not an ecosystem route. See docs/terraform/README.md.
package terraformhosted

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registry"
	tfregistry "github.com/kurra-dev/kurra/internal/registry/terraform"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// terraformModulePublishedEcosystem scopes a tenant's own uploaded
// modules' storage keys away from the registry.terraform.io mirror's
// ("terraform"), so the two never share a key even by accident.
const terraformModulePublishedEcosystem = "terraform-modules-published"

// terraformModuleNamePattern is the Terraform Registry Protocol's own
// namespace/name/provider-name grammar — applied to namespace, name, and
// system below since all three are joined with "/" into
// registry.Artifact.Name (which, like Version, becomes a storage-key
// segment CacheKey never strips ".." or "/" from): a value containing
// either would let the upload escape the intended
// "<namespace>/<name>/<system>" storage-key shape.
var terraformModuleNamePattern = regexp.MustCompile(`^[0-9A-Za-z_-]+$`)

// terraformModuleVersionPattern is deliberately looser than strict
// semver (some real modules use non-semver version strings) while still
// rejecting "/" and "..".
var terraformModuleVersionPattern = regexp.MustCompile(`^[0-9A-Za-z._-]+$`)

// PublishedModuleMarkerPrefix marks the "upstream URL" ServeDownloadMeta
// signs for a tenant's own uploaded module — there's no real upstream
// URL to sign (kurra is the origin), so this stands in for one,
// prefixing the module's own coordinates. Reusing
// tfregistry.EncodeUpstreamURL/DecodeUpstreamURL this way still gets the
// real security a mirror archive URL gets — signed, tenant-bound, short-
// lived — rather than inventing a weaker, unauthenticated shortcut;
// terraformModuleArchiveHandler recognizes this prefix after decoding
// {enc} exactly the same way it decodes a real mirror token, and routes
// to ServeArchive instead of the mirror's own upstream fetch.
const PublishedModuleMarkerPrefix = "kurra-published-module:"

// Handler serves hosted Terraform modules from a Store, a Gateway (for
// archive storage) and Usage (for metering).
type Handler struct {
	Store   terraformpackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates the admin upload route (see RegisterRoutes)
	// behind entitlement.FeatureHostedRegistry. Reads never check it, so a
	// lapsed organization keeps serving what it uploaded. Required: a nil
	// Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// MaxUploadBytes caps the module archive; 0 means
	// config.DefaultTerraformModuleMaxUploadBytes.
	MaxUploadBytes int64
}

var _ api.TerraformModuleHosted = (*Handler)(nil)

// ServeVersions tries to build a tenant's own uploaded module's versions
// document; reports false (caller falls through to the mirror) if none
// exists by this namespace/name/system. Server-built from Store rows —
// same posture as every other ecosystem's metadata document here.
func (e *Handler) ServeVersions(c *gin.Context, principal auth.Principal, namespace, name, system string) bool {
	versions, err := e.Store.ListVersions(c.Request.Context(), principal.TenantID, namespace, name, system)
	switch {
	case err == nil:
		entries := make([]gin.H, len(versions))
		for i, v := range versions {
			entries[i] = gin.H{"version": v.Version}
		}
		c.JSON(http.StatusOK, gin.H{"modules": []gin.H{{"versions": entries}}})
		return true
	case errors.Is(err, terraformpackage.ErrNotFound):
		return false
	default:
		slog.WarnContext(c.Request.Context(), "terraform published-module lookup failed", "namespace", namespace, "name", name, "system", system, "err", err)
		return false
	}
}

// ServeDownloadMeta tries to serve the download-metadata 204 +
// X-Terraform-Get response for a tenant's own uploaded module version;
// reports false if no such version was uploaded. Points at kurra's own
// archive route with a real signed/expiring/tenant-bound token — see
// PublishedModuleMarkerPrefix's doc for why this is safe despite there
// being no real upstream URL to sign.
func (e *Handler) ServeDownloadMeta(c *gin.Context, principal auth.Principal, namespace, name, system, version string) bool {
	_, err := e.Store.GetVersion(c.Request.Context(), principal.TenantID, namespace, name, system, version)
	switch {
	case err == nil:
		marker := PublishedModuleMarkerPrefix + namespace + "/" + name + "/" + system + "/" + version
		enc := tfregistry.EncodeUpstreamURL(marker, principal.TenantID)
		archivePath := fmt.Sprintf("/terraform/modules/v1/archive/%s/%s/%s/%s/%s?archive=tar.gz", namespace, name, system, version, enc)
		c.Header("X-Terraform-Get", api.SelfBaseURL(c)+archivePath)
		c.AbortWithStatus(http.StatusNoContent)
		return true
	case errors.Is(err, terraformpackage.ErrNotFound):
		return false
	default:
		slog.WarnContext(c.Request.Context(), "terraform published-module lookup failed", "namespace", namespace, "name", name, "system", system, "version", version, "err", err)
		return false
	}
}

// ServeArchive serves a tenant's own uploaded module's archive — the
// PublishedModuleMarkerPrefix case internal/api/terraform.go's own
// archive handler recognizes after decoding {enc}, before falling
// through to the mirror's own upstream fetch.
func (e *Handler) ServeArchive(c *gin.Context, principal auth.Principal, namespace, name, system, version string) bool {
	ctx := c.Request.Context()

	_, err := e.Store.GetVersion(ctx, principal.TenantID, namespace, name, system, version)
	switch {
	case err == nil:
		art := registry.Artifact{Ecosystem: terraformModulePublishedEcosystem, Name: namespace + "/" + name + "/" + system, Version: version, Path: "archive.tar.gz"}
		rc, err := e.Gateway.GetDirect(ctx, principal, art)
		if err != nil {
			c.String(http.StatusNotFound, "module archive not found")
			return true
		}
		defer func() { _ = rc.Close() }()

		n, copyErr := io.Copy(c.Writer, rc)
		if copyErr != nil {
			slog.WarnContext(ctx, "terraform published module archive copy interrupted", "namespace", namespace, "name", name, "system", system, "version", version, "err", copyErr)
		}
		if err := e.Usage.RecordRequest(ctx, principal.TenantID, terraformModulePublishedEcosystem, n, true); err != nil {
			slog.WarnContext(ctx, "usage record failed", "err", err)
		}
		return true
	case errors.Is(err, terraformpackage.ErrNotFound):
		return false
	default:
		slog.WarnContext(ctx, "terraform published-module lookup failed", "namespace", namespace, "name", name, "system", system, "version", version, "err", err)
		return false
	}
}

// RegisterRoutes registers the admin-API upload endpoint for a tenant's
// own Terraform modules. The module registry protocol has no public write
// API to mimic; see the package doc.
func (e *Handler) RegisterRoutes(admin *gin.RouterGroup) {
	maxUploadBytes := e.MaxUploadBytes
	if maxUploadBytes <= 0 {
		maxUploadBytes = config.DefaultTerraformModuleMaxUploadBytes
	}
	modules := admin.Group("/tenants/:tenant_id/terraform-modules")
	modules.POST("",
		api.RequireAdminPermission(rbac.PermissionTerraformModulesWrite),
		uploadHandler(e.Store, e.Gateway, e.Entitlement, maxUploadBytes))
}

// tfFormAllowance bounds the upload's namespace/name/system/version fields
// and multipart framing. UNVERIFIED.
const tfFormAllowance int64 = 64 << 10

// moduleUpload is a parsed upload form: its text fields (first value
// each) and the "archive" file.
type moduleUpload struct {
	fields      map[string]string
	archive     []byte
	haveArchive bool
}

// readModuleUpload streams the multipart body, holding at most maxArchive
// for the "archive" file and tfFormAllowance for everything else. Writes
// 413 (or 400) and returns false when it can't.
func readModuleUpload(c *gin.Context, maxArchive int64) (moduleUpload, bool) {
	tooLarge := func() (moduleUpload, bool) {
		api.WriteError(c, http.StatusRequestEntityTooLarge, api.CodeBadRequest, fmt.Sprintf("module archive too large: limit is %d bytes", maxArchive))
		return moduleUpload{}, false
	}
	badRequest := func(err error) (moduleUpload, bool) {
		api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("invalid multipart upload: %v", err))
		return moduleUpload{}, false
	}
	bodyLimit := maxArchive + tfFormAllowance
	if c.Request.ContentLength > bodyLimit {
		return tooLarge()
	}
	c.Request.Body = io.NopCloser(registry.NewBoundedReader(c.Request.Body, bodyLimit))
	mr, err := c.Request.MultipartReader()
	if err != nil {
		return badRequest(err)
	}

	up := moduleUpload{fields: map[string]string{}}
	formBytes := int64(0)
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return up, true
		}
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge()
		}
		if err != nil {
			return badRequest(err)
		}

		isArchive := part.FormName() == "archive" && part.FileName() != "" && !up.haveArchive
		var data []byte
		if isArchive {
			data, err = registry.ReadAllBounded(part, -1, maxArchive)
		} else {
			data, err = registry.ReadAllBounded(part, -1, tfFormAllowance-formBytes)
			formBytes += int64(len(data))
		}
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge()
		}
		if err != nil {
			return badRequest(err)
		}

		switch {
		case isArchive:
			up.archive, up.haveArchive = data, true
		case part.FileName() != "":
		default:
			if _, seen := up.fields[part.FormName()]; !seen {
				up.fields[part.FormName()] = string(data)
			}
		}
	}
}

// @Summary		Upload a tenant's own Terraform module
// @Description	Requires the `admin` role on `tenant_id`, and a license that includes hosted
// @Description	registries for the organization. Multipart form: "namespace", "name",
// @Description	"system" (target provider, e.g. "aws"), "version", "archive" (the module source
// @Description	tarball).
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		201	{object}	object	"{ok: true}"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: missing/invalid fields"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: not licensed"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: version already published"
// @Router			/api/v1/tenants/{tenant_id}/terraform-modules [post]
func uploadHandler(store terraformpackage.Store, gateway *cache.Gateway, entitlementChecker entitlement.Checker, maxUploadBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}

		orgID := api.PrincipalFrom(c).OrganizationID
		licensed, err := entitlementChecker.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
		if err != nil {
			api.WriteInternalError(c, err, "entitlement lookup")
			return
		}
		if !licensed {
			api.WriteError(c, http.StatusForbidden, api.CodeForbidden, "hosted Terraform module publishing is not licensed for this organization")
			return
		}

		up, ok := readModuleUpload(c, maxUploadBytes)
		if !ok {
			return
		}
		namespace := up.fields["namespace"]
		name := up.fields["name"]
		system := up.fields["system"]
		version := up.fields["version"]
		if namespace == "" || name == "" || system == "" || version == "" {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "missing namespace, name, system, or version")
			return
		}
		if !terraformModuleNamePattern.MatchString(namespace) || !terraformModuleNamePattern.MatchString(name) || !terraformModuleNamePattern.MatchString(system) {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "namespace, name, and system must match "+terraformModuleNamePattern.String())
			return
		}
		if !terraformModuleVersionPattern.MatchString(version) {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "version must match "+terraformModuleVersionPattern.String())
			return
		}

		if !up.haveArchive {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "missing \"archive\" form field")
			return
		}
		archiveBytes := up.archive
		if len(archiveBytes) == 0 {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "empty archive")
			return
		}

		sum := sha256.Sum256(archiveBytes)
		principal := api.PrincipalFrom(c)
		art := registry.Artifact{Ecosystem: terraformModulePublishedEcosystem, Name: namespace + "/" + name + "/" + system, Version: version, Path: "archive.tar.gz"}

		v := terraformpackage.Version{
			Version:       version,
			ContentDigest: hex.EncodeToString(sum[:]),
			SizeBytes:     int64(len(archiveBytes)),
		}
		// The version row is the claim: the archive is
		// written only once it's held, so a duplicate gets 409 before
		// touching storage and nothing here ever deletes a key another
		// upload owns. PutFromBytes overwrites any orphan of an earlier
		// failed attempt.
		storeArchive := func(ctx context.Context) error {
			return gateway.PutFromBytes(ctx, principal, art, archiveBytes)
		}
		if _, _, err := store.PutVersion(c.Request.Context(), tenantID, namespace, name, system, v, storeArchive); err != nil {
			if errors.Is(err, terraformpackage.ErrVersionExists) {
				api.WriteError(c, http.StatusConflict, api.CodeConflict, "cannot publish over the previously published version")
				return
			}
			if api.IsBucketNotConfigured(err) {
				api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeConflict, api.BucketNotConfiguredMessage)
				return
			}
			api.WriteInternalError(c, err, "publish terraform module")
			return
		}

		c.JSON(http.StatusCreated, gin.H{"ok": true})
	}
}
