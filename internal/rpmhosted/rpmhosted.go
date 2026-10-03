// Package rpmhosted implements api.RPMHosted — a tenant's
// own published RPM packages, served for exactly one
// tenant-configured internal/rpmupstream.Upstream row (the one with
// Kind=="published"). Same shape as internal/composerhosted:
// yum/dnf has no fixed mirror to shadow at all, so ServePath owns
// writing every response itself, including 404s for an unknown
// package, rather than reporting false to ask the caller to try
// somewhere else. See docs/rpm/README.md.
//
// GPG posture: kurra never signs anything here. repomd.xml and every
// other repodata/ file are hand-generated (see repodata.go) and always
// unsigned — the same non-goal internal/registry/apt's own package doc
// states ("kurra can't GPG-sign on a tenant's behalf"). A tenant
// pointing dnf/yum at a published upstream needs repo_gpgcheck=0, but
// may still set gpgcheck=1 if they've already signed their own
// uploaded .rpm files' embedded per-package header signature and
// imported their own public key client-side — kurra passes that
// signature through completely untouched (it lives in the RPM's own
// Signature header, never touched by the upload or serve path below),
// a real improvement over apt's flat "can't do it" since a .deb has no
// comparable per-file signature slot to fall back on.
//
// Real yum/dnf has no client-initiated push protocol at all — a
// repository is just repodata a tool like createrepo generates from a
// directory of .rpm files — so, like Go/Terraform modules and Composer,
// the write side (RegisterRoutes, below) is a genuine /api/v1 admin
// upload endpoint, not an ecosystem adapter route. Uploads check the
// hosted-registry entitlement; reads never do, so a lapsed organization
// keeps serving what it already published.
package rpmhosted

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
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/rpmheader"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	"github.com/kurra-dev/kurra/internal/rpmupstream"
	"github.com/kurra-dev/kurra/internal/usage"
)

// rpmPublishedEcosystem scopes a tenant's own published packages'
// storage keys away from the mirror-fetch ecosystem ("rpm"), so a
// mirror's cached file can never be served as a published one.
const rpmPublishedEcosystem = "rpm-published"

// Handler implements api.RPMHosted against a Store,
// rpmupstream.Store (to verify an upstream is actually Kind=="published"
// and owned by the calling tenant), Gateway (for .rpm storage), Usage,
// and Entitlement (to gate the admin upload route behind
// entitlement.FeatureHostedRegistry; required, a nil Entitlement is a
// caller bug, not "unlicensed").
type Handler struct {
	Store        rpmpackage.Store
	RPMUpstreams rpmupstream.Store
	Gateway      *cache.Gateway
	Usage        usage.Store
	Entitlement  entitlement.Checker
}

var _ api.RPMHosted = (*Handler)(nil)

// ServePath dispatches repoRelativePath across a published upstream's
// repodata/ documents and package files — see the package doc and
// api.RPMHosted's doc for why this is one method rather than
// several shadow-checked ones.
func (e *Handler) ServePath(c *gin.Context, principal auth.Principal, upstreamID, slug, repoRelativePath string) bool {
	switch repoRelativePath {
	case "repodata/repomd.xml":
		e.serveRepomd(c, principal, upstreamID)
		return true
	case "repodata/primary.xml.gz":
		e.serveMetadataFile(c, principal, upstreamID, buildPrimaryXML)
		return true
	case "repodata/filelists.xml.gz":
		e.serveMetadataFile(c, principal, upstreamID, buildFilelistsXML)
		return true
	case "repodata/other.xml.gz":
		e.serveMetadataFile(c, principal, upstreamID, buildOtherXML)
		return true
	}
	if strings.HasPrefix(repoRelativePath, "Packages/") {
		e.servePackageFile(c, principal, upstreamID, strings.TrimPrefix(repoRelativePath, "Packages/"))
		return true
	}
	return false
}

