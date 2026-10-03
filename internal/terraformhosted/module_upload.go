package terraformhosted

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// maxArchiveEntries and maxUncompressedBytes bound what validating a module
// archive reads, so a small archive cannot expand without limit.
const (
	maxArchiveEntries    = 100_000
	maxUncompressedBytes = 1 << 30
)

// @Summary		Upload a Terraform module to a hosted registry
// @Description	Requires the `admin` role on `tenant_id`, and a license that includes hosted
// @Description	registries for the organization. Multipart form: "namespace", "name", "system"
// @Description	(the module's target provider, such as "aws"), "version" (a semantic version, with
// @Description	or without a leading "v"; build metadata such as 1.0.0+build is kept for display
// @Description	and ignored for identity) and "archive" (the module as a gzip-compressed tar
// @Description	archive with its .tf files at the root). Addresses are case-insensitive and stored
// @Description	in lowercase. A release cannot be uploaded twice, in any spelling of its version,
// @Description	nor again after it was removed.
// @Tags			publish
// @Accept			mpfd
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path		string	true	"Tenant ID"
// @Param			registry_id		path		string	true	"Hosted Terraform registry ID"
// @Param			namespace		formData	string	true	"Module namespace"
// @Param			name			formData	string	true	"Module name"
// @Param			system			formData	string	true	"Target system (provider)"
// @Param			version			formData	string	true	"Semantic version"
// @Param			archive			formData	file	true	"Module archive (.tar.gz)"
// @Success		201	{object}	object	"{ok: true, namespace, name, system, version}"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid fields or archive"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: not licensed"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: version already published or removed, upload in progress, or the registry is a mirror"
// @Failure		413	{object}	api.ErrorEnvelope	"module archive too large"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/terraform-modules [post]
func (e *Handler) moduleUploadHandler(regs RegistryLookup) gin.HandlerFunc {
	maxArchive := e.maxModuleBytes()
	return func(c *gin.Context) {
		reg, ok := e.hostedTerraformRegistry(c, regs, "modules")
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)

		var up upload
		defer up.close()
		if !readUpload(c, &up, uploadLimits{
			body:     maxArchive + formAllowance,
			file:     func(field string) (int64, bool) { return maxArchive, field == "archive" },
			maxFiles: 1,
		}) {
			return
		}
		namespace, name, system := strings.ToLower(up.field("namespace")), strings.ToLower(up.field("name")), strings.ToLower(up.field("system"))
		if namespace == "" || name == "" || system == "" || up.field("version") == "" {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "missing namespace, name, system, or version")
			return
		}
		for field, value := range map[string]string{"namespace": namespace, "name": name, "system": system} {
			if !addressPattern.MatchString(value) {
				api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, field+" must be letters and digits with - and _ inside, at most 64 characters")
				return
			}
		}
		versionKey, err := terraformpackage.VersionKey(up.field("version"))
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "version must be a semantic version such as 1.2.3: "+err.Error())
			return
		}
		archive := firstFile(up.files["archive"])
		if archive == nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "missing \"archive\" form field")
			return
		}
		if archive.size == 0 {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "empty archive")
			return
		}
		if err := validateModuleArchive(archive.file.Name()); err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "invalid module archive: "+err.Error())
			return
		}

		display := terraformpackage.DisplayVersion(up.field("version"))
		v := terraformpackage.Version{
			Version:       display,
			VersionKey:    versionKey,
			ContentDigest: archive.sha256,
			SizeBytes:     archive.size,
			PublishedBy:   principal.UserID,
		}
		art := moduleArtifact(reg, namespace, name, system, display, archive.sha256)
		// The pending version row is the claim: the archive is written only
		// once it is held, so a duplicate is refused before touching storage.
		// The write holds no transaction or lock. PutBlob leaves an existing
		// object at the content-addressed key alone and never deletes it on
		// failure, because another version with the same bytes may rely on it.
		storeArchive := func(ctx context.Context) error {
			f, err := archive.open()
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			return e.Gateway.PutBlob(ctx, principal, art, f, cache.BlobInfo{Size: archive.size, SHA256: archive.sha256})
		}
		_, _, err = e.Store.PublishVersion(c.Request.Context(), reg.TenantID, reg.ID, namespace, name, system, v, storeArchive)
		if !publishError(c, err, "module", terraformpackage.ModuleName(namespace, name, system), display) {
			return
		}
		c.JSON(http.StatusCreated, gin.H{"ok": true, "namespace": namespace, "name": name, "system": system, "version": display})
	}
}

