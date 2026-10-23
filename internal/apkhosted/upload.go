package apkhosted

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkpackage"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	apkregistry "github.com/kurra-dev/kurra/internal/registry/apk"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// formAllowance bounds the multipart framing and small fields around the "apk"
// file.
const formAllowance int64 = 64 << 10

// publishAttempts bounds how often an upload writes its file again because a
// cleanup deleted it before the package was listed.
const publishAttempts = 3

// noArch is the architecture of a package that runs anywhere: it is listed in
// the index of every architecture the registry accepts.
const noArch = "noarch"

// RegistryLookup finds a registry of a tenant by id (registries.Store).
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
	// GetAny also finds a removed registry, for a purge.
	GetAny(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// RegisterRoutes registers the admin-API endpoints of a hosted apk registry:
// the package upload and the listing of its repositories and packages, the
// membership of a package in repositories, the two steps of the signing
// handshake of a registry with tenant signing (fetch a repository's pending
// index, upload its signature) and the removal calls. apk has no public write
// protocol to mimic.
func (h *Handler) RegisterRoutes(admin *gin.RouterGroup, regs RegistryLookup) {
	if regs == nil {
		return
	}
	g := admin.Group("/tenants/:tenant_id/registries/:registry_id")
	write := api.RequireAdminPermission(rbac.PermissionApkPublish)
	g.POST("/apk-packages", write, h.uploadHandler(regs))
	g.POST("/apk-packages/repositories/add", write, h.addToReposHandler(regs))
	g.POST("/apk-packages/repositories/remove", api.RequireAdminPermission(rbac.PermissionApkDelete), h.removeFromReposHandler(regs))
	g.GET("/apk/repositories", write, h.repositoriesHandler(regs))
	g.GET("/apk/repositories/:branch/:repo/:arch/packages", write, h.packagesHandler(regs))
	g.GET("/apk/repositories/:branch/:repo/:arch/pending-index", write, h.pendingIndexHandler(regs))
	g.PUT("/apk/repositories/:branch/:repo/:arch/pending-index/signature", write, h.signatureHandler(regs))
	h.registerRemovalRoutes(g.Group("/apk-packages"), regs)
}

// hostedApkRegistry loads the hosted apk registry of the request, writing the
// error and returning false when there is none. includeRemoved also finds a
// removed registry.
func hostedApkRegistry(c *gin.Context, regs RegistryLookup, includeRemoved bool) (registries.Registry, bool) {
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
	if err != nil || reg.Ecosystem != ecosystem.Apk {
		if err != nil && !errors.Is(err, registries.ErrNotFound) {
			api.WriteInternalError(c, err, "apk registry lookup")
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

// repoRefs expands a branch, repository names and a package architecture into
// the repositories the package is listed in: a noarch package goes into the
// repository of every architecture the registry accepts, any other package into
// its own. It returns a message when the request names something the registry
// does not have.
func repoRefs(reg registries.Registry, branch string, repos, archs []string, pkgArch string) ([]apkpackage.RepoRef, string) {
	have := registries.ApkHostedRepositories(reg.Settings)
	accepted := registries.ApkHostedArchitectures(reg.Settings)
	if len(repos) == 0 {
		def := registries.DefaultApkRepository
		if !slices.Contains(have, def) {
			def = have[0]
		}
		repos = []string{def}
	}
	if pkgArch == noArch {
		if len(archs) == 0 {
			archs = accepted
		}
	} else {
		if len(archs) > 0 && (len(archs) != 1 || archs[0] != pkgArch) {
			return nil, "architectures must name the package's architecture " + pkgArch
		}
		archs = []string{pkgArch}
	}
	var out []apkpackage.RepoRef
	for _, r := range repos {
		if !slices.Contains(have, r) {
			return nil, fmt.Sprintf("repository %q is not one of the registry's repositories (%s)", r, strings.Join(have, ", "))
		}
		for _, a := range archs {
			if !slices.Contains(accepted, a) {
				return nil, fmt.Sprintf("architecture %q is not one of the registry's architectures (%s)", a, strings.Join(accepted, ", "))
			}
			ref := apkpackage.RepoRef{Branch: branch, Repo: r, Arch: a}
			if apkregistry.ParsePath(ref.String()+"/"+apkregistry.IndexFile).Kind != apkregistry.KindIndex {
				return nil, fmt.Sprintf("%s is not a valid branch, repository and architecture", ref)
			}
			if !slices.Contains(out, ref) {
				out = append(out, ref)
			}
		}
	}
	return out, ""
}

// splitList splits comma separated values, dropping empty ones.
func splitList(values ...string) []string {
	var out []string
	for _, v := range values {
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// spooledApk is the uploaded file, streamed to a temporary file while it was
// hashed, so memory use does not depend on its size.
type spooledApk struct {
	file   *os.File
	name   string
	size   int64
	sha256 string

	branch string
	repos  []string
}

// close removes the temporary file.
func (s *spooledApk) close() {
	if s.file != nil {
		_ = s.file.Close()
		_ = os.Remove(s.file.Name())
	}
}

// spool copies r into a temporary file, hashing as it goes. The caller closes
// the spooledApk, also after an error. The file stays open for reading.
func (s *spooledApk) spool(filename string, r io.Reader) error {
	if s.file != nil {
		return errors.New("more than one apk part")
	}
	tmp, err := os.CreateTemp("", "kurra-apk-upload-*.apk")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	s.file, s.name = tmp, filename
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, sum), r)
	if err != nil {
		return err
	}
	s.size = n
	s.sha256 = hex.EncodeToString(sum.Sum(nil))
	return nil
}

// readUpload reads the upload: a multipart form whose "apk" part is the file
// (streamed to a temporary file as it arrives, at most maxApk bytes) beside the
// small "branch" and "repositories" fields, or a raw body holding the file with
// those given as query parameters. Writes 413 (or 400) and returns false when it
// can't. The caller closes up, also after a failure.
func readUpload(c *gin.Context, maxApk int64, up *spooledApk) bool {
	tooLarge := func() bool {
		api.WriteError(c, http.StatusRequestEntityTooLarge, api.CodeBadRequest, fmt.Sprintf("apk file too large: limit is %d bytes", maxApk))
		return false
	}
	badRequest := func(err error) bool {
		api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("invalid upload: %v", err))
		return false
	}
	bodyLimit := maxApk + formAllowance
	if c.Request.ContentLength > bodyLimit {
		return tooLarge()
	}
	up.branch = strings.TrimSpace(c.Query("branch"))
	up.repos = splitList(c.QueryArray("repositories")...)

	mediaType, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if !strings.HasPrefix(mediaType, "multipart/") {
		filename := ""
		if q := c.Query("filename"); q != "" {
			filename = path.Base(q)
		}
		err := up.spool(filename, registry.NewBoundedReader(c.Request.Body, maxApk))
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge()
		}
		if err != nil {
			return badRequest(err)
		}
		return true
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
		if part.FormName() == "apk" && part.FileName() != "" && up.file == nil {
			err = up.spool(path.Base(part.FileName()), registry.NewBoundedReader(part, maxApk))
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
		case "branch":
			up.branch = strings.TrimSpace(string(data))
		case "repositories", "repository":
			up.repos = append(up.repos, splitList(string(data))...)
		}
	}
}

// verifyPackageSignature checks the package's own signature against the
// registry's RSA keys. With no key registered nothing can be checked and the
// package is accepted; with any registered, the package must carry a signature
// one of them verifies. It returns the name of the key that signed ("" when
// unchecked) and a message when the package is refused.
func verifyPackageSignature(keys []signingkeys.Key, p *apkfile.Package) (string, string) {
	rsaKeys := signingkeys.RSAKeys(keys)
	if len(rsaKeys) == 0 {
		return "", ""
	}
	sig := p.Signature
	if sig == nil {
		return "", "the registry has signing keys registered, and the package is not signed"
	}
	cands := signingkeys.RSAKeysNamed(rsaKeys, sig.KeyName)
	if len(cands) == 0 {
		cands = rsaKeys
	}
	if _, err := signingkeys.VerifyRSA(cands, p.SignedBytes(), sig.Sig, sig.Algo.Hash()); err != nil {
		return "", "the package signature does not verify against the registry's signing keys: " + err.Error()
	}
	return sig.KeyName, ""
}

// @Summary		Upload an .apk package to a hosted apk registry
// @Description	Requires the `admin` role on `tenant_id`, and a license that includes hosted
// @Description	registries for the organization. Either a multipart form with the file in the
// @Description	"apk" part, or the raw .apk as the request body with an optional `filename` query
// @Description	parameter. `branch` (required, for example `v3.20` or `edge`) and `repositories`
// @Description	(comma separated, default `main`) are form fields or query parameters; every other
// @Description	field is read from the package's own `.PKGINFO`. The file name, when given, must be
// @Description	`name-version.apk`. The architecture must be one the registry accepts (its
// @Description	`architectures` setting) or `noarch`, which is listed in the index of every accepted
// @Description	architecture. When RSA signing keys are registered on the registry the package must
// @Description	carry a signature one of them verifies, or the upload is a 422; with none registered
// @Description	the package signature is not checked. A package already published with other
// @Description	content, or already listed in one of the repositories, is a 409; the same package with
// @Description	the same content can be listed in more repositories (a promotion). With strict mode
// @Description	on (the default) the package name must be covered by one of the registry's
// @Description	reservations, or the upload is a 403. A name a mirror of the tenant already lists is
// @Description	a 409 unless a `registries:admin` user recorded an override. Once the package is
// @Description	listed its name is recorded as hosted, and the tenant's mirrors stop serving it. kurra
// @Description	regenerates the APKINDEX of each repository the package is listed in: the registry
// @Description	serves it at once, or, with tenant signing, once the signature of the pending index is
// @Description	uploaded.
// @Tags			publish
// @Accept			mpfd
// @Accept			application/vnd.apk
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Hosted apk registry ID"
// @Param			branch			query	string	false	"Branch to list the package in (or form field)"
// @Param			repositories	query	string	false	"Comma separated repositories (default main; or form field)"
// @Param			filename		query	string	false	"File name of a raw upload"
// @Param			apk				formData	file	false	"The .apk file"
// @Success		201	{object}	object	"{ok, name, version, arch, filename, sha256, repositories: [{branch, repo, arch, snapshot_revision, snapshot_state}]}"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: missing file or branch"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: not licensed, or strict mode is on and no reservation covers the name"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the package exists with other content or is listed already, the package was removed, the name is already listed by a mirror of the tenant and has no override, or the registry is a mirror"
// @Failure		413	{object}	api.ErrorEnvelope	"apk file too large"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid .apk, file name, branch, repository or architecture, or the signature does not verify"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apk-packages [post]
func (h *Handler) uploadHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		maxApk := h.maxUploadBytes()
		reg, ok := hostedApkRegistry(c, regs, false)
		if !ok {
			return
		}
		if !h.licensed(c, "hosted apk package publishing") {
			return
		}
		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)

		var up spooledApk
		defer up.close()
		if !readUpload(c, maxApk, &up) {
			return
		}
		if up.file == nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "missing \"apk\" form field or request body")
			return
		}
		if up.branch == "" {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "missing branch")
			return
		}

		invalid := func(field, message string) {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, message,
				api.FieldError{Field: field, Message: message})
		}
		if _, err := up.file.Seek(0, io.SeekStart); err != nil {
			api.WriteInternalError(c, err, "read upload")
			return
		}
		parsed, err := apkfile.Parse(up.file)
		if err != nil {
			invalid("apk", "must be a valid .apk package: "+err.Error())
			return
		}
		info := parsed.Info
		wantName := apkpackage.FileName(info.Name, info.Version)
		if up.name != "" && up.name != wantName {
			invalid("apk", fmt.Sprintf("the file name %q does not match the package, which is %q", up.name, wantName))
			return
		}
		key, err := apkpackage.VersionKey(info.Version)
		if err != nil {
			invalid("apk", "the package version is not valid: "+err.Error())
			return
		}
		repos, msg := repoRefs(reg, up.branch, up.repos, nil, info.Arch)
		if msg != "" {
			invalid("repositories", msg)
			return
		}

		keys, err := h.Keys.List(ctx, reg.TenantID, reg.ID)
		if err != nil {
			api.WriteInternalError(c, err, "list signing keys")
			return
		}
		signedBy, msg := verifyPackageSignature(keys, parsed)
		if msg != "" {
			invalid("apk", msg)
			return
		}

		pkg := apkpackage.Package{
			Name: info.Name, Version: info.Version, VersionKey: key, Arch: info.Arch,
			Checksum: parsed.IndexChecksum(), SHA256: up.sha256, SizeBytes: up.size,
			SignatureKey: signedBy, Entry: parsed.IndexEntry(up.size), PublishedBy: principal.UserID,
		}

		if !h.checkReserved(c, reg, pkg.Name) || !h.checkGuardrail(c, reg, pkg.Name) ||
			!h.checkGovernance(c, reg, pkg.Name, versionLabel(pkg), up.size, up.sha256) {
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
		var published apkpackage.Package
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
				slog.WarnContext(ctx, "apk upload: storing the file failed", "package", pkg.FileName(), "err", err)
				api.WriteInternalError(c, err, "store apk package")
				return
			}
			published, err = h.Store.PublishPackageChecked(ctx, reg.TenantID, reg.ID, repos, pkg, present)
			if !errors.Is(err, apkpackage.ErrBlobMissing) {
				break
			}
		}
		switch {
		case err == nil:
		case errors.Is(err, apkpackage.ErrPackageExists):
			// A re-run of an upload heals a name whose recording failed.
			h.recordEverHosted(c, reg, pkg.Name)
			api.WriteError(c, http.StatusConflict, api.CodeConflict,
				"cannot publish over the previously published package: the same name, version and architecture exists with other content or is listed in one of these repositories already")
			return
		case errors.Is(err, apkpackage.ErrPackageRemoved):
			api.WriteError(c, http.StatusConflict, api.CodeConflict, "this package was removed and cannot be published again; publish a new version")
			return
		case errors.Is(err, apkpackage.ErrNoRepo):
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "no repository to list the package in")
			return
		default:
			slog.WarnContext(ctx, "apk upload failed", "package", pkg.FileName(), "err", err)
			api.WriteInternalError(c, err, "publish apk package")
			return
		}

		// The package is listed whatever happens next. A failed regeneration
		// is retried by the next read or upload, which finds the snapshot
		// behind the repository's change counter.
		h.recordEverHosted(c, reg, published.Name)
		switch {
		case signedBy != "":
			h.Gateway.RecordHostedVerification(ctx, reg.TenantID, art.StorageKey, signature.StateVerified, signedBy, "")
		case parsed.Signature == nil:
			h.Gateway.RecordHostedVerification(ctx, reg.TenantID, art.StorageKey, signature.StateUnsigned, "", "the package carries no signature")
		default:
			h.Gateway.RecordHostedVerification(ctx, reg.TenantID, art.StorageKey, signature.StateUnverifiable, "", "no RSA signing key is registered on this registry to verify it against")
		}
		h.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventPublish, Name: published.Name, Version: versionLabel(published), Outcome: hosted.OutcomeSuccess, Bytes: up.size,
			Detail: "branch=" + up.branch + " repositories=" + strings.Join(repoNames(repos), ",") + " filename=" + published.FileName() + " sha256=" + published.SHA256,
		})
		c.JSON(http.StatusCreated, gin.H{
			"ok": true, "name": published.Name, "version": published.Version, "arch": published.Arch,
			"filename": published.FileName(), "sha256": published.SHA256,
			"repositories": h.regenerateRepos(ctx, reg, repos),
		})
	}
}

