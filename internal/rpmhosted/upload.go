package rpmhosted

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/rpmheader"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// uploadRetryAfter is the Retry-After (seconds) of an upload that found
// another upload of the same package in flight.
const uploadRetryAfter = "5"

// formAllowance bounds the multipart framing around the "rpm" file.
const formAllowance int64 = 64 << 10

// RegistryLookup finds a registry of a tenant by id (registries.Store). GetAny
// also finds a removed registry, for purging its content.
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
	GetAny(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// RegisterRoutes registers the admin-API endpoints of a hosted RPM registry:
// the package upload, the removal, restore and purge of a package, and the two
// steps of the signing handshake of a registry with tenant signing (fetch the
// pending repomd.xml, upload its signature). yum and dnf have no public write
// protocol to mimic.
func (h *Handler) RegisterRoutes(admin *gin.RouterGroup, regs RegistryLookup) {
	if regs == nil {
		return
	}
	g := admin.Group("/tenants/:tenant_id/registries/:registry_id")
	write := api.RequireAdminPermission(rbac.PermissionRPMPublish)
	g.POST("/rpm-packages", write, h.uploadHandler(regs))
	h.registerRemovalRoutes(g.Group("/rpm-packages"), regs)
	g.GET("/rpm/pending-repomd", write, h.pendingRepomdHandler(regs))
	g.PUT("/rpm/pending-repomd/signature", write, h.signatureHandler(regs))
}

// hostedRPMRegistry loads the hosted RPM registry of the request, writing the
// error and returning false when there is none. includeRemoved also finds a
// removed registry, for purging.
func hostedRPMRegistry(c *gin.Context, regs RegistryLookup, includeRemoved bool) (registries.Registry, bool) {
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
	if err != nil || reg.Ecosystem != registries.RPM {
		if err != nil && !errors.Is(err, registries.ErrNotFound) {
			api.WriteInternalError(c, err, "rpm registry lookup")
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

// spooledRPM is the uploaded file, streamed to a temporary file while it was
// hashed, so memory use does not depend on its size.
type spooledRPM struct {
	file   *os.File
	size   int64
	sha256 string
}

// close removes the temporary file.
func (s *spooledRPM) close() {
	if s.file != nil {
		_ = s.file.Close()
		_ = os.Remove(s.file.Name())
	}
}

// spool copies r into a temporary file, hashing as it goes. The caller closes
// the spooledRPM, also after an error. The file stays open for reading.
func (s *spooledRPM) spool(r io.Reader) error {
	if s.file != nil {
		return errors.New("more than one rpm part")
	}
	tmp, err := os.CreateTemp("", "kurra-rpm-upload-*.rpm")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	s.file = tmp
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), r)
	if err != nil {
		return err
	}
	s.size = n
	s.sha256 = hex.EncodeToString(h.Sum(nil))
	return nil
}

// readUpload streams the multipart body, writing the "rpm" file to a
// temporary file as it arrives (at most maxRPM bytes). Writes 413 (or 400)
// and returns false when it can't. The caller closes up, also after a failure.
func readUpload(c *gin.Context, maxRPM int64, up *spooledRPM) bool {
	tooLarge := func() bool {
		api.WriteError(c, http.StatusRequestEntityTooLarge, api.CodeBadRequest, fmt.Sprintf("rpm file too large: limit is %d bytes", maxRPM))
		return false
	}
	badRequest := func(err error) bool {
		api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("invalid multipart upload: %v", err))
		return false
	}
	bodyLimit := maxRPM + formAllowance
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
		if part.FormName() == "rpm" && part.FileName() != "" && up.file == nil {
			err = up.spool(registry.NewBoundedReader(part, maxRPM))
			if errors.Is(err, registry.ErrTooLarge) {
				return tooLarge()
			}
			if err != nil {
				return badRequest(err)
			}
			continue
		}
		// Anything else is ignored, within a small allowance.
		data, err := registry.ReadAllBounded(part, -1, formAllowance-formBytes)
		formBytes += int64(len(data))
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge()
		}
		if err != nil {
			return badRequest(err)
		}
	}
}