// serveRepomd builds every repodata/ document from Store rows (needed
// regardless, to compute the checksums/sizes repomd.xml itself
// describes) and serves the resulting repomd.xml — server-built on
// every read, never a durably-cached blob, same posture as npm's
// packument.
func (e *Handler) serveRepomd(c *gin.Context, principal auth.Principal, upstreamID string) {
	ctx := c.Request.Context()
	packages, err := e.Store.ListPackages(ctx, principal.TenantID, upstreamID)
	if err != nil {
		slog.WarnContext(ctx, "rpm published-package list failed", "err", err)
		c.String(http.StatusInternalServerError, "package lookup failed")
		return
	}

	primaryEntry, err := e.buildEntry(packages, buildPrimaryXML, "repodata/primary.xml.gz")
	if err != nil {
		api.WriteInternalError(c, err, "build primary.xml")
		return
	}
	filelistsEntry, err := e.buildEntry(packages, buildFilelistsXML, "repodata/filelists.xml.gz")
	if err != nil {
		api.WriteInternalError(c, err, "build filelists.xml")
		return
	}
	otherEntry, err := e.buildEntry(packages, buildOtherXML, "repodata/other.xml.gz")
	if err != nil {
		api.WriteInternalError(c, err, "build other.xml")
		return
	}

	body, err := buildRepomdXML(time.Now().Unix(), primaryEntry, filelistsEntry, otherEntry)
	if err != nil {
		api.WriteInternalError(c, err, "build repomd.xml")
		return
	}
	c.Data(http.StatusOK, "application/xml", body)
}

// serveMetadataFile rebuilds and gzips one repodata/ document.
func (e *Handler) serveMetadataFile(c *gin.Context, principal auth.Principal, upstreamID string, build func([]rpmpackage.Package) ([]byte, error)) {
	ctx := c.Request.Context()
	packages, err := e.Store.ListPackages(ctx, principal.TenantID, upstreamID)
	if err != nil {
		slog.WarnContext(ctx, "rpm published-package list failed", "err", err)
		c.String(http.StatusInternalServerError, "package lookup failed")
		return
	}

	raw, err := build(packages)
	if err != nil {
		api.WriteInternalError(c, err, "build repodata document")
		return
	}
	compressed, _, _, err := gzipAndChecksum(raw)
	if err != nil {
		api.WriteInternalError(c, err, "gzip repodata document")
		return
	}
	c.Data(http.StatusOK, "application/gzip", compressed)
}

// buildEntry builds, gzips, and checksums one repodata/ document,
// returning the repomdEntry serveRepomd needs to describe it.
func (e *Handler) buildEntry(packages []rpmpackage.Package, build func([]rpmpackage.Package) ([]byte, error), href string) (repomdEntry, error) {
	raw, err := build(packages)
	if err != nil {
		return repomdEntry{}, err
	}
	compressed, checksum, openChecksum, err := gzipAndChecksum(raw)
	if err != nil {
		return repomdEntry{}, err
	}
	return repomdEntry{
		href: href, checksum: checksum, openChecksum: openChecksum,
		size: len(compressed), openSize: len(raw),
	}, nil
}

// servePackageFile serves a stored .rpm through the cache. filename is
// name-version-release.arch.rpm — parsed the same way
// internal/api/rpm.go's own rpmParsePackageFilename does for the
// mirror path (duplicated here: this package can't import an
// unexported symbol from internal/api, and the two are already
// independent per apt/rpm's own "sample size of N" non-abstraction
// convention).
func (e *Handler) servePackageFile(c *gin.Context, principal auth.Principal, upstreamID, filename string) {
	name, version, release, arch, ok := parsePackageFilename(filename)
	if !ok {
		c.String(http.StatusNotFound, "unknown rpm package")
		return
	}

	ctx := c.Request.Context()
	pkg, err := e.Store.GetPackage(ctx, principal.TenantID, upstreamID, name, version, release, arch)
	if errors.Is(err, rpmpackage.ErrNotFound) {
		c.String(http.StatusNotFound, "unknown rpm package")
		return
	}
	if err != nil {
		slog.WarnContext(ctx, "rpm published-package lookup failed", "name", name, "err", err)
		c.String(http.StatusInternalServerError, "package lookup failed")
		return
	}

	art := storageArtifact(upstreamID, pkg)
	rc, err := e.Gateway.GetDirect(ctx, principal, art)
	if err != nil {
		c.String(http.StatusNotFound, "package file not found")
		return
	}
	defer func() { _ = rc.Close() }()

	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "rpm published package copy interrupted", "name", name, "err", copyErr)
	}
	if err := e.Usage.RecordRequest(ctx, principal.TenantID, rpmPublishedEcosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// storageArtifact is the registry.Artifact a package's .rpm bytes are
// stored/fetched under — Version deliberately folds release+arch in
// alongside the semantic version (matching
// rpmpackage.Store.GetPackage's own epoch-ignoring NVRA lookup), since
// Fetch here is keyed by exactly the same NVRA a real repo's filename
// already encodes.
func storageArtifact(upstreamID string, pkg rpmpackage.Package) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  rpmPublishedEcosystem,
		UpstreamID: upstreamID,
		Name:       pkg.Name,
		Version:    fmt.Sprintf("%s-%s.%s", pkg.Version, pkg.Release, pkg.Arch),
		Path:       "rpm",
	}
}

