// Package gomodhosted implements api.GoModuleHosted — a tenant's own
// uploaded Go modules, kurra's origin (not a mirror of proxy.golang.org)
// for that module path. GOPROXY is read-only by spec, so there is no
// public write protocol to implement: the write side (RegisterRoutes,
// below) is an /api/v1 admin endpoint, not an ecosystem route.
package gomodhosted

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
	"golang.org/x/mod/zip"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/usage"
)

// goModulePublishedEcosystem scopes a tenant's own uploaded modules'
// storage keys away from the proxy.golang.org mirror's ("go").
const goModulePublishedEcosystem = "go-published"

// Handler implements api.GoModuleHosted against a Store, Gateway (for zip
// storage), and Usage (for metering).
type Handler struct {
	Store   gomodpackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates the upload route behind
	// entitlement.FeatureHostedRegistry. Reads never check it, so a lapsed
	// organization keeps serving what it uploaded. Required: a nil
	// Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// MaxUploadBytes caps the module zip; 0 means
	// config.DefaultGoMaxUploadBytes.
	MaxUploadBytes int64
}

var _ api.GoModuleHosted = (*Handler)(nil)

// ServeMeta tries to serve escapedModule's "@latest" or "@v/list"
// document from a tenant's own uploaded module; reports false (caller
// falls through to the mirror) if none exists by this path.
//
// @latest picks the highest non-prerelease version by semver precedence
// (golang.org/x/mod/semver), falling back to the highest version overall
// if every uploaded version is a prerelease — a documented approximation
// of proxy.golang.org's own (more involved) "latest release, or latest
// prerelease if there's no release yet" selection; see
// docs/go/README.md.
func (e *Handler) ServeMeta(c *gin.Context, principal auth.Principal, escapedModule, metaPath string) bool {
	versions, err := e.Store.ListVersions(c.Request.Context(), principal.TenantID, escapedModule)
	switch {
	case err == nil:
		// fall through below
	case errors.Is(err, gomodpackage.ErrNotFound):
		return false
	default:
		slog.WarnContext(c.Request.Context(), "go published-module lookup failed", "module", escapedModule, "err", err)
		return false
	}

	switch metaPath {
	case "@v/list":
		vs := make([]string, len(versions))
		for i, v := range versions {
			vs[i] = v.Version
		}
		c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(joinLines(vs)))
		return true
	case "@latest":
		latest, ok := pickLatest(versions)
		if !ok {
			c.String(http.StatusNotFound, "no versions published")
			return true
		}
		c.JSON(http.StatusOK, infoDoc(latest))
		return true
	default:
		return false
	}
}

func joinLines(lines []string) string {
	var buf bytes.Buffer
	for _, l := range lines {
		buf.WriteString(l)
		buf.WriteByte('\n')
	}
	return buf.String()
}

// pickLatest selects @latest's target version — see ServeMeta's doc for
// the selection rule.
func pickLatest(versions []gomodpackage.Version) (gomodpackage.Version, bool) {
	if len(versions) == 0 {
		return gomodpackage.Version{}, false
	}
	best := versions[0]
	bestIsPrerelease := semver.Prerelease(best.Version) != ""
	for _, v := range versions[1:] {
		isPrerelease := semver.Prerelease(v.Version) != ""
		switch {
		case bestIsPrerelease && !isPrerelease:
			best, bestIsPrerelease = v, false
		case bestIsPrerelease == isPrerelease && semver.Compare(v.Version, best.Version) > 0:
			best = v
		}
	}
	return best, true
}

// infoDoc builds a version's .info JSON document — {"Version", "Time"}
// per the GOPROXY protocol, matching what every real proxy.golang.org
// response contains (kurra has no real tag timestamp to report, so this
// is the upload time — a documented approximation, see
// docs/go/README.md).
func infoDoc(v gomodpackage.Version) gin.H {
	return gin.H{"Version": v.Version, "Time": v.CreatedAt.UTC().Format(time.RFC3339)}
}

