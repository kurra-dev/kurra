// Package nugethosted implements api.NuGetHosted — a tenant's own pushed
// NuGet packages, kurra's origin (not a mirror of api.nuget.org) for that
// package id. See docs/nuget/README.md for the tenant-published-vs-mirror
// split this makes on every request.
package nugethosted

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/usage"
)

// nugetPublishedEcosystem scopes a tenant's own pushed packages' storage
// keys away from the api.nuget.org mirror's ("nuget").
const nugetPublishedEcosystem = "nuget-published"

// Handler implements api.NuGetHosted against a Store, Gateway (for .nupkg
// storage), and Usage (for metering).
type Handler struct {
	Store   nugetpackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates pushes behind entitlement.FeatureHostedRegistry —
	// see requireHostedLicensed. Reads and delete are never gated, so a
	// lapsed organization keeps serving and can remove what it pushed.
	// Required: a nil Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// MaxPushBytes caps a pushed .nupkg; 0 means
	// config.DefaultNuGetMaxPushBytes.
	MaxPushBytes int64
}

// nugetMultipartAllowance covers the push body's multipart framing around
// the .nupkg. UNVERIFIED.
const nugetMultipartAllowance int64 = 64 << 10

// nugetMaxNuspecBytes bounds the inflated .nuspec. UNVERIFIED.
const nugetMaxNuspecBytes int64 = 4 << 20

func (e *Handler) maxPushBytes() int64 {
	if e.MaxPushBytes > 0 {
		return e.MaxPushBytes
	}
	return config.DefaultNuGetMaxPushBytes
}

var _ api.NuGetHosted = (*Handler)(nil)

// requireHostedLicensed answers 403 (a plain-text body, which is what the
// nuget client prints) when the organization lacks the hosted-registry
// entitlement. Called only for pushes: reads and delete stay available
// after a license lapses.
func (e *Handler) requireHostedLicensed(c *gin.Context) bool {
	orgID := api.PrincipalFrom(c).OrganizationID
	licensed, err := e.Entitlement.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
	if err != nil {
		c.String(http.StatusInternalServerError, "entitlement lookup failed: %v", err)
		return false
	}
	if !licensed {
		c.String(http.StatusForbidden, "hosted NuGet publishing is not licensed for this organization")
		return false
	}
	return true
}

// ServeVersions tries to serve id's flat-container version-list document
// from a tenant's own pushed package; reports false (caller falls
// through to the mirror) if none exists by this id.
func (e *Handler) ServeVersions(c *gin.Context, principal auth.Principal, id string) bool {
	id = strings.ToLower(id)
	versions, err := e.Store.ListVersions(c.Request.Context(), principal.TenantID, id)
	switch {
	case err == nil:
		vs := make([]string, len(versions))
		for i, v := range versions {
			vs[i] = v.Version
		}
		c.JSON(http.StatusOK, gin.H{"versions": vs})
		return true
	case errors.Is(err, nugetpackage.ErrNotFound):
		return false
	default:
		slog.WarnContext(c.Request.Context(), "nuget published-package lookup failed", "id", id, "err", err)
		return false
	}
}

// ServePackageFile tries to serve id/version/filename from a tenant's
// own pushed package — either the .nupkg itself or its .nuspec sibling
// (NuGet's own flat-container convention serves both); reports false if
// no package/version exists, or filename matches neither shape.
func (e *Handler) ServePackageFile(c *gin.Context, principal auth.Principal, id, version, filename string) bool {
	ctx := c.Request.Context()
	id = strings.ToLower(id)

	v, err := e.Store.GetVersion(ctx, principal.TenantID, id, version)
	switch {
	case err == nil:
		// fall through below
	case errors.Is(err, nugetpackage.ErrNotFound):
		return false
	default:
		slog.WarnContext(ctx, "nuget published-package lookup failed", "id", id, "version", version, "err", err)
		return false
	}

	switch {
	case strings.EqualFold(filename, id+".nuspec"):
		doc, err := json.Marshal(v.Nuspec)
		if err != nil {
			c.String(http.StatusInternalServerError, "nuspec encode failed")
			return true
		}
		c.Data(http.StatusOK, "application/json", doc)
		return true
	case strings.EqualFold(filename, id+"."+version+".nupkg"):
		art := registry.Artifact{Ecosystem: nugetPublishedEcosystem, Name: id, Version: version, Path: filename}
		rc, err := e.Gateway.GetDirect(ctx, principal, art)
		if err != nil {
			c.String(http.StatusNotFound, "package not found")
			return true
		}
		defer func() { _ = rc.Close() }()

		n, copyErr := io.Copy(c.Writer, rc)
		if copyErr != nil {
			slog.WarnContext(ctx, "nuget published package copy interrupted", "id", id, "version", version, "err", copyErr)
		}
		if err := e.Usage.RecordRequest(ctx, principal.TenantID, nugetPublishedEcosystem, n, true); err != nil {
			slog.WarnContext(ctx, "usage record failed", "err", err)
		}
		return true
	default:
		return false
	}
}