var (
	namePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]*$`)
	archPattern = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
)

// maxChangelogEntries bounds how many changelog entries are kept per package:
// more than other.xml carries.
const maxChangelogEntries = 64

// @Summary		Upload an RPM package to a hosted registry
// @Description	Requires the `admin` role on `tenant_id`, and a license that includes hosted
// @Description	registries for the organization. Multipart form: "rpm" (the .rpm file itself:
// @Description	every field is read from its own header, nothing else is taken from the
// @Description	request). A file that is not a valid rpm, or whose signature does not verify
// @Description	against a key registered on the registry, is a 422; an unsigned package is
// @Description	accepted. The same name, version, release and architecture cannot be uploaded
// @Description	twice, whatever the epoch, nor again after it was removed. With strict mode on
// @Description	(the default) the package name must be covered by one of the registry's
// @Description	reservations, or the upload is a 403. The first upload of a name no mirror of the
// @Description	tenant has been told about is checked against the tenant's RPM mirrors: when the
// @Description	package listing of one has a package of that name the upload is a 409, unless a
// @Description	`registries:admin` user recorded an override for the name. Once the package is
// @Description	stored its name is recorded as hosted, and the tenant's mirrors stop serving it.
// @Description	A package that provides or obsoletes a name another hosted registry of the
// @Description	organization reserves is still accepted: the response carries a `warnings` entry
// @Description	for each such name and the match is audited. kurra regenerates the
// @Description	registry's repodata: the registry serves it at once, or, with tenant signing, once
// @Description	the signature of the pending repomd.xml is uploaded.
// @Tags			publish
// @Accept			mpfd
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Hosted RPM registry ID"
// @Param			rpm				formData	file	true	"The .rpm file"
// @Success		201	{object}	object	"{ok, name, epoch, version, release, arch, filename, sha256, snapshot_revision, snapshot_state, warnings}"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: missing rpm form field"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: not licensed, or strict mode is on and no reservation covers the name"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: package already published or removed, upload in progress, the name is already listed by a mirror of the tenant and has no override, or the registry is a mirror"
// @Failure		413	{object}	api.ErrorEnvelope	"rpm file too large"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid rpm file or signature"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/rpm-packages [post]
func (h *Handler) uploadHandler(regs RegistryLookup) gin.HandlerFunc {
	maxRPM := h.maxUploadBytes()
	return func(c *gin.Context) {
		reg, ok := hostedRPMRegistry(c, regs, false)
		if !ok {
			return
		}
		if !h.licensed(c, "hosted RPM package publishing") {
			return
		}
		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)

		var up spooledRPM
		defer up.close()
		if !readUpload(c, maxRPM, &up) {
			return
		}
		if up.file == nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "missing \"rpm\" form field")
			return
		}

		invalid := func(message string) {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, message,
				api.FieldError{Field: "rpm", Message: message})
		}
		parsed, err := rpmheader.Parse(up.file, up.size)
		if err != nil {
			invalid("must be a valid rpm package: " + err.Error())
			return
		}
		pkg, msg := packageFromHeader(parsed)
		if msg != "" {
			invalid(msg)
			return
		}
		keys, err := h.Keys.List(ctx, reg.TenantID, reg.ID)
		if err != nil {
			api.WriteInternalError(c, err, "list signing keys")
			return
		}
		signedBy, err := verifyPackage(keys, up.file, up.size, parsed)
		if err != nil {
			invalid(err.Error())
			return
		}
		pkg.SignedBy = signedBy
		pkg.ContentDigest = up.sha256
		pkg.SizeBytes = up.size
		pkg.PublishedBy = principal.UserID

		if !h.checkReserved(c, reg, pkg.Name) || !h.checkGuardrail(c, reg, pkg.Name) {
			return
		}

		art := packageArtifact(reg, pkg)
		// The pending row is the claim: the file is written only once it is
		// held, so a duplicate is refused before touching storage. The write
		// holds no transaction or lock. PutBlob leaves an existing object at
		// the content-addressed key alone and never deletes it on failure,
		// because another package with the same bytes may rely on it.
		storeRPM := func(ctx context.Context) error {
			f, err := os.Open(up.file.Name())
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			return h.Gateway.PutBlob(ctx, principal, art, f, cache.BlobInfo{Size: up.size, SHA256: up.sha256})
		}
		published, err := h.Store.PublishPackage(ctx, reg.TenantID, reg.ID, pkg, storeRPM)
		switch {
		case err == nil:
		case errors.Is(err, rpmpackage.ErrPackageExists):
			// A re-run of an upload heals a name whose recording failed.
			h.recordEverHosted(c, reg, pkg.Name)
			api.WriteError(c, http.StatusConflict, api.CodeConflict, "cannot publish over the previously published package")
			return
		case errors.Is(err, rpmpackage.ErrPackagePending):
			c.Header("Retry-After", uploadRetryAfter)
			api.WriteError(c, http.StatusConflict, api.CodeConflict, "another upload of this package is in progress; retry shortly")
			return
		case errors.Is(err, rpmpackage.ErrPackageRemoved):
			api.WriteError(c, http.StatusConflict, api.CodeConflict, "this package was removed and cannot be published again; publish a new version")
			return
		case errors.Is(err, rpmpackage.ErrClaimLost):
			c.Header("Retry-After", uploadRetryAfter)
			api.WriteError(c, http.StatusConflict, api.CodeConflict, "the upload took too long and was abandoned; nothing was published, run it again")
			return
		case api.IsBucketNotConfigured(err):
			api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeBucketNotConfigured, api.BucketNotConfiguredMessage)
			return
		default:
			slog.WarnContext(ctx, "rpm upload failed", "package", pkg.FileName(), "err", err)
			api.WriteInternalError(c, err, "publish rpm package")
			return
		}

		// The package is published whatever happens next. A failed
		// regeneration is retried by the next read or upload, which finds the
		// snapshot behind the registry's change counter.
		h.recordEverHosted(c, reg, published.Name)
		h.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventPublish, Name: published.Name, Version: versionLabel(published), Outcome: hosted.OutcomeSuccess, Bytes: up.size,
			Detail: "filename=" + strconv.Quote(published.FileName()) + " sha256=" + published.ContentDigest,
		})
		body := gin.H{
			"ok": true, "name": published.Name, "epoch": published.Epoch, "version": published.Version,
			"release": published.Release, "arch": published.Arch, "filename": published.FileName(), "sha256": published.ContentDigest,
		}
		if warnings := h.warnReservedCapabilities(c, regs, reg, pkg); len(warnings) > 0 {
			body["warnings"] = warnings
		}
		if err := h.regenerate(ctx, reg); err != nil {
			slog.WarnContext(ctx, "rpm repodata regeneration failed", "registry_id", reg.ID, "err", err)
			body["snapshot_state"] = "stale"
			c.JSON(http.StatusCreated, body)
			return
		}
		if registries.RPMSigning(reg.Settings) == registries.SigningTenant {
			if snap, err := h.Store.PendingSnapshot(ctx, reg.TenantID, reg.ID); err == nil {
				body["snapshot_revision"], body["snapshot_state"] = snap.Revision, snap.State
			}
		} else if snap, err := h.Store.ActiveSnapshot(ctx, reg.TenantID, reg.ID); err == nil {
			body["snapshot_revision"], body["snapshot_state"] = snap.Revision, snap.State
		}
		c.JSON(http.StatusCreated, body)
	}
}

// packageFromHeader turns a parsed header into a package to store. It returns
// a message for a package kurra does not host.
func packageFromHeader(p *rpmheader.Package) (rpmpackage.Package, string) {
	switch {
	case !namePattern.MatchString(p.Name):
		return rpmpackage.Package{}, "package name " + quote(p.Name) + " is not valid"
	case !archPattern.MatchString(p.Arch):
		return rpmpackage.Package{}, "architecture " + quote(p.Arch) + " is not valid"
	case p.Arch == "src" || p.Arch == "nosrc":
		return rpmpackage.Package{}, "source packages are not hosted"
	}
	key, err := rpmpackage.VersionKey(p.Version, p.Release, p.Arch)
	if err != nil {
		return rpmpackage.Package{}, "version and release are not valid: " + err.Error()
	}
	out := rpmpackage.Package{
		Name: p.Name, Epoch: p.Epoch, Version: p.Version, Release: p.Release, Arch: p.Arch, VersionKey: key,
		Summary: p.Summary, Description: p.Description, License: p.License,
		Vendor: p.Vendor, Packager: p.Packager, URL: p.URL, SourceRPM: p.SourceRPM,
		BuildTime:     p.BuildTime,
		SizeInstalled: int64(p.InstalledSize), //nolint:gosec // an installed-package size, nowhere near int64's range
		ArchiveSize:   int64(p.ArchiveSize),   //nolint:gosec // likewise
		HeaderStart:   p.HeaderStart, HeaderEnd: p.HeaderEnd,
		Provides: convertDependencies(p.Provides), Requires: convertDependencies(p.Requires),
		Conflicts: convertDependencies(p.Conflicts), Obsoletes: convertDependencies(p.Obsoletes),
		Recommends: convertDependencies(p.Recommends), Suggests: convertDependencies(p.Suggests),
		Supplements: convertDependencies(p.Supplements), Enhances: convertDependencies(p.Enhances),
		Files:     convertFiles(p.Files),
		Changelog: convertChangelog(p.Changelog),
	}
	if !p.BuildTime.IsZero() {
		out.BuildTime = p.BuildTime.UTC().Truncate(time.Second)
	}
	return out, ""
}

func quote(s string) string {
	if len(s) > 64 {
		s = s[:64] + "..."
	}
	return fmt.Sprintf("%q", s)
}

// Bits of an rpm dependency's flags that mean the requirement is needed
// before the package's scripts run (rpm rpmds.h): PREREQ, PRETRANS, POSTTRANS,
// SCRIPT_PRE and SCRIPT_POST.
const preFlags = 1<<5 | 1<<6 | 1<<7 | 1<<9 | 1<<10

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
			Pre:     d.Flags&preFlags != 0,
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

// File mode and flag bits (rpm rpmfi.h, stat.h).
const (
	modeTypeMask = 0o170000
	modeDir      = 0o040000
	fileGhost    = 1 << 6
)

func convertFiles(files []rpmheader.File) []rpmpackage.File {
	out := make([]rpmpackage.File, len(files))
	for i, f := range files {
		kind := rpmpackage.FileRegular
		switch {
		case f.Flags&fileGhost != 0:
			kind = rpmpackage.FileGhost
		case f.Mode&modeTypeMask == modeDir:
			kind = rpmpackage.FileDir
		}
		out[i] = rpmpackage.File{Path: f.Path, Kind: kind}
	}
	return out
}

// convertChangelog keeps the newest entries; the header lists them newest
// first.
func convertChangelog(entries []rpmheader.ChangelogEntry) []rpmpackage.ChangelogEntry {
	if len(entries) > maxChangelogEntries {
		entries = entries[:maxChangelogEntries]
	}
	out := make([]rpmpackage.ChangelogEntry, len(entries))
	for i, e := range entries {
		out[i] = rpmpackage.ChangelogEntry{Time: e.Time, Author: e.Author, Text: e.Text}
	}
	return out
}

// verifyPackage checks every signature of a package against the registry's
// keys and fails closed: a signature that does not parse, is made by a key
// that is not registered, is made with a weak hash, or does not verify refuses
// the upload. An unsigned package is accepted. Header signatures (RSA, DSA and
// the v6 OPENPGP ones) are verified over the main header by internal/signingkeys;
// a header-and-payload signature (the v3 ones older rpm versions add) by the
// registered keys over the whole file. It returns the key ids of the
// signatures that verified.
func verifyPackage(keys []signingkeys.Key, file io.ReaderAt, size int64, p *rpmheader.Package) (string, error) {
	if len(p.Signatures) == 0 {
		return "", nil
	}
	var ids []string
	payloadSigned := false
	for _, s := range p.Signatures {
		if s.Err != nil {
			return "", fmt.Errorf("the package's signature cannot be read: %v", s.Err)
		}
		if !s.HeaderOnly {
			payloadSigned = true
			continue
		}
		header := io.NewSectionReader(file, p.HeaderStart, p.HeaderEnd-p.HeaderStart)
		v, err := signingkeys.VerifyDetachedReader(keys, header, s.Raw)
		if err != nil {
			return "", fmt.Errorf("the package's signature does not verify against the registry's signing keys: %v", err)
		}
		ids = append(ids, fmt.Sprintf("%016X", s.KeyID))
		_ = v
	}
	if payloadSigned {
		ring, err := keyring(keys)
		if err != nil {
			return "", err
		}
		if _, err := rpmheader.Verify(file, size, ring); err != nil {
			return "", fmt.Errorf("the package's signature does not verify against the registry's signing keys: %v", err)
		}
		for _, s := range p.Signatures {
			if !s.HeaderOnly {
				ids = append(ids, fmt.Sprintf("%016X", s.KeyID))
			}
		}
	}
	return strings.Join(uniqueStrings(ids), ","), nil
}

// keyring reads the registered, not revoked keys.
func keyring(keys []signingkeys.Key) (openpgp.EntityList, error) {
	var ring openpgp.EntityList
	for _, k := range keys {
		if k.RevokedAt != nil || k.KeyType == signingkeys.KeyTypeRSA {
			continue
		}
		es, err := openpgp.ReadArmoredKeyRing(strings.NewReader(k.PublicKey))
		if err != nil {
			return nil, fmt.Errorf("registered key %s cannot be read: %v", k.Fingerprint, err)
		}
		ring = append(ring, es...)
	}
	return ring, nil
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