func firstFile(files []*spooled) *spooled {
	if len(files) == 0 {
		return nil
	}
	return files[0]
}

// publishError answers the outcome of a publish and reports whether it
// succeeded.
func publishError(c *gin.Context, err error, kind, name, version string) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, terraformpackage.ErrVersionExists):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "cannot publish over the previously published version (build metadata and a leading v are ignored when versions are compared)")
	case errors.Is(err, terraformpackage.ErrVersionPending):
		c.Header("Retry-After", uploadRetryAfter)
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "another upload of this version is in progress; retry shortly")
	case errors.Is(err, terraformpackage.ErrVersionRemoved):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "this version was removed and cannot be published again; publish a new version")
	case errors.Is(err, terraformpackage.ErrClaimLost):
		c.Header("Retry-After", uploadRetryAfter)
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the upload took too long and was abandoned; nothing was published, run it again")
	case api.IsBucketNotConfigured(err):
		api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeConflict, api.BucketNotConfiguredMessage)
	default:
		slog.WarnContext(c.Request.Context(), "terraform upload failed", "kind", kind, "name", name, "version", version, "err", err)
		api.WriteInternalError(c, err, "publish terraform "+kind)
	}
	return false
}

// validateModuleArchive checks the spooled file at p is a gzip-compressed tar
// archive that Terraform can install as a module: readable end to end, with
// every entry inside the archive root and links that stay inside it, and its
// configuration (a .tf or .tf.json file) at the root, where Terraform looks.
func validateModuleArchive(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return errors.New("not a gzip-compressed tar archive (build it with tar -czf)")
	}
	defer func() { _ = zr.Close() }()

	tr := tar.NewReader(io.LimitReader(zr, maxUncompressedBytes+1))
	var total int64
	entries := 0
	hasConfig := false
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("unreadable tar archive: %v", err)
		}
		if entries++; entries > maxArchiveEntries {
			return fmt.Errorf("more than %d entries", maxArchiveEntries)
		}
		name := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		if path.IsAbs(hdr.Name) || name == ".." || strings.HasPrefix(name, "../") {
			return fmt.Errorf("entry %q is outside the archive root", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeSymlink:
			if linkEscapes(path.Dir(name), hdr.Linkname) {
				return fmt.Errorf("symbolic link %q points outside the archive", hdr.Name)
			}
		case tar.TypeLink:
			if linkEscapes("", hdr.Linkname) {
				return fmt.Errorf("hard link %q points outside the archive", hdr.Name)
			}
		case tar.TypeReg:
			if !strings.Contains(name, "/") && (strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json")) {
				hasConfig = true
			}
		}
		n, err := io.CopyN(io.Discard, tr, maxUncompressedBytes-total+1)
		if err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("unreadable tar archive: %v", err)
		}
		if total += n; total > maxUncompressedBytes {
			return fmt.Errorf("expands to more than %d bytes", int64(maxUncompressedBytes))
		}
	}
	if !hasConfig {
		return errors.New("no .tf or .tf.json file at the archive root; Terraform installs the root of the archive as the module")
	}
	return nil
}

// linkEscapes reports whether a link in dir with the given target leaves the
// archive root.
func linkEscapes(dir, target string) bool {
	if path.IsAbs(target) {
		return true
	}
	resolved := path.Clean(path.Join(dir, target))
	return resolved == ".." || strings.HasPrefix(resolved, "../")
}