// ServeContent tries to serve escapedModule's version .info/.mod/.zip
// from a tenant's own uploaded module; reports false if no such version
// was uploaded.
func (e *Handler) ServeContent(c *gin.Context, principal auth.Principal, escapedModule, version, ext string) bool {
	ctx := c.Request.Context()

	v, err := e.Store.GetVersion(ctx, principal.TenantID, escapedModule, version)
	switch {
	case err == nil:
		// fall through below
	case errors.Is(err, gomodpackage.ErrNotFound):
		return false
	default:
		slog.WarnContext(ctx, "go published-module lookup failed", "module", escapedModule, "version", version, "err", err)
		return false
	}

	switch ext {
	case "info":
		c.JSON(http.StatusOK, infoDoc(v))
		return true
	case "mod":
		c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(v.GoModContent))
		return true
	case "zip":
		art := registry.Artifact{Ecosystem: goModulePublishedEcosystem, Name: escapedModule, Version: version, Path: "zip"}
		rc, err := e.Gateway.GetDirect(ctx, principal, art)
		if err != nil {
			c.String(http.StatusNotFound, "module zip not found")
			return true
		}
		defer func() { _ = rc.Close() }()

		n, copyErr := io.Copy(c.Writer, rc)
		if copyErr != nil {
			slog.WarnContext(ctx, "go published module zip copy interrupted", "module", escapedModule, "version", version, "err", copyErr)
		}
		if err := e.Usage.RecordRequest(ctx, principal.TenantID, goModulePublishedEcosystem, n, true); err != nil {
			slog.WarnContext(ctx, "usage record failed", "err", err)
		}
		return true
	default:
		return false
	}
}

// RegisterRoutes registers the admin-API upload endpoint for a tenant's
// own Go modules: GOPROXY has no public write protocol to mimic.
func (e *Handler) RegisterRoutes(admin *gin.RouterGroup) {
	maxUploadBytes := e.MaxUploadBytes
	if maxUploadBytes <= 0 {
		maxUploadBytes = config.DefaultGoMaxUploadBytes
	}
	modules := admin.Group("/tenants/:tenant_id/go-modules")
	modules.POST("",
		api.RequireAdminPermission(rbac.PermissionGoModulesWrite),
		e.uploadHandler(maxUploadBytes))
}

// goFormAllowance bounds the upload's "module"/"version" fields and
// multipart framing. UNVERIFIED.
const goFormAllowance int64 = 64 << 10

// moduleUpload is a parsed upload form: its "module" and "version" fields
// and the "zip" file.
type moduleUpload struct {
	modulePath, version string
	zip                 []byte
	haveZip             bool
}

// readModuleUpload streams the multipart body, holding at most maxZip for
// the "zip" file and goFormAllowance for everything else. Writes 413 (or
// 400) and returns false when it can't.
func readModuleUpload(c *gin.Context, maxZip int64) (moduleUpload, bool) {
	tooLarge := func() (moduleUpload, bool) {
		api.WriteError(c, http.StatusRequestEntityTooLarge, api.CodeBadRequest, fmt.Sprintf("module zip too large: limit is %d bytes", maxZip))
		return moduleUpload{}, false
	}
	badRequest := func(err error) (moduleUpload, bool) {
		api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("invalid multipart upload: %v", err))
		return moduleUpload{}, false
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

	var up moduleUpload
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

		isZip := part.FormName() == "zip" && part.FileName() != "" && !up.haveZip
		var data []byte
		if isZip {
			data, err = registry.ReadAllBounded(part, -1, maxZip)
		} else {
			data, err = registry.ReadAllBounded(part, -1, goFormAllowance-formBytes)
			formBytes += int64(len(data))
		}
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge()
		}
		if err != nil {
			return badRequest(err)
		}

		switch {
		case isZip:
			up.zip, up.haveZip = data, true
		case part.FileName() != "":
		case part.FormName() == "module" && up.modulePath == "":
			up.modulePath = string(data)
		case part.FormName() == "version" && up.version == "":
			up.version = string(data)
		}
	}
}