func repoNames(repos []apkpackage.RepoRef) []string {
	var out []string
	for _, r := range repos {
		if !slices.Contains(out, r.Repo) {
			out = append(out, r.Repo)
		}
	}
	return out
}

// repoState is a repository as the admin API reports the result of a change to
// it: the snapshot the change produced, or "stale" when it could not be
// generated now.
type repoState struct {
	Branch string `json:"branch"`
	Repo   string `json:"repo"`
	Arch   string `json:"arch"`
	// SnapshotRevision and SnapshotState describe the pending snapshot of a
	// registry with tenant signing, otherwise the active one.
	SnapshotRevision int64  `json:"snapshot_revision,omitempty"`
	SnapshotState    string `json:"snapshot_state,omitempty"`
}

// regenerateRepos brings each repository up to date and reports the snapshot it
// ends up with.
func (h *Handler) regenerateRepos(ctx context.Context, reg registries.Registry, repos []apkpackage.RepoRef) []repoState {
	out := make([]repoState, 0, len(repos))
	for _, ref := range repos {
		st := repoState{Branch: ref.Branch, Repo: ref.Repo, Arch: ref.Arch}
		if err := h.regenerate(ctx, reg, ref); err != nil {
			slog.WarnContext(ctx, "apk index regeneration failed", "registry_id", reg.ID, "repository", ref.String(), "err", err)
			st.SnapshotState = "stale"
			out = append(out, st)
			continue
		}
		var snap apkpackage.Snapshot
		var err error
		if registries.ApkSigning(reg.Settings) == registries.SigningTenant {
			snap, err = h.Store.PendingSnapshot(ctx, reg.TenantID, reg.ID, ref)
		} else {
			snap, err = h.Store.ActiveSnapshot(ctx, reg.TenantID, reg.ID, ref)
		}
		if err == nil {
			st.SnapshotRevision, st.SnapshotState = snap.Revision, snap.State
		}
		out = append(out, st)
	}
	return out
}

