package apthosted

import (
	"context"
	"crypto/md5" //nolint:gosec // the MD5sum field of a Packages stanza is for old clients, not a security check
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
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
	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/debfile"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// formAllowance bounds the multipart framing and small fields around the "deb"
// file.
const formAllowance int64 = 64 << 10

// publishAttempts bounds how often an upload writes its file again because a
// cleanup deleted it before the package was listed.
const publishAttempts = 3

// defaultComponent is the component a package is listed under when the upload
// names none.
const defaultComponent = "main"

// RegistryLookup finds a registry of a tenant by id (registries.Store).
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
	// GetAny also finds a removed registry, for a purge.
	GetAny(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// RegisterRoutes registers the admin-API endpoints of a hosted apt registry:
// the package upload, the list of its suites, and the two steps of the signing
// handshake of a registry with tenant signing (fetch a suite's pending Release
// file, upload its signatures). apt has no public write protocol to mimic.
func (h *Handler) RegisterRoutes(admin *gin.RouterGroup, regs RegistryLookup) {
	if regs == nil {
		return
	}
	g := admin.Group("/tenants/:tenant_id/registries/:registry_id")
	write := api.RequireAdminPermission(rbac.PermissionAptPublish)
	g.POST("/apt-packages", write, h.uploadHandler(regs))
	g.GET("/apt/suites", write, h.suitesHandler(regs))
	g.GET("/apt/suites/:suite/pending-release", write, h.pendingReleaseHandler(regs))
	g.PUT("/apt/suites/:suite/pending-release/signature", write, h.signatureHandler(regs))
	h.registerRemovalRoutes(g.Group("/apt-packages"), regs)
}

// hostedAptRegistry loads the hosted apt registry of the request, writing the
// error and returning false when there is none. includeRemoved also finds a
// removed registry.
func hostedAptRegistry(c *gin.Context, regs RegistryLookup, includeRemoved bool) (registries.Registry, bool) {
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
	if err != nil || reg.Ecosystem != ecosystem.Apt {
		if err != nil && !errors.Is(err, registries.ErrNotFound) {
			api.WriteInternalError(c, err, "apt registry lookup")
			return reg, false
		}
		api.RegistryNotFound(c)
		return reg, false
	}
	if reg.Kind != registries.KindHosted {
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry is a mirror; packages can only be uploaded to a hosted registry")
		return reg, false
	}
	return reg, true
}

// licensed reports whether the caller's organization may write to hosted
// registries, writing a 403 or 500 when it may not.
func (h *Handler) licensed(c *gin.Context, what string) bool {
	principal := api.PrincipalFrom(c)
	ok, err := h.Entitlement.HasFeature(c.Request.Context(), principal.OrganizationID, entitlement.FeatureHostedRegistry)
	if err != nil {
		api.WriteInternalError(c, err, "entitlement lookup")
		return false
	}
	if !ok {
		api.WriteError(c, http.StatusForbidden, api.CodeForbidden, what+" is not licensed for this organization")
		return false
	}
	return true
}

// spooledDeb is the uploaded file, streamed to a temporary file while it was
// hashed, so memory use does not depend on its size.
type spooledDeb struct {
	file     *os.File
	name     string
	size     int64
	sha256   string
	sha512   string
	md5      string
	suite    string
	hasSuite bool
	// component is "" when the upload named none.
	component string
}

// close removes the temporary file.
func (s *spooledDeb) close() {
	if s.file != nil {
		_ = s.file.Close()
		_ = os.Remove(s.file.Name())
	}
}

// spool copies r into a temporary file, hashing as it goes. The caller closes
// the spooledDeb, also after an error. The file stays open for reading.
func (s *spooledDeb) spool(filename string, r io.Reader) error {
	if s.file != nil {
		return errors.New("more than one deb part")
	}
	tmp, err := os.CreateTemp("", "kurra-apt-upload-*.deb")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	s.file, s.name = tmp, filename
	h256, h512, hmd5 := sha256.New(), sha512.New(), md5.New() //nolint:gosec // see the import // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-md5
	n, err := io.Copy(io.MultiWriter(tmp, h256, h512, hmd5), r)
	if err != nil {
		return err
	}
	s.size = n
	hexSum := func(h hash.Hash) string { return hex.EncodeToString(h.Sum(nil)) }
	s.sha256, s.sha512, s.md5 = hexSum(h256), hexSum(h512), hexSum(hmd5)
	return nil
}

// readUpload streams the multipart body, writing the "deb" file to a temporary
// file as it arrives (at most maxDeb bytes) and reading the small "suite" and
// "component" fields wherever they sit in the form. Writes 413 (or 400) and
// returns false when it can't. The caller closes up, also after a failure.
func readUpload(c *gin.Context, maxDeb int64, up *spooledDeb) bool {
	tooLarge := func() bool {
		api.WriteError(c, http.StatusRequestEntityTooLarge, api.CodeBadRequest, fmt.Sprintf("deb file too large: limit is %d bytes", maxDeb))
		return false
	}
	badRequest := func(err error) bool {
		api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("invalid multipart upload: %v", err))
		return false
	}
	bodyLimit := maxDeb + formAllowance
	if c.Request.ContentLength > bodyLimit {
		return tooLarge()
	}
	c.Request.Body = io.NopCloser(registry.NewBoundedReader(c.Request.Body, bodyLimit))
	mr, err := c.Request.MultipartReader()
	if err != nil {
		return badRequest(err)
	}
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
		if part.FormName() == "deb" && part.FileName() != "" && up.file == nil {
			err = up.spool(part.FileName(), registry.NewBoundedReader(part, maxDeb))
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
		switch part.FormName() {
		case "suite":
			up.suite, up.hasSuite = strings.TrimSpace(string(data)), true
		case "component":
			up.component = strings.TrimSpace(string(data))
		}
	}
}

// @Summary		Upload a .deb package to a hosted apt registry
// @Description	Requires the `admin` role on `tenant_id`, and a license that includes hosted
// @Description	registries for the organization. Multipart form: "deb" (the .deb file itself:
// @Description	every field is read from its own control file), "suite" (required, for example
// @Description	`stable` or `bookworm`) and "component" (default `main`). A file that is not a
// @Description	binary .deb is a 422: source packages, `.udeb` and `.ddeb` files are not hosted.
// @Description	The package is listed in the suite under the component. A newer version of the
// @Description	same package and architecture in the suite supersedes the older listing: the
// @Description	index stops listing the old version, but its file stays and is still served, so
// @Description	a client that holds the older index can finish its install, and nothing is
// @Description	removed or tombstoned. A version that is not newer than the one the suite lists
// @Description	is a 409. The same package with the same content can be listed in another suite
// @Description	(a promotion); other content under the same name, version and architecture
// @Description	is a 409. With strict mode on (the default) the package name must be covered by
// @Description	one of the registry's reservations, or the upload is a 403. A name no mirror of
// @Description	the tenant has been checked against is looked up in the Packages indexes the
// @Description	tenant's apt mirrors hold: when one lists a package of that name the upload is a
// @Description	409, unless a `registries:admin` user recorded an override for the name. Once the
// @Description	package is listed its name is recorded as hosted, and the tenant's mirrors stop
// @Description	serving it. kurra regenerates
// @Description	the suite's indexes and Release file: the registry serves them at once, or,
// @Description	with tenant signing, once the signatures of the pending Release file are
// @Description	uploaded.
// @Tags			publish
// @Accept			mpfd
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Hosted apt registry ID"
// @Param			deb				formData	file	true	"The .deb file"
// @Param			suite			formData	string	true	"Suite to list the package in"
// @Param			component		formData	string	false	"Component to list it under (default main)"
// @Success		201	{object}	object	"{ok, name, version, arch, suite, component, filename, pool_path, sha256, superseded, snapshot_revision, snapshot_state}"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: missing deb or suite form field"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: not licensed, or strict mode is on and no reservation covers the name"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the package exists with other content or is listed already, the suite lists a newer version, the package was removed, the name is already listed by a mirror of the tenant and has no override, or the registry is a mirror"
// @Failure		413	{object}	api.ErrorEnvelope	"deb file too large"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid .deb, suite or component"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apt-packages [post]
func (h *Handler) uploadHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		maxDeb := h.maxUploadBytes()
		reg, ok := hostedAptRegistry(c, regs, false)
		if !ok {
			return
		}
		if !h.licensed(c, "hosted apt package publishing") {
			return
		}
		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)

		var up spooledDeb
		defer up.close()
		if !readUpload(c, maxDeb, &up) {
			return
		}
		if up.file == nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "missing \"deb\" form field")
			return
		}
		if !up.hasSuite {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "missing \"suite\" form field")
			return
		}

		invalid := func(field, message string) {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, message,
				api.FieldError{Field: field, Message: message})
		}
		component := up.component
		if component == "" {
			component = defaultComponent
		}
		switch {
		case !suitePattern.MatchString(up.suite):
			invalid("suite", "suite must be letters, digits and . _ + - (up to 64 characters, starting with a letter or digit)")
			return
		case !componentPattern.MatchString(component):
			invalid("component", "component must be lowercase letters, digits and . _ + - (up to 64 characters, starting with a letter or digit)")
			return
		case !strings.HasSuffix(up.name, ".deb"):
			invalid("deb", "hosted apt registries accept binary .deb packages only; source packages, .udeb and .ddeb files are not supported")
			return
		}

		parsed, err := debfile.Parse(up.file, up.size)
		if errors.Is(err, debfile.ErrUnsupportedType) {
			invalid("deb", "hosted apt registries accept binary .deb packages only; "+err.Error())
			return
		}
		if err != nil {
			invalid("deb", "must be a valid .deb package: "+err.Error())
			return
		}
		key, err := aptpackage.VersionKey(parsed.Version, parsed.Architecture)
		if err != nil {
			invalid("deb", "the package version is not valid: "+err.Error())
			return
		}
		pkg := aptpackage.Package{
			Name: parsed.Name, Version: parsed.Version, FileVersion: parsed.FileVersion, Arch: parsed.Architecture,
			VersionKey: key, Source: parsed.Source, Control: parsed.Control(),
			SHA256: up.sha256, SHA512: up.sha512, MD5: up.md5, SizeBytes: up.size, PublishedBy: principal.UserID,
		}

		if !h.checkReserved(c, reg, pkg.Name) || !h.checkGuardrail(c, reg, pkg.Name) ||
			!h.checkGovernance(c, reg, pkg.Name, pkg.Version+"/"+pkg.Arch, up.size, up.sha256) {
			return
		}

		// The file is written before the package is listed, so a listed package
		// always has its file. It is stored under its content digest and a
		// write of bytes already there changes nothing.
		art := packageArtifact(reg, pkg)
		f, err := os.Open(up.file.Name())
		if err != nil {
			api.WriteInternalError(c, err, "read upload")
			return
		}
		defer func() { _ = f.Close() }()
		present := func(ctx context.Context) (bool, error) { return h.Gateway.ExistsDirect(ctx, principal, art) }
		var published aptpackage.Package
		var superseded []string
		// A cleanup of unreferenced files can delete the file between its write
		// and the listing of the package; the listing notices and the file is
		// written again.
		for attempt := 0; attempt < publishAttempts; attempt++ {
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				api.WriteInternalError(c, err, "read upload")
				return
			}
			if err := h.Gateway.PutBlob(ctx, principal, art, f, cache.BlobInfo{Size: up.size, SHA256: up.sha256}); err != nil {
				if api.IsBucketNotConfigured(err) {
					api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeBucketNotConfigured, api.BucketNotConfiguredMessage)
					return
				}
				slog.WarnContext(ctx, "apt upload: storing the file failed", "package", pkg.FileName(), "err", err)
				api.WriteInternalError(c, err, "store deb package")
				return
			}
			published, superseded, err = h.Store.PublishPackageChecked(ctx, reg.TenantID, reg.ID, up.suite, component, pkg, present)
			if !errors.Is(err, aptpackage.ErrBlobMissing) {
				break
			}
		}
		var newer *aptpackage.NewerListedError
		switch {
		case err == nil:
		case errors.Is(err, aptpackage.ErrPackageExists):
			// A re-run of an upload heals a name whose recording failed.
			h.recordEverHosted(c, reg, pkg.Name)
			api.WriteError(c, http.StatusConflict, api.CodeConflict,
				"cannot publish over the previously published package: the same name, version and architecture exists with other content or is listed in this suite already")
			return
		case errors.As(err, &newer):
			api.WriteError(c, http.StatusConflict, api.CodeConflict,
				fmt.Sprintf("suite %s lists version %s of %s for %s, which is not older than %s; publish a newer version", newer.Suite, newer.Version, pkg.Name, pkg.Arch, pkg.Version))
			return
		case errors.Is(err, aptpackage.ErrPackageRemoved):
			api.WriteError(c, http.StatusConflict, api.CodeConflict, "this package was removed and cannot be published again; publish a new version")
			return
		default:
			slog.WarnContext(ctx, "apt upload failed", "package", pkg.FileName(), "err", err)
			api.WriteInternalError(c, err, "publish deb package")
			return
		}

		// The package is listed whatever happens next. A failed regeneration
		// is retried by the next read or upload, which finds the snapshot
		// behind the suite's change counter.
		h.recordEverHosted(c, reg, published.Name)
		h.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventPublish, Name: published.Name, Version: published.Version + "/" + published.Arch, Outcome: hosted.OutcomeSuccess, Bytes: up.size,
			Detail: "suite=" + strconv.Quote(up.suite) + " component=" + strconv.Quote(component) + " filename=" + strconv.Quote(published.FileName()) + " sha256=" + published.SHA256,
		})
		body := gin.H{
			"ok": true, "name": published.Name, "version": published.Version, "arch": published.Arch,
			"suite": up.suite, "component": component, "filename": published.FileName(), "pool_path": published.PoolPath(),
			"sha256": published.SHA256, "superseded": superseded,
		}
		if superseded == nil {
			body["superseded"] = []string{}
		}
		if err := h.regenerate(ctx, reg, up.suite); err != nil {
			slog.WarnContext(ctx, "apt index regeneration failed", "registry_id", reg.ID, "suite", up.suite, "err", err)
			body["snapshot_state"] = "stale"
			c.JSON(http.StatusCreated, body)
			return
		}
		if registries.AptSigning(reg.Settings) == registries.SigningTenant {
			if snap, err := h.Store.PendingSnapshot(ctx, reg.TenantID, reg.ID, up.suite); err == nil {
				body["snapshot_revision"], body["snapshot_state"] = snap.Revision, snap.State
			}
		} else if snap, err := h.Store.ActiveSnapshot(ctx, reg.TenantID, reg.ID, up.suite); err == nil {
			body["snapshot_revision"], body["snapshot_state"] = snap.Revision, snap.State
		}
		c.JSON(http.StatusCreated, body)
	}
}

