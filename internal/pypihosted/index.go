package pypihosted

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/hosteddoc"
	"github.com/kurra-dev/kurra/internal/pypiindex"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// uploadTimeLayout is the upload-time format of the simple API: UTC with six
// fractional digits.
const uploadTimeLayout = "2006-01-02T15:04:05.000000Z"

// negotiate picks the representation for the request, writing 406 when
// nothing is acceptable. It marks the response as varying on Accept and
// never cacheable without revalidation.
func negotiate(c *gin.Context) (pypiindex.Format, bool) {
	format, ok := pypiindex.Negotiate(c.GetHeader("Accept"))
	if !ok {
		c.String(http.StatusNotAcceptable, pypiindex.NotAcceptableMessage)
		return format, false
	}
	c.Header("Vary", "Accept")
	c.Header("Cache-Control", "private, no-cache")
	return format, true
}

// indexETag is the strong ETag of one representation of an index. It is
// derived from the identity of the content (the project and its revision, or
// for the root page the registry's projects), the URL the files are served
// under and the representation, so it is distinct per representation and
// changes on every write, and is known before any file is read.
func indexETag(format pypiindex.Format, parts ...any) string {
	h := sha256.New()
	for _, p := range parts {
		_, _ = fmt.Fprintf(h, "%v\x00", p)
	}
	_, _ = h.Write([]byte(format.ContentType))
	return `"` + hex.EncodeToString(h.Sum(nil))[:32] + `"`
}

// fileObjects builds the PEP 691 file objects of files, with their urls under
// registryURL. Versions lists each release once, in the order its first file
// was uploaded. A file whose version mark (nil: none) has a message for is
// marked yanked with it.
func fileObjects(registryURL, name string, files []pypipackage.File, mark func(version string) string) (versions []string, objects []any) {
	versions, objects = []string{}, make([]any, 0, len(files))
	seen := map[string]bool{}
	for _, f := range files {
		if !seen[f.CanonicalVersion] {
			seen[f.CanonicalVersion] = true
			versions = append(versions, f.Version)
		}
		obj := map[string]any{
			"filename":    f.Filename,
			"url":         registryURL + "/files/" + name + "/" + f.Filename,
			"hashes":      map[string]any{"sha256": f.SHA256},
			"size":        f.SizeBytes,
			"upload-time": f.UploadTime.UTC().Format(uploadTimeLayout),
		}
		if f.RequiresPython != "" {
			obj["requires-python"] = f.RequiresPython
		}
		if f.HasMetadata {
			meta := map[string]any{"sha256": f.MetadataSHA256}
			obj["core-metadata"], obj["dist-info-metadata"] = meta, meta
		}
		if f.ProvenanceSHA256 != "" {
			obj["provenance"] = provenanceURL(registryURL, name, f)
		}
		switch {
		case f.Yanked && f.YankedReason != "":
			obj["yanked"] = f.YankedReason
		case f.Yanked:
			obj["yanked"] = true
		}
		if mark != nil {
			if msg := mark(f.Version); msg != "" {
				obj["yanked"] = msg
			}
		}
		objects = append(objects, obj)
	}
	return versions, objects
}

// versionsOf lists each version of files once, with the bytes it holds for
// the cache that keeps it.
func versionsOf(files []pypipackage.File) ([]string, int, error) {
	listed := make([]string, 0, len(files))
	seen := make(map[string]bool, len(files))
	size := 0
	for _, f := range files {
		if !seen[f.Version] {
			seen[f.Version] = true
			listed = append(listed, f.Version)
			size += len(f.Version)
		}
	}
	return listed, size, nil
}

// provenanceURL is where a file's PEP 740 provenance is served.
func provenanceURL(registryURL, name string, f pypipackage.File) string {
	return registryURL + "/integrity/" + name + "/" + url.PathEscape(f.Version) + "/" + url.PathEscape(f.Filename) + "/provenance"
}