// parsePackageFilename splits name-version-release.arch.rpm — see
// internal/api/rpm.go's rpmParsePackageFilename for the full "why this
// split is unambiguous" reasoning (RPM packaging policy forbids "-" in
// Version/Release, only Name may contain it).
func parsePackageFilename(filename string) (name, version, release, arch string, ok bool) {
	if !strings.HasSuffix(filename, ".rpm") {
		return "", "", "", "", false
	}
	nvra := strings.TrimSuffix(filename, ".rpm")

	dot := strings.LastIndex(nvra, ".")
	if dot <= 0 {
		return "", "", "", "", false
	}
	arch = nvra[dot+1:]
	nvr := nvra[:dot]

	dash := strings.LastIndex(nvr, "-")
	if dash <= 0 {
		return "", "", "", "", false
	}
	release = nvr[dash+1:]
	nv := nvr[:dash]

	dash = strings.LastIndex(nv, "-")
	if dash <= 0 {
		return "", "", "", "", false
	}
	name, version = nv[:dash], nv[dash+1:]
	if name == "" || version == "" || release == "" || arch == "" {
		return "", "", "", "", false
	}
	return name, version, release, arch, true
}

// RegisterRoutes registers the admin-API upload endpoint for a tenant's
// own published RPM packages. Unlike Cargo/npm/Maven/NuGet/PyPI, this is
// a genuine /api/v1 admin route, not an ecosystem adapter route — yum/dnf
// has no public write protocol at all; see the package doc.
func RegisterRoutes(admin *gin.RouterGroup, store rpmpackage.Store, rpmUpstreams rpmupstream.Store, gateway *cache.Gateway, entitlementChecker entitlement.Checker) {
	packages := admin.Group("/tenants/:tenant_id/rpm-upstreams/:upstream_id/packages")
	packages.POST("",
		api.RequireAdminPermission(rbac.PermissionRPMPackagesWrite),
		uploadHandler(store, rpmUpstreams, gateway, entitlementChecker))
}

// @Summary		Upload a tenant's own published RPM package
// @Description	Requires the `admin` role on `tenant_id`, a license that includes hosted
// @Description	registries for the organization, and an upstream_id naming one of the
// @Description	tenant's own RPM upstreams with kind "published". Multipart form: "rpm" (the
// @Description	.rpm file itself — every field below is parsed straight out of its own
// @Description	header, nothing else is taken from the request).
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			upstream_id	path	string	true	"RPM upstream ID"
// @Success		201	{object}	object	"{ok: true}"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: missing rpm form field"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: not licensed"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: this exact NEVRA already published"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: upstream is not a published upstream, or invalid rpm file"
// @Router			/api/v1/tenants/{tenant_id}/rpm-upstreams/{upstream_id}/packages [post]
func uploadHandler(store rpmpackage.Store, rpmUpstreams rpmupstream.Store, gateway *cache.Gateway, entitlementChecker entitlement.Checker) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}
		upstreamID := c.Param("upstream_id")

		orgID := api.PrincipalFrom(c).OrganizationID
		licensed, err := entitlementChecker.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
		if err != nil {
			api.WriteInternalError(c, err, "entitlement lookup")
			return
		}
		if !licensed {
			api.WriteError(c, http.StatusForbidden, api.CodeForbidden, "hosted RPM package publishing is not licensed for this organization")
			return
		}

		up, err := rpmUpstreams.GetUpstream(c.Request.Context(), tenantID, upstreamID)
		if errors.Is(err, rpmupstream.ErrNotFound) {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, "upstream_id does not reference an existing RPM upstream for this tenant",
				api.FieldError{Field: "upstream_id", Message: "must reference an existing RPM upstream owned by this tenant"})
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "rpm upstream lookup")
			return
		}
		if up.Kind != rpmupstream.KindPublished {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, "upstream is not configured as a published (self-hosted) repository",
				api.FieldError{Field: "upstream_id", Message: "must reference an upstream with kind \"published\""})
			return
		}

		file, _, err := c.Request.FormFile("rpm")
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("missing \"rpm\" form field: %v", err))
			return
		}
		defer func() { _ = file.Close() }()

		rpmBytes, err := io.ReadAll(file)
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("read rpm file: %v", err))
			return
		}

		pkg, err := extractPackage(rpmBytes)
		if err != nil {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, err.Error(),
				api.FieldError{Field: "rpm", Message: "must be a valid rpm package"})
			return
		}

		sum := sha256.Sum256(rpmBytes)
		pkg.ContentDigest = hex.EncodeToString(sum[:])
		pkg.SizeBytes = int64(len(rpmBytes))

		principal := api.PrincipalFrom(c)
		art := storageArtifact(upstreamID, pkg)
		// The package row is the claim: the .rpm is written
		// only once it's held, so a duplicate or a concurrent loser gets 409
		// before touching storage and nothing here ever deletes a key another
		// upload owns. PutFromBytes overwrites any orphan of an earlier
		// failed attempt.
		storeRPM := func(ctx context.Context) error {
			return gateway.PutFromBytes(ctx, principal, art, rpmBytes)
		}
		if _, err := store.PutPackage(c.Request.Context(), tenantID, upstreamID, pkg, storeRPM); err != nil {
			if errors.Is(err, rpmpackage.ErrPackageExists) {
				api.WriteError(c, http.StatusConflict, api.CodeConflict, "cannot publish over the previously published package")
				return
			}
			if api.IsBucketNotConfigured(err) {
				api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeConflict, api.BucketNotConfiguredMessage)
				return
			}
			api.WriteInternalError(c, err, "publish rpm package")
			return
		}

		c.JSON(http.StatusCreated, gin.H{"ok": true})
	}
}