// snapshotSummary is a snapshot as the repositories listing reports it.
type snapshotSummary struct {
	Revision int64  `json:"revision"`
	State    string `json:"state"`
	Created  string `json:"created_at"`
	SignedBy string `json:"signed_by,omitempty"`
	Signed   bool   `json:"signed"`
}

func summarize(s apkpackage.Snapshot) *snapshotSummary {
	return &snapshotSummary{
		Revision: s.Revision, State: s.State, Created: s.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		SignedBy: s.SignedBy, Signed: s.SignedKey != "",
	}
}

// @Summary		List the repositories of a hosted apk registry
// @Description	Requires the `admin` role on `tenant_id`. Each repository (branch, repository and
// @Description	architecture) reports the index it serves (`active`) and, with tenant signing, the one
// @Description	waiting for a signature (`pending`).
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Hosted apk registry ID"
// @Success		200	{object}	object	"{repositories: [{branch, repo, arch, generation, active, pending}]}"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apk/repositories [get]
func (h *Handler) repositoriesHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedApkRegistry(c, regs, false)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		repos, err := h.Store.ListRepos(ctx, reg.TenantID, reg.ID)
		if err != nil {
			api.WriteInternalError(c, err, "list apk repositories")
			return
		}
		type repoView struct {
			Branch     string           `json:"branch"`
			Repo       string           `json:"repo"`
			Arch       string           `json:"arch"`
			Generation int64            `json:"generation"`
			Active     *snapshotSummary `json:"active"`
			Pending    *snapshotSummary `json:"pending"`
		}
		out := make([]repoView, 0, len(repos))
		for _, r := range repos {
			if err := h.regenerate(ctx, reg, r.RepoRef); err != nil {
				slog.WarnContext(ctx, "apk index regeneration failed", "registry_id", reg.ID, "repository", r.String(), "err", err)
			}
			v := repoView{Branch: r.Branch, Repo: r.Repo, Arch: r.Arch, Generation: r.Generation}
			if snap, err := h.Store.ActiveSnapshot(ctx, reg.TenantID, reg.ID, r.RepoRef); err == nil {
				v.Active = summarize(snap)
			} else if !errors.Is(err, apkpackage.ErrNotFound) {
				api.WriteInternalError(c, err, "apk active snapshot")
				return
			}
			if snap, err := h.Store.PendingSnapshot(ctx, reg.TenantID, reg.ID, r.RepoRef); err == nil {
				v.Pending = summarize(snap)
			} else if !errors.Is(err, apkpackage.ErrNotFound) {
				api.WriteInternalError(c, err, "apk pending snapshot")
				return
			}
			out = append(out, v)
		}
		c.JSON(http.StatusOK, gin.H{"repositories": out})
	}
}