// @Summary		Upload a tenant's own Go module
// @Description	Requires the `admin` role on `tenant_id`, and a license that includes hosted
// @Description	registries for the organization. Multipart form: "module" (the module path,
// @Description	unescaped, e.g. "example.com/acme/foo"), "version" (e.g. "v1.0.0"), "zip" (the
// @Description	module source zip, following the standard Go module zip layout: files rooted
// @Description	under "<module>@<version>/").
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		201	{object}	object	"{ok: true}"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid module/version/zip"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: not licensed"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: version already published"
// @Router			/api/v1/tenants/{tenant_id}/go-modules [post]
func (e *Handler) uploadHandler(maxUploadBytes int64) gin.HandlerFunc {
	store, gateway := e.Store, e.Gateway
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}

		orgID := api.PrincipalFrom(c).OrganizationID
		licensed, err := e.Entitlement.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
		if err != nil {
			api.WriteInternalError(c, err, "entitlement lookup")
			return
		}
		if !licensed {
			api.WriteError(c, http.StatusForbidden, api.CodeForbidden, "hosted Go module publishing is not licensed for this organization")
			return
		}

		up, ok := readModuleUpload(c, maxUploadBytes)
		if !ok {
			return
		}
		modulePath, version := up.modulePath, up.version
		if err := module.Check(modulePath, version); err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("invalid module/version: %v", err))
			return
		}
		if !up.haveZip {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "missing \"zip\" form field")
			return
		}
		zipBytes := up.zip

		goModContent, err := validateAndExtractGoMod(modulePath, version, zipBytes)
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("invalid module zip: %v", err))
			return
		}

		escapedModule, err := module.EscapePath(modulePath)
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("escape module path: %v", err))
			return
		}

		sum := sha256.Sum256(zipBytes)
		principal := api.PrincipalFrom(c)
		art := registry.Artifact{Ecosystem: goModulePublishedEcosystem, Name: escapedModule, Version: version, Path: "zip"}

		v := gomodpackage.Version{
			Version:       version,
			GoModContent:  goModContent,
			ContentDigest: hex.EncodeToString(sum[:]),
			SizeBytes:     int64(len(zipBytes)),
		}
		// The version row is the claim: .info and .mod come
		// from the row and the .zip is written only once it's held, so a
		// duplicate gets 409 before touching storage and nothing here ever
		// deletes a key another upload owns. PutFromBytes overwrites any
		// orphan of an earlier failed attempt.
		storeZip := func(ctx context.Context) error {
			return gateway.PutFromBytes(ctx, principal, art, zipBytes)
		}
		if _, _, err := store.PutVersion(c.Request.Context(), tenantID, escapedModule, v, storeZip); err != nil {
			if errors.Is(err, gomodpackage.ErrVersionExists) {
				api.WriteError(c, http.StatusConflict, api.CodeConflict, "cannot publish over the previously published version")
				return
			}
			if api.IsBucketNotConfigured(err) {
				api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeConflict, api.BucketNotConfiguredMessage)
				return
			}
			api.WriteInternalError(c, err, "publish go module")
			return
		}

		c.JSON(http.StatusCreated, gin.H{"ok": true})
	}
}

// validateAndExtractGoMod validates zipBytes against
// golang.org/x/mod/zip's own module-zip layout rules (the
// "<module>@<version>/" path-prefix requirement, size limits, no
// symlinks, ...) and returns the embedded go.mod's raw content.
// golang.org/x/mod/zip.CheckZip takes a file path, not a reader, so the
// upload is spooled to a temp file first — removed before returning
// either way.
func validateAndExtractGoMod(modulePath, version string, zipBytes []byte) (string, error) {
	tmp, err := os.CreateTemp("", "kurra-gomod-upload-*.zip")
	if err != nil {
		return "", fmt.Errorf("create temp file: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	defer func() { _ = tmp.Close() }()

	if _, err := tmp.Write(zipBytes); err != nil {
		return "", fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close temp file: %w", err)
	}

	mv := module.Version{Path: modulePath, Version: version}
	checked, err := zip.CheckZip(mv, tmp.Name())
	if err != nil {
		return "", err
	}
	if err := checked.Err(); err != nil {
		return "", err
	}

	return readGoModFromZip(tmp.Name(), modulePath, version)
}
