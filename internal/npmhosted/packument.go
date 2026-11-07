package npmhosted

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
)

const (
	contentTypeFull        = "application/json"
	contentTypeAbbreviated = "application/vnd.npm.install-v1+json"
)

// abbreviatedFields are the version fields an install needs; the abbreviated
// packument (https://github.com/npm/registry/blob/main/docs/responses/package-metadata.md)
// carries only these.
var abbreviatedFields = []string{
	"name", "version", "dependencies", "optionalDependencies", "devDependencies",
	"bundleDependencies", "bundledDependencies", "peerDependencies", "peerDependenciesMeta",
	"bin", "directories", "dist", "engines", "_hasShrinkwrap", "hasInstallScript",
	"deprecated", "os", "cpu", "libc",
}

// topLevelFields are copied from the latest version's manifest to the
// packument itself, as registry.npmjs.org does.
var topLevelFields = []string{"description", "keywords", "homepage", "bugs", "license", "author", "repository"}

// wantsAbbreviated reports whether the request asks for the install-only
// document. `?write=true` always gets the full document: the "_rev" that
// unpublish, deprecate and owner read lives in it, and npm sends the
// abbreviated Accept on that request too.
func wantsAbbreviated(c *gin.Context) bool {
	if c.Query("write") == "true" {
		return false
	}
	return strings.Contains(c.GetHeader("Accept"), contentTypeAbbreviated)
}

// etagFor derives the entity tag from what the package row says changed:
// its id, revision and update time, the base URL the tarball links carry and
// the variant. It needs only the package row, so a conditional request costs
// one indexed read.
func etagFor(pkg npmpackage.Package, base string, abbreviated bool) string {
	h := sha256.New()
	h.Write([]byte(pkg.ID + "|" + pkg.UpdatedAt.UTC().Format(time.RFC3339Nano) + "|" + base))
	h.Write([]byte{0})
	if abbreviated {
		h.Write([]byte{'a'})
	}
	h.Write([]byte(npmpackage.RevString(pkg)))
	return `"` + hex.EncodeToString(h.Sum(nil)[:16]) + `"`
}

// etagMatches implements If-None-Match for a GET: a weak comparison against
// each listed tag, or "*".
func etagMatches(header, etag string) bool {
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimSpace(t)
		if t == "*" || strings.TrimPrefix(t, "W/") == etag {
			return true
		}
	}
	return false
}

// splitNamePath splits the path below the registry prefix into a package
// name and an optional version or dist-tag ("name", "@scope/name",
// "name/1.2.3", "@scope/name/latest").
func splitNamePath(path string) (name, version string, ok bool) {
	parts := strings.Split(path, "/")
	n := 1
	if strings.HasPrefix(path, "@") {
		n = 2
	}
	if len(parts) < n || len(parts) > n+1 {
		return "", "", false
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return "", "", false
		}
	}
	if n == 2 && len(parts[0]) < 2 {
		return "", "", false
	}
	name = strings.Join(parts[:n], "/")
	if len(parts) == n+1 {
		version = parts[n]
	}
	return name, version, true
}

// ServeMetadata serves the packument of a package of the hosted registry reg
// (path is the package name), or one version's document when path is
// "name/version" or "name/dist-tag".
func (e *Handler) ServeMetadata(c *gin.Context, reg registries.Registry, path string) {
	name, version, ok := splitNamePath(path)
	if !ok {
		notFound(c, "Not found")
		return
	}
	pkg, err := e.Store.GetPackage(c.Request.Context(), reg.TenantID, reg.ID, name)
	switch {
	case errors.Is(err, npmpackage.ErrNotFound):
		notFound(c, "Not found")
	case err != nil:
		lookupFailed(c, name, err)
	case version != "":
		e.serveVersion(c, reg, pkg, version)
	default:
		e.servePackument(c, reg, pkg)
	}
}