// snapshotSummary is a snapshot as the suites listing reports it.
type snapshotSummary struct {
	Revision   int64   `json:"revision"`
	Date       string  `json:"date"`
	ValidUntil *string `json:"valid_until,omitempty"`
	SignedBy   string  `json:"signed_by,omitempty"`
}

func summarize(s aptpackage.Snapshot) *snapshotSummary {
	out := &snapshotSummary{Revision: s.Revision, Date: s.Date.UTC().Format(releaseDateFormat), SignedBy: s.SignedBy}
	if s.ValidUntil != nil {
		v := s.ValidUntil.UTC().Format(releaseDateFormat)
		out.ValidUntil = &v
	}
	return out
}

// @Summary		List the suites of a hosted apt registry
// @Description	Requires the `admin` role on `tenant_id`. Each suite reports the Release file
// @Description	it serves (`active`) and, with tenant signing, the one waiting for a signature
// @Description	(`pending`). A registry whose Release files expire (`valid_until_days`) renews
// @Description	them: the pending Release file carries a fresh Date and must be signed before
// @Description	the active one's `valid_until` passes.
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Hosted apt registry ID"
// @Success		200	{object}	object	"{suites: [{suite, generation, active, pending}]}"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apt/suites [get]
func (h *Handler) suitesHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedAptRegistry(c, regs, false)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		suites, err := h.Store.ListSuites(ctx, reg.TenantID, reg.ID)
		if err != nil {
			api.WriteInternalError(c, err, "list apt suites")
			return
		}
		type suiteView struct {
			Suite      string           `json:"suite"`
			Generation int64            `json:"generation"`
			Active     *snapshotSummary `json:"active"`
			Pending    *snapshotSummary `json:"pending"`
		}
		out := make([]suiteView, 0, len(suites))
		for _, s := range suites {
			if err := h.regenerate(ctx, reg, s.Name); err != nil {
				slog.WarnContext(ctx, "apt index regeneration failed", "registry_id", reg.ID, "suite", s.Name, "err", err)
			}
			v := suiteView{Suite: s.Name, Generation: s.Generation}
			if snap, err := h.Store.ActiveSnapshot(ctx, reg.TenantID, reg.ID, s.Name); err == nil {
				v.Active = summarize(snap)
			} else if !errors.Is(err, aptpackage.ErrNotFound) {
				api.WriteInternalError(c, err, "apt active snapshot")
				return
			}
			if snap, err := h.Store.PendingSnapshot(ctx, reg.TenantID, reg.ID, s.Name); err == nil {
				v.Pending = summarize(snap)
			} else if !errors.Is(err, aptpackage.ErrNotFound) {
				api.WriteInternalError(c, err, "apt pending snapshot")
				return
			}
			out = append(out, v)
		}
		c.JSON(http.StatusOK, gin.H{"suites": out})
	}
}