// nuspecMetadata is the subset of a .nuspec's <metadata> element kurra
// parses out — enough for a served .nuspec response and for the id/
// version this exact push declares. Real NuGet clients tolerate a
// served .nuspec that's a JSON re-encoding rather than the original XML
// bytes verbatim (nuget.org's own v3 flat-container already does this
// for some fields); kurra's read-side is scoped to what's actually
// useful for inspection here, not perfect XML round-tripping.
type nuspecMetadata struct {
	ID          string `xml:"id" json:"id"`
	Version     string `xml:"version" json:"version"`
	Authors     string `xml:"authors" json:"authors,omitempty"`
	Description string `xml:"description" json:"description,omitempty"`
	ProjectURL  string `xml:"projectUrl" json:"projectUrl,omitempty"`
	License     string `xml:"license" json:"license,omitempty"`
	Tags        string `xml:"tags" json:"tags,omitempty"`
}

type nuspecXML struct {
	Metadata nuspecMetadata `xml:"metadata"`
}

// parseNupkg opens nupkgBytes as a zip archive and extracts its .nuspec
// entry — every real .nupkg is a zip with exactly one *.nuspec file at
// its root (the NuGet package format's own requirement).
func parseNupkg(nupkgBytes []byte) (nuspecMetadata, error) {
	zr, err := zip.NewReader(bytes.NewReader(nupkgBytes), int64(len(nupkgBytes)))
	if err != nil {
		return nuspecMetadata{}, fmt.Errorf("not a valid .nupkg (zip): %w", err)
	}
	for _, f := range zr.File {
		if !strings.HasSuffix(strings.ToLower(f.Name), ".nuspec") {
			continue
		}
		if f.UncompressedSize64 > uint64(nugetMaxNuspecBytes) {
			return nuspecMetadata{}, fmt.Errorf(".nuspec is %d bytes, limit is %d", f.UncompressedSize64, nugetMaxNuspecBytes)
		}
		rc, err := f.Open()
		if err != nil {
			return nuspecMetadata{}, fmt.Errorf("open .nuspec: %w", err)
		}
		defer func() { _ = rc.Close() }()

		var doc nuspecXML
		if err := xml.NewDecoder(registry.NewBoundedReader(rc, nugetMaxNuspecBytes)).Decode(&doc); err != nil {
			return nuspecMetadata{}, fmt.Errorf("parse .nuspec: %w", err)
		}
		if doc.Metadata.ID == "" || doc.Metadata.Version == "" {
			return nuspecMetadata{}, errors.New(".nuspec missing id or version")
		}
		return doc.Metadata, nil
	}
	return nuspecMetadata{}, errors.New("no .nuspec file found in package")
}