// repoParam reads and validates the repository named by the path parameters
// of a request.
func repoParam(c *gin.Context) (apkpackage.RepoRef, bool) {
	ref := apkpackage.RepoRef{Branch: c.Param("branch"), Repo: c.Param("repo"), Arch: c.Param("arch")}
	if apkregistry.ParsePath(ref.String()+"/"+apkregistry.IndexFile).Kind != apkregistry.KindIndex {
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "unknown repository")
		return ref, false
	}
	return ref, true
}

// @Summary		List the packages a repository of a hosted apk registry lists
// @Description	Requires the `admin` role on `tenant_id`. The packages in the repository's next
// @Description	index, removed ones left out.
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Hosted apk registry ID"
// @Param			branch			path	string	true	"Branch"
// @Param			repo			path	string	true	"Repository"
// @Param			arch			path	string	true	"Architecture"
// @Success		200	{object}	object	"{packages: [{name, version, arch, filename, sha256, size_bytes, signature_key, published_by, created_at}]}"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry or repository"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apk/repositories/{branch}/{repo}/{arch}/packages [get]
func (h *Handler) packagesHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedApkRegistry(c, regs, false)
		if !ok {
			return
		}
		ref, ok := repoParam(c)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		if _, err := h.Store.GetRepo(ctx, reg.TenantID, reg.ID, ref); err != nil {
			if errors.Is(err, apkpackage.ErrNotFound) {
				api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "unknown repository")
				return
			}
			api.WriteInternalError(c, err, "apk repository lookup")
			return
		}
		listed, err := h.Store.ListListed(ctx, reg.TenantID, reg.ID, ref)
		if err != nil {
			api.WriteInternalError(c, err, "list apk packages")
			return
		}
		type packageView struct {
			Name         string `json:"name"`
			Version      string `json:"version"`
			Arch         string `json:"arch"`
			Filename     string `json:"filename"`
			SHA256       string `json:"sha256"`
			SizeBytes    int64  `json:"size_bytes"`
			SignatureKey string `json:"signature_key,omitempty"`
			PublishedBy  string `json:"published_by,omitempty"`
			CreatedAt    string `json:"created_at"`
		}
		out := make([]packageView, 0, len(listed))
		for _, p := range listed {
			out = append(out, packageView{
				Name: p.Name, Version: p.Version, Arch: p.Arch, Filename: p.FileName(), SHA256: p.SHA256, SizeBytes: p.SizeBytes,
				SignatureKey: p.SignatureKey, PublishedBy: p.PublishedBy, CreatedAt: p.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			})
		}
		c.JSON(http.StatusOK, gin.H{"packages": out})
	}
}