// ServeSimpleIndex answers normalizedName's simple-index document (PEP 691
// JSON or PEP 503 HTML per Accept) from the hosted registry reg's files. A
// project the registry has never had is a 404, never a fetch from pypi.org; a
// project whose releases were all removed is a 200 with no files, so a client
// does not read the name as free. A file of a version the governance blocklist
// blocks stays listed, marked yanked with the reason its download gets, as
// the blocklist says when the page is served. The ETag comes from the
// project's revision and those marks.
func (e *Handler) ServeSimpleIndex(c *gin.Context, reg registries.Registry, normalizedName string) {
	ctx := c.Request.Context()

	pkg, err := e.Store.GetPackage(ctx, reg.TenantID, reg.ID, normalizedName)
	if err != nil {
		if errors.Is(err, pypipackage.ErrNotFound) {
			c.String(http.StatusNotFound, "not found")
			return
		}
		slog.WarnContext(ctx, "pypi hosted project lookup failed", "name", normalizedName, "err", err)
		c.String(http.StatusBadGateway, "hosted index unavailable")
		return
	}
	format, ok := negotiate(c)
	if !ok {
		return
	}
	registryURL := api.RegistryPublicURL(c, e.BaseURL, reg)
	etag := indexETag(format, "project", pkg.ID, pkg.Revision, registryURL)
	// Without a blocklist nothing can be marked, so a conditional request is
	// answered before the files are read.
	marks := e.Gateway.HasBlocklist()
	if !marks && api.WriteNotModified(c, etag, time.Time{}) {
		return
	}
	var files []pypipackage.File
	listFiles := func(ctx context.Context) error {
		var err error
		files, err = e.Store.ListFiles(ctx, reg.TenantID, reg.ID, normalizedName)
		return err
	}
	var mark func(string) string
	if marks {
		// The versions of a revision never change, so they are read once.
		key := hosteddoc.Key{RegistryID: reg.ID, Variant: "versions\x00" + pkg.ID, Version: strconv.FormatInt(pkg.Revision, 10)}
		listed, err := e.versions.Get(ctx, key, func(ctx context.Context) ([]string, int, error) {
			if err := listFiles(ctx); err != nil {
				return nil, 0, err
			}
			return versionsOf(files)
		})
		if err != nil {
			slog.WarnContext(ctx, "pypi hosted list files failed", "name", normalizedName, "err", err)
			c.String(http.StatusBadGateway, "hosted index unavailable")
			return
		}
		var marked string
		mark, marked = api.HostedListingMarks(ctx, e.Gateway, api.PrincipalFrom(c), registry.Artifact{Ecosystem: string(reg.Ecosystem), Name: normalizedName}, listed)
		if marked != "" {
			etag = indexETag(format, "project", pkg.ID, pkg.Revision, registryURL, marked)
		}
		if api.WriteNotModified(c, etag, time.Time{}) {
			return
		}
	}
	if files == nil {
		if err := listFiles(ctx); err != nil {
			slog.WarnContext(ctx, "pypi hosted list files failed", "name", normalizedName, "err", err)
			c.String(http.StatusBadGateway, "hosted index unavailable")
			return
		}
	}
	versions, objects := fileObjects(registryURL, normalizedName, files, mark)
	doc := map[string]any{
		"meta":     map[string]any{"api-version": pypiindex.APIVersion},
		"name":     pkg.NormalizedName,
		"versions": versions,
		"files":    objects,
	}
	e.writeIndex(c, format, etag, doc, func() []byte { return pypiindex.RenderHTML(doc, pkg.NormalizedName) })
}

// ServeSimpleRoot answers the simple index's root page: the registry's
// projects, including those whose releases were all removed.
func (e *Handler) ServeSimpleRoot(c *gin.Context, reg registries.Registry) {
	ctx := c.Request.Context()
	format, ok := negotiate(c)
	if !ok {
		return
	}
	pkgs, err := e.Store.ListPackages(ctx, reg.TenantID, reg.ID)
	if err != nil {
		slog.WarnContext(ctx, "pypi hosted project list failed", "registry", reg.ID, "err", err)
		c.String(http.StatusBadGateway, "hosted index unavailable")
		return
	}
	names := make([]string, len(pkgs))
	identity := sha256.New()
	for i, p := range pkgs {
		names[i] = p.NormalizedName
		_, _ = fmt.Fprintf(identity, "%s:%d\x00", p.ID, p.Revision)
	}
	etag := indexETag(format, "root", reg.ID, hex.EncodeToString(identity.Sum(nil)))
	if api.WriteNotModified(c, etag, time.Time{}) {
		return
	}
	e.writeIndex(c, format, etag, pypiindex.RootDocument(names), func() []byte { return pypiindex.RenderRootHTML(names) })
}

// writeIndex writes doc as format with its ETag. The body is buffered, so
// HEAD and a stale validator are answered by the shared conditional helper.
func (e *Handler) writeIndex(c *gin.Context, format pypiindex.Format, etag string, doc map[string]any, html func() []byte) {
	body := []byte(nil)
	if format.IsJSON() {
		var err error
		if body, err = pypiindex.Marshal(doc); err != nil {
			slog.WarnContext(c.Request.Context(), "pypi simple-index encode failed", "err", err)
			c.String(http.StatusInternalServerError, "index encode failed")
			return
		}
	} else {
		body = html()
	}
	api.ServeBuffered(c, format.ContentType, etag, time.Time{}, body)
}