// servePackument serves the packument of pkg. The revision and update time
// on the package row decide everything cheap: a document rendered for them
// is reused, and only a miss reads the versions. A version the governance
// blocklist blocks stays listed, marked deprecated with the reason its
// download gets, as the blocklist says when the packument is served; the
// marks are part of the ETag. Without a blocklist nothing can be marked, so
// a matching If-None-Match is a 304 before any document is read.
func (e *Handler) servePackument(c *gin.Context, reg registries.Registry, pkg npmpackage.Package) {
	ctx := c.Request.Context()
	base := api.RegistryPublicURL(c, e.BaseURL, reg)
	abbreviated := wantsAbbreviated(c)
	etag := etagFor(pkg, base, abbreviated)
	h := c.Writer.Header()
	validators := func(etag string) bool {
		h.Set("ETag", etag)
		h.Set("Vary", "Accept")
		h.Set("Cache-Control", "private, no-cache")
		if etagMatches(c.GetHeader("If-None-Match"), etag) {
			c.Status(http.StatusNotModified)
			return true
		}
		return false
	}
	marks := e.Gateway.HasBlocklist()
	if !marks && validators(etag) {
		return
	}

	key := docKey{
		registryID: reg.ID, name: pkg.Name, packageID: pkg.ID, rev: pkg.Rev,
		updatedNano: pkg.UpdatedAt.UnixNano(), base: base, abbreviated: abbreviated,
	}
	doc, ok := e.docs.get(key)
	if !ok {
		versions, err := e.Store.ListVersions(ctx, reg.TenantID, reg.ID, pkg.Name)
		if err != nil {
			lookupFailed(c, pkg.Name, err)
			return
		}
		if len(versions) == 0 {
			// Every version was removed (or the first publish is still in
			// flight): the registry keeps the name but serves nothing.
			for _, k := range []string{"ETag", "Vary", "Cache-Control"} {
				h.Del(k)
			}
			notFound(c, "Not found")
			return
		}
		body, err := json.Marshal(buildPackument(base, pkg, versions, abbreviated))
		if err != nil {
			lookupFailed(c, pkg.Name, err)
			return
		}
		doc = renderedDoc{body: body, versions: make([]string, 0, len(versions))}
		for _, v := range versions {
			doc.versions = append(doc.versions, v.Version)
		}
		e.docs.put(key, doc)
	}

	contentType := contentTypeFull
	if abbreviated {
		contentType = contentTypeAbbreviated
	}
	if !marks {
		c.Data(http.StatusOK, contentType, doc.body)
		return
	}
	mark, marked := api.HostedListingMarks(ctx, e.Gateway, api.PrincipalFrom(c), registry.Artifact{Ecosystem: string(reg.Ecosystem), Name: pkg.Name}, doc.versions)
	if marked != "" {
		etag = strings.TrimSuffix(etag, `"`) + "-" + marked + `"`
	}
	if validators(etag) {
		return
	}
	c.Data(http.StatusOK, contentType, e.markedBody(ctx, key, doc, marked, mark))
}

// markedBody is doc's body with mark applied, kept in the document cache
// under the marks' fingerprint so a blocked version costs one re-encoding of
// the packument, not one per request.
func (e *Handler) markedBody(ctx context.Context, key docKey, doc renderedDoc, marked string, mark func(string) string) []byte {
	if mark == nil {
		return doc.body
	}
	key.marks = marked
	if cached, ok := e.docs.get(key); ok {
		return cached.body
	}
	out, _, err := npm.MarkPackument(doc.body, nil, nil, func(version string, _ time.Time) string { return mark(version) })
	if err != nil {
		slog.WarnContext(ctx, "npm hosted packument marking failed; serving unmarked", "name", key.name, "err", err)
		return doc.body
	}
	e.docs.put(key, renderedDoc{body: out})
	return out
}

// serveVersion serves one version's document; version is a published version
// or a dist-tag naming one, as npm clients and registry.npmjs.org use
// ("name/latest").
func (e *Handler) serveVersion(c *gin.Context, reg registries.Registry, pkg npmpackage.Package, version string) {
	ctx := c.Request.Context()
	v, err := e.Store.GetVersion(ctx, reg.TenantID, reg.ID, pkg.Name, version)
	if errors.Is(err, npmpackage.ErrNotFound) {
		target, isTag := pkg.DistTags[version]
		if !isTag {
			notFound(c, "version not found: "+version)
			return
		}
		v, err = e.Store.GetVersion(ctx, reg.TenantID, reg.ID, pkg.Name, target)
		if errors.Is(err, npmpackage.ErrNotFound) {
			notFound(c, "version not found: "+version)
			return
		}
	}
	if err != nil {
		lookupFailed(c, pkg.Name, err)
		return
	}
	c.Header("Vary", "Accept")
	c.JSON(http.StatusOK, versionDocument(api.RegistryPublicURL(c, e.BaseURL, reg), pkg.Name, v))
}

// ServePing answers `npm ping` (GET -/ping): the registry is up.
func (e *Handler) ServePing(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{})
}

// ServeVisibility answers GET -/package/{name}/visibility, which `npm
// publish --provenance` reads (libnpmpublish asks it, and without an
// "--access public" refuses provenance unless the answer says public).
// Hosted registries require a token for everything, so what is published
// here is not reachable by anyone outside the tenant's own access control;
// the answer is the same for every name, existing or not, so a first
// publish passes the check too.
func (e *Handler) ServeVisibility(c *gin.Context, reg registries.Registry, name string) {
	c.JSON(http.StatusOK, gin.H{"public": true})
}