func nuspecToMap(m nuspecMetadata) map[string]any {
	b, _ := json.Marshal(m)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

// HandlePush serves `nuget push`/`dotnet nuget push` — a multipart POST/PUT
// whose first part is the .nupkg (the push protocol ignores part names;
// NuGet.Client sends "package").
//
// @Summary		nuget push
// @Description	Multipart PUT with the .nupkg under the "package" field. The package
// @Description	id/version are read from the .nupkg's own embedded .nuspec, never a
// @Description	separate client-declared value.
// @Tags			nuget
// @Security		BearerAuth
// @Success		201	{string}	string	"pushed"
// @Failure		400	{string}	string	"invalid package"
// @Failure		403	{string}	string	"not licensed"
// @Failure		409	{string}	string	"version already pushed"
// @Router			/nuget/v3/push [put]
func (e *Handler) HandlePush(c *gin.Context) {
	if !e.requireHostedLicensed(c) {
		return
	}

	body, ok := e.readPushedPackage(c)
	if !ok {
		return
	}

	meta, err := parseNupkg(body)
	if err != nil {
		c.String(http.StatusBadRequest, "invalid .nupkg: %v", err)
		return
	}
	id := strings.ToLower(meta.ID)
	if id == "" || meta.Version == "" || registry.HasPathTraversalSegment(id) || registry.HasPathTraversalSegment(meta.Version) {
		c.String(http.StatusBadRequest, "invalid package id or version in .nuspec")
		return
	}

	sum := sha512.Sum512(body)
	principal := api.PrincipalFrom(c)
	filename := id + "." + meta.Version + ".nupkg"
	art := registry.Artifact{Ecosystem: nugetPublishedEcosystem, Name: id, Version: meta.Version, Path: filename}

	v := nugetpackage.Version{
		Version:       meta.Version,
		Nuspec:        nuspecToMap(meta),
		ContentDigest: base64.StdEncoding.EncodeToString(sum[:]),
		SizeBytes:     int64(len(body)),
	}
	// The version row is the claim: the .nupkg is written
	// only once it's held, so a duplicate gets 409 before touching storage
	// and nothing here ever deletes a key another push owns.
	// PutFromBytes overwrites any orphan of an earlier failed attempt and
	// records the catalog row the console's package-detail page reads.
	storePackage := func(ctx context.Context) error {
		return e.Gateway.PutFromBytes(ctx, principal, art, body)
	}
	if _, _, err := e.Store.PublishVersion(c.Request.Context(), principal.TenantID, id, v, storePackage); err != nil {
		if errors.Is(err, nugetpackage.ErrVersionExists) {
			c.String(http.StatusConflict, "cannot push over the previously pushed version")
			return
		}
		if api.IsBucketNotConfigured(err) {
			c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
			return
		}
		slog.WarnContext(c.Request.Context(), "nuget push failed", "id", id, "version", meta.Version, "err", err)
		c.String(http.StatusBadGateway, "push failed")
		return
	}

	c.String(http.StatusCreated, "pushed")
}

// readPushedPackage streams the multipart body and returns its first part,
// holding at most the push limit. Writes 413 (or 400) and returns false
// when it can't.
func (e *Handler) readPushedPackage(c *gin.Context) ([]byte, bool) {
	maxPkg := e.maxPushBytes()
	tooLarge := func() ([]byte, bool) {
		c.String(http.StatusRequestEntityTooLarge, "package too large: limit is %d bytes", maxPkg)
		return nil, false
	}
	bodyLimit := maxPkg + nugetMultipartAllowance
	if c.Request.ContentLength > bodyLimit {
		return tooLarge()
	}
	c.Request.Body = io.NopCloser(registry.NewBoundedReader(c.Request.Body, bodyLimit))
	mr, err := c.Request.MultipartReader()
	if err != nil {
		c.String(http.StatusBadRequest, "invalid multipart push: %v", err)
		return nil, false
	}
	part, err := mr.NextPart()
	if errors.Is(err, registry.ErrTooLarge) {
		return tooLarge()
	}
	if errors.Is(err, io.EOF) {
		c.String(http.StatusBadRequest, "missing package part")
		return nil, false
	}
	if err != nil {
		c.String(http.StatusBadRequest, "invalid multipart push: %v", err)
		return nil, false
	}
	body, err := registry.ReadAllBounded(part, -1, maxPkg)
	if errors.Is(err, registry.ErrTooLarge) {
		return tooLarge()
	}
	if err != nil {
		c.String(http.StatusBadRequest, "read package: %v", err)
		return nil, false
	}
	return body, true
}

// HandleDelete serves `nuget delete`/`dotnet nuget delete` — DELETE
// {PackagePublish}/{id}/{version}. A full removal, not a NuGet.org-style
// unlist. Not gated on the hosted-registry license, so a lapsed
// organization can still remove what it pushed.
//
// @Summary		nuget delete
// @Tags			nuget
// @Security		BearerAuth
// @Param			id		path	string	true	"Package ID"
// @Param			version	path	string	true	"Version to delete"
// @Success		200	{string}	string	"deleted"
// @Failure		404	{string}	string	"not found"
// @Router			/nuget/v3/push/{id}/{version} [delete]
func (e *Handler) HandleDelete(c *gin.Context) {
	id := strings.ToLower(c.Param("id"))
	version := c.Param("version")
	principal := api.PrincipalFrom(c)

	if err := e.Store.DeleteVersion(c.Request.Context(), principal.TenantID, id, version); err != nil {
		if errors.Is(err, nugetpackage.ErrNotFound) {
			c.String(http.StatusNotFound, "not found")
			return
		}
		slog.WarnContext(c.Request.Context(), "nuget delete failed", "id", id, "version", version, "err", err)
		c.String(http.StatusBadGateway, "delete failed")
		return
	}

	filename := id + "." + version + ".nupkg"
	art := registry.Artifact{Ecosystem: nugetPublishedEcosystem, Name: id, Version: version, Path: filename}
	if err := e.Gateway.DeleteDirect(c.Request.Context(), principal, art); err != nil {
		slog.WarnContext(c.Request.Context(), "nuget delete: remove package blob failed", "id", id, "version", version, "err", err)
	}

	c.String(http.StatusOK, "deleted")
}