// extractPackage parses rpmBytes' lead/signature/header (never its
// payload) into a rpmpackage.Package. ContentDigest/SizeBytes are left
// unset; the caller fills them in from the raw upload bytes, not from
// anything the header claims.
func extractPackage(rpmBytes []byte) (rpmpackage.Package, error) {
	pkg, err := rpmheader.Parse(bytes.NewReader(rpmBytes), int64(len(rpmBytes)))
	if err != nil {
		return rpmpackage.Package{}, err
	}
	return rpmpackage.Package{
		Name:          pkg.Name,
		Epoch:         pkg.Epoch,
		Version:       pkg.Version,
		Release:       pkg.Release,
		Arch:          pkg.Arch,
		Summary:       pkg.Summary,
		Description:   pkg.Description,
		License:       pkg.License,
		BuildTime:     pkg.BuildTime,
		SizeInstalled: int64(pkg.InstalledSize), //nolint:gosec // an installed-package size, nowhere near int64's range
		Provides:      convertDependencies(pkg.Provides),
		Requires:      convertDependencies(filterRealRequires(pkg.Requires)),
	}, nil
}

// filterRealRequires drops rpmlib(...) pseudo-requires — every modern
// RPM carries a handful of these (e.g. "rpmlib(CompressedFileNames)")
// encoding payload-format capabilities the local rpm/dnf already
// implements; they add no useful dependency-resolution information for
// a tenant's own small private repo and would just be noise in the
// synthesized primary.xml's rpm:requires list.
func filterRealRequires(deps []rpmheader.Dependency) []rpmheader.Dependency {
	out := make([]rpmheader.Dependency, 0, len(deps))
	for _, d := range deps {
		if d.Flags&rpmheader.FlagRpmlib != 0 {
			continue
		}
		out = append(out, d)
	}
	return out
}

func convertDependencies(deps []rpmheader.Dependency) []rpmpackage.Dependency {
	out := make([]rpmpackage.Dependency, len(deps))
	for i, d := range deps {
		epoch, version, release := d.EVR()
		out[i] = rpmpackage.Dependency{
			Name:    d.Name,
			Flags:   dependencyFlag(d.Flags),
			Epoch:   epoch,
			Version: version,
			Release: release,
		}
	}
	return out
}

// dependencyFlag maps rpm's comparison bits to a label, combined LE/GE
// checked before the L/G/E bits they're built from.
func dependencyFlag(flags uint32) rpmpackage.DependencyFlag {
	const le, ge = rpmheader.FlagLess | rpmheader.FlagEqual, rpmheader.FlagGreater | rpmheader.FlagEqual
	switch {
	case flags&le == le:
		return rpmpackage.FlagLesserOrEqual
	case flags&rpmheader.FlagLess != 0:
		return rpmpackage.FlagLesser
	case flags&ge == ge:
		return rpmpackage.FlagGreaterOrEqual
	case flags&rpmheader.FlagGreater != 0:
		return rpmpackage.FlagGreater
	case flags&rpmheader.FlagEqual != 0:
		return rpmpackage.FlagEqual
	default:
		return rpmpackage.FlagNone
	}
}