// versionDocument is the document of one published version as the packument
// and the per-version route carry it: the stored manifest, with the identity
// and dist fields derived by the server.
func versionDocument(base, name string, v npmpackage.Version) map[string]any {
	manifest := maps.Clone(v.Manifest)
	if manifest == nil {
		manifest = map[string]any{}
	}
	manifest["name"] = name
	manifest["version"] = v.Version
	manifest["_id"] = name + "@" + v.Version
	manifest["dist"] = npmDistObject(base, name, v.Version, v)
	if v.Deprecated != "" {
		manifest["deprecated"] = v.Deprecated
	} else {
		delete(manifest, "deprecated")
	}
	if _, ok := manifest["hasInstallScript"]; !ok && hasInstallScript(manifest) {
		manifest["hasInstallScript"] = true
	}
	return manifest
}

// hasInstallScript reports whether the manifest runs a script at install
// time; npm records it in the registry document so an install knows without
// unpacking.
func hasInstallScript(manifest map[string]any) bool {
	scripts, _ := manifest["scripts"].(map[string]any)
	for _, s := range []string{"preinstall", "install", "postinstall"} {
		if _, ok := scripts[s]; ok {
			return true
		}
	}
	return false
}

// npmTime is the timestamp format npm registries use in "time".
func npmTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// buildPackument renders the packument of pkg from its ready versions.
// The full document carries "time" (npm's --before and min-release-age read
// it), maintainers and the readme; the abbreviated one only what an install
// needs.
func buildPackument(base string, pkg npmpackage.Package, versions []npmpackage.Version, abbreviated bool) map[string]any {
	distTags := pkg.DistTags
	if distTags == nil {
		distTags = map[string]string{}
	}
	modified := pkg.UpdatedAt
	versionsDoc := make(map[string]any, len(versions))
	times := make(map[string]any, len(versions)+2)
	var latest *npmpackage.Version
	for i, v := range versions {
		doc := versionDocument(base, pkg.Name, v)
		times[v.Version] = npmTime(v.CreatedAt)
		if v.CreatedAt.After(modified) {
			modified = v.CreatedAt
		}
		if v.Version == distTags["latest"] || (latest == nil && distTags["latest"] == "") {
			latest = &versions[i]
		}
		if abbreviated {
			doc = pick(doc, abbreviatedFields)
		} else {
			delete(doc, "readme")
		}
		versionsDoc[v.Version] = doc
	}

	if abbreviated {
		return map[string]any{
			"name":      pkg.Name,
			"modified":  npmTime(modified),
			"dist-tags": distTags,
			"versions":  versionsDoc,
		}
	}

	times["created"] = npmTime(pkg.CreatedAt)
	times["modified"] = npmTime(modified)
	doc := map[string]any{
		"_id":         pkg.Name,
		"_rev":        npmpackage.RevString(pkg),
		"name":        pkg.Name,
		"dist-tags":   distTags,
		"versions":    versionsDoc,
		"time":        times,
		"maintainers": maintainers(versions),
		"readme":      "",
	}
	if latest != nil {
		for _, f := range topLevelFields {
			if val, ok := latest.Manifest[f]; ok {
				doc[f] = val
			}
		}
		if readme, ok := latest.Manifest["readme"].(string); ok {
			doc["readme"] = readme
		}
	}
	return doc
}

func pick(doc map[string]any, fields []string) map[string]any {
	out := make(map[string]any, len(fields))
	for _, f := range fields {
		if val, ok := doc[f]; ok {
			out[f] = val
		}
	}
	return out
}

// maintainers is the distinct {name, email} entries the versions' manifests
// declare, in publish order. kurra has no owner model of its own, so this is
// what publishers wrote, never an invented identity.
func maintainers(versions []npmpackage.Version) []any {
	out := []any{}
	seen := map[string]bool{}
	for _, v := range versions {
		list, _ := v.Manifest["maintainers"].([]any)
		for _, m := range list {
			obj, ok := m.(map[string]any)
			if !ok {
				continue
			}
			n, _ := obj["name"].(string)
			em, _ := obj["email"].(string)
			if n == "" || seen[n+"\x00"+em] {
				continue
			}
			seen[n+"\x00"+em] = true
			entry := map[string]any{"name": n}
			if em != "" {
				entry["email"] = em
			}
			out = append(out, entry)
		}
	}
	return out
}
