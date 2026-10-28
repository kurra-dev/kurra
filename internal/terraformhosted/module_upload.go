package terraformhosted

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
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
// @Description	Requires the `terraform:publish` permission on `tenant_id`. Every attempt, refused
// @Description	ones included, is audited. Multipart form: "namespace", "name", "system"
// @Description	(the module's target provider, such as "aws"), "version" (a semantic version, with
// @Description	or without a leading "v"; build metadata such as 1.0.0+build is kept for display
// @Description	and ignored for identity) and "archive" (the module as a gzip-compressed tar
// @Description	archive with its .tf files at the root). Addresses are case-insensitive and stored
// @Description	in lowercase. A release cannot be uploaded twice, in any spelling of its version,
// @Description	nor again after it was removed. With strict mode on (the default) the
// @Description	namespace must be reserved on the registry, or the upload is a 403. Once
// @Description	the version is stored the module is recorded as hosted. A Terraform address
// @Description	carries the registry's own host, so a public module of the same name on a
// @Description	mirror is a different address and is not checked or refused.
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
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: missing the terraform:publish permission, or strict mode is on and no reservation covers the namespace"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: version already published or removed, upload in progress, or the registry is a mirror"
// @Failure		413	{object}	api.ErrorEnvelope	"module archive too large"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/terraform-modules [post]
func (e *Handler) moduleUploadHandler(regs RegistryLookup) gin.HandlerFunc {
	maxArchive := e.maxModuleBytes()
	return func(c *gin.Context) {
		reg, ok := hostedTerraformRegistry(c, regs, "modules", false)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		u := e.newUpload(c, reg, "upload module")
		if !u.authorize() {
			return
		}

		var up upload
		defer up.close()
		if !readUpload(u, &up, uploadLimits{
			body:     maxArchive + formAllowance,
			file:     func(field string) (int64, bool) { return maxArchive, field == "archive" },
			maxFiles: 1,
		}) {
			return
		}
		namespace, name, system := strings.ToLower(up.field("namespace")), strings.ToLower(up.field("name")), strings.ToLower(up.field("system"))
		if namespace != "" && name != "" && system != "" {
			u.name = terraformpackage.ModuleName(namespace, name, system)
		}
		u.version = up.field("version")
		if namespace == "" || name == "" || system == "" || up.field("version") == "" {
			u.invalid("missing namespace, name, system, or version")
			return
		}
		for field, value := range map[string]string{"namespace": namespace, "name": name, "system": system} {
			if !addressPattern.MatchString(value) {
				u.invalid(field + " must be letters and digits with - and _ inside, at most 64 characters")
				return
			}
		}
		versionKey, err := terraformpackage.VersionKey(up.field("version"))
		if err != nil {
			u.invalid("version must be a semantic version such as 1.2.3: " + err.Error())
			return
		}
		archive := firstFile(up.files["archive"])
		if archive == nil {
			u.invalid("missing \"archive\" form field")
			return
		}
		if archive.size == 0 {
			u.invalid("empty archive")
			return
		}
		if err := validateModuleArchive(archive.file.Name()); err != nil {
			u.invalid("invalid module archive: " + err.Error())
			return
		}
		if !u.checkReserved(u.name) {
			return
		}

		display := terraformpackage.DisplayVersion(up.field("version"))
		u.version = display
		if !u.checkGovernance(u.name, display, archive.name, archive.size, archive.sha256) {
			return
		}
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
		if errors.Is(err, terraformpackage.ErrVersionExists) {
			// A re-run of an upload heals a name whose recording failed.
			u.recordEverHosted(u.name)
		}
		if !u.publishError(err, "module", u.name, display) {
			return
		}
		u.recordEverHosted(u.name)
		u.published(u.name, display, archive.size, "sha256="+archive.sha256+" size="+strconv.FormatInt(archive.size, 10))
		c.JSON(http.StatusCreated, gin.H{"ok": true, "namespace": namespace, "name": name, "system": system, "version": display})
	}
}

func firstFile(files []*spooled) *spooled {
	if len(files) == 0 {
		return nil
	}
	return files[0]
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
	seen := map[string]struct{}{}
	links := map[string]string{}     // symlink path -> target
	hardlinks := map[string]string{} // hard link path -> target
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
		key := foldName(name)
		if name != "." {
			if _, dup := seen[key]; dup && (hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink || links[key] != "" || hardlinks[key] != "") {
				return fmt.Errorf("link %q is repeated in the archive", hdr.Name)
			}
			seen[key] = struct{}{}
		}
		switch hdr.Typeflag {
		case tar.TypeSymlink:
			if hdr.Linkname == "" || path.IsAbs(hdr.Linkname) {
				return fmt.Errorf("symbolic link %q points outside the archive", hdr.Name)
			}
			links[key] = hdr.Linkname
		case tar.TypeLink:
			if hdr.Linkname == "" || path.IsAbs(hdr.Linkname) {
				return fmt.Errorf("hard link %q points outside the archive", hdr.Name)
			}
			hardlinks[key] = hdr.Linkname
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
	if err := validateLinks(seen, links, hardlinks); err != nil {
		return err
	}
	if !hasConfig {
		return errors.New("no .tf or .tf.json file at the archive root; Terraform installs the root of the archive as the module")
	}
	return nil
}

// maxLinkHops caps how many symbolic links resolving one path may follow.
const maxLinkHops = 40

// foldName case-folds an entry name, so links are matched the way a
// case-insensitive file system would.
func foldName(s string) string {
	return strings.ToLower(strings.ToUpper(s))
}

// validateLinks checks the links of an archive against a virtual tree of its
// entries: no entry may sit under a symbolic link, and every link must
// resolve, following chains of links, to a path inside the archive root.
func validateLinks(entries map[string]struct{}, links, hardlinks map[string]string) error {
	if len(links) == 0 && len(hardlinks) == 0 {
		return nil
	}
	for name := range entries {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if _, ok := links[dir]; ok {
				return fmt.Errorf("entry %q is written through the symbolic link %q", name, dir)
			}
		}
	}
	for name, target := range links {
		if err := resolveLink(links, path.Dir(name), target); err != nil {
			return fmt.Errorf("symbolic link %q: %v", name, err)
		}
	}
	for name, target := range hardlinks {
		if err := resolveLink(links, "", target); err != nil {
			return fmt.Errorf("hard link %q: %v", name, err)
		}
	}
	return nil
}

// resolveLink walks target from dir, following any symbolic link on the way,
// and fails when it leaves the archive root or follows too many links.
func resolveLink(links map[string]string, dir, target string) error {
	var cur []string
	if dir != "." && dir != "" {
		cur = strings.Split(dir, "/")
	}
	pending := strings.Split(target, "/")
	hops := 0
	for len(pending) > 0 {
		c := pending[0]
		pending = pending[1:]
		switch c {
		case "", ".":
		case "..":
			if len(cur) == 0 {
				return errors.New("points outside the archive")
			}
			cur = cur[:len(cur)-1]
		default:
			cur = append(cur, c)
			next, ok := links[foldName(strings.Join(cur, "/"))]
			if !ok {
				continue
			}
			if hops++; hops > maxLinkHops {
				return errors.New("follows too many links")
			}
			if path.IsAbs(next) {
				return errors.New("points outside the archive")
			}
			cur = cur[:len(cur)-1]
			pending = append(strings.Split(next, "/"), pending...)
		}
	}
	return nil
}
