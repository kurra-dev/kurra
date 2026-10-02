package pypihosted

import (
	"bytes"
	"context"
	"crypto/md5"  //nolint:gosec // the legacy upload API's md5_digest and a PyPI index hash, not a security boundary // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-md5
	"crypto/sha1" //nolint:gosec // catalog checksum display parity, not a security boundary // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/blake2b"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/registry"
)

// pypiFormAllowance bounds the upload's non-file form fields (metadata,
// description, attestations) and multipart framing. UNVERIFIED.
const pypiFormAllowance int64 = 16 << 20

// pypiUploadRetryAfter is the Retry-After (seconds) of an upload that found
// another upload of the same file in flight.
const pypiUploadRetryAfter = "5"

// upload is a parsed twine upload: its form values and the "content" file,
// spooled to a temporary file while it was hashed.
type upload struct {
	values      map[string][]string
	filename    string
	file        *os.File
	size        int64
	haveContent bool

	sha256, md5, blake2b, sha1 string // hex digests of the content
	sri                        string // sha512 as "sha512-<base64>"
}

func (u *upload) value(key string) string {
	if v := u.values[key]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// close removes the temporary file.
func (u *upload) close() {
	if u.file != nil {
		_ = u.file.Close()
		_ = os.Remove(u.file.Name())
	}
}

// spool copies r into a new temporary file, hashing as it goes, and stops
// with registry.ErrTooLarge once more than limit bytes arrive.
func (u *upload) spool(r io.Reader, limit int64) error {
	f, err := os.CreateTemp("", "kurra-pypi-upload-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	u.file = f

	h256, hmd5, hsha1, h512 := sha256.New(), md5.New(), sha1.New(), sha512.New() //nolint:gosec // see the imports
	h2b, err := blake2b.New256(nil)
	if err != nil {
		return err
	}
	sinks := []hash.Hash{h256, hmd5, h2b, hsha1, h512}
	writers := []io.Writer{f}
	for _, h := range sinks {
		writers = append(writers, h)
	}
	n, err := io.Copy(io.MultiWriter(writers...), io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return registry.ErrTooLarge
	}
	u.size = n
	u.sha256, u.md5, u.blake2b = hex.EncodeToString(h256.Sum(nil)), hex.EncodeToString(hmd5.Sum(nil)), hex.EncodeToString(h2b.Sum(nil))
	u.sha1 = hex.EncodeToString(hsha1.Sum(nil))
	u.sri = "sha512-" + base64.StdEncoding.EncodeToString(h512.Sum(nil))
	return nil
}

// readUpload streams the multipart body, spooling the "content" file to a
// temporary file (at most the size limit) and holding the other fields in
// memory (at most pypiFormAllowance). It writes 413 (or 400) and returns
// false when it can't. On success the caller closes the upload.
func (e *Handler) readUpload(c *gin.Context) (*upload, bool) {
	maxFile := e.maxUploadBytes()
	tooLarge := func(up *upload) (*upload, bool) {
		up.close()
		c.String(http.StatusRequestEntityTooLarge, "File too large. Limit is %d bytes.", maxFile)
		return nil, false
	}
	up := &upload{values: map[string][]string{}}
	bad := func(err error) (*upload, bool) {
		up.close()
		c.String(http.StatusBadRequest, "invalid multipart upload: %v", err)
		return nil, false
	}
	bodyLimit := maxFile + pypiFormAllowance
	if c.Request.ContentLength > bodyLimit {
		return tooLarge(up)
	}
	c.Request.Body = io.NopCloser(registry.NewBoundedReader(c.Request.Body, bodyLimit))
	mr, err := c.Request.MultipartReader()
	if err != nil {
		return bad(err)
	}

	formBytes := int64(0)
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return up, true
		}
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge(up)
		}
		if err != nil {
			return bad(err)
		}

		isContent := part.FormName() == "content" && part.FileName() != "" && !up.haveContent
		switch {
		case isContent:
			if err := up.spool(part, maxFile); err != nil {
				if errors.Is(err, registry.ErrTooLarge) {
					return tooLarge(up)
				}
				return bad(err)
			}
			up.filename, up.haveContent = part.FileName(), true
		case part.FileName() == "":
			data, err := registry.ReadAllBounded(part, -1, pypiFormAllowance-formBytes)
			if errors.Is(err, registry.ErrTooLarge) {
				return tooLarge(up)
			}
			if err != nil {
				return bad(err)
			}
			formBytes += int64(len(data))
			up.values[part.FormName()] = append(up.values[part.FormName()], string(data))
		}
	}
}

// HandleUpload serves `twine upload` — POST /pypi/<slug>/legacy/, a
// multipart/form-data body per Warehouse's legacy upload API — for the
// hosted registry the request resolved to. The upload is validated the way
// PyPI does (action, protocol version, filetype, pyversion, filename
// grammar, PEP 440 version, client digests, wheel METADATA) and stored
// content-addressed under the registry's storage prefix. Every non-file
// form field round-trips into File.Metadata verbatim (as []string, since a
// real upload can repeat a key like "classifiers"); the stored digests are
// always computed from the uploaded bytes, and the client-declared ones are
// only checked against them.
//
// @Summary		twine upload
// @Description	multipart/form-data per Warehouse's legacy upload API
// @Description	(https://docs.pypi.org/api/upload/). name/version are read from the form's own
// @Description	"name"/"version" fields. At least one of sha256_digest, md5_digest and
// @Description	blake2_256_digest is required and must match. Uploading the same file again
// @Description	answers 200; a different file with the same name answers 400, a claim held by
// @Description	another upload of the same file 503 with Retry-After, and a removed filename 400.
// @Description	The hosted-registry license is required; a mirror answers 405.
// @Tags			pypi
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Success		200	{string}	string	"ok"
// @Failure		400	{string}	string	"invalid upload payload"
// @Failure		401	{string}	string	"missing/invalid token"
// @Failure		403	{string}	string	"hosted registry not licensed, or the release was removed"
// @Failure		404	{string}	string	"unknown registry"
// @Failure		405	{string}	string	"the registry is a mirror"
// @Failure		413	{string}	string	"file too large"
// @Failure		503	{string}	string	"another upload of this file is in progress"
// @Router			/pypi/{slug}/legacy/ [post]
func (e *Handler) HandleUpload(c *gin.Context) {
	if !e.requireHostedLicensed(c) {
		return
	}
	reg := api.RegistryFrom(c)
	principal := api.PrincipalFrom(c)

	up, ok := e.readUpload(c)
	if !ok {
		return
	}
	defer up.close()

	f, normalizedName, metadataBlob, uerr := e.validateUpload(up)
	if uerr != nil {
		c.String(uerr.status, "%s", uerr.message)
		return
	}
	f.UploadedBy = principal.UserID

	store := func(ctx context.Context) error {
		if _, err := up.file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		art := registry.Artifact{Ecosystem: pypiPublishedEcosystem, Name: normalizedName, Version: f.Version, Path: f.Filename, StorageKey: f.BlobKey(reg.ID)}
		info := cache.BlobInfo{Size: up.size, SHA256: up.sha256, SHA1: up.sha1, SRI: up.sri}
		if err := e.Gateway.PutBlob(ctx, principal, art, up.file, info); err != nil {
			return err
		}
		if len(metadataBlob) == 0 {
			return nil
		}
		metaArt := registry.Artifact{Ecosystem: pypiPublishedEcosystem, Name: normalizedName, Version: f.Version, Path: f.Filename + ".metadata", StorageKey: f.MetadataKey(reg.ID)}
		return e.Gateway.PutBlob(ctx, principal, metaArt, bytes.NewReader(metadataBlob), blobInfo(metadataBlob, f.MetadataSHA256))
	}
	displayName := up.value("name")
	_, _, err := e.Store.PutFile(c.Request.Context(), reg.TenantID, reg.ID, normalizedName, displayName, f, store)
	switch {
	case err == nil:
	case errors.Is(err, pypipackage.ErrFileIdentical):
		c.String(http.StatusOK, "")
		return
	case errors.Is(err, pypipackage.ErrFileExists):
		c.String(http.StatusBadRequest, "File already exists. Filenames cannot be reused with different content; upload a new version instead.")
		return
	case errors.Is(err, pypipackage.ErrFilePending):
		c.Header("Retry-After", pypiUploadRetryAfter)
		c.String(http.StatusServiceUnavailable, "Another upload of this file is in progress. Retry shortly.")
		return
	case errors.Is(err, pypipackage.ErrClaimLost):
		c.Header("Retry-After", pypiUploadRetryAfter)
		c.String(http.StatusServiceUnavailable, "The upload took too long and was abandoned. Retry.")
		return
	case errors.Is(err, pypipackage.ErrFileRemoved):
		c.String(http.StatusBadRequest, "This filename was used by a file that has since been removed, and filenames cannot be reused. Upload a new version instead.")
		return
	case errors.Is(err, pypipackage.ErrReleaseRemoved):
		c.String(http.StatusForbidden, "This release was removed and cannot be uploaded to again. Upload a new version instead.")
		return
	case errors.Is(err, pypipackage.ErrSdistExists):
		c.String(http.StatusBadRequest, "Only one sdist may be uploaded per release.")
		return
	case api.IsBucketNotConfigured(err):
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	default:
		slog.WarnContext(c.Request.Context(), "pypi upload failed", "name", normalizedName, "version", f.Version, "filename", f.Filename, "err", err)
		c.String(http.StatusBadGateway, fmt.Sprintf("upload failed: %v", err))
		return
	}

	// Attestations, if any arrived, are verified after the file is
	// durably stored — never blocking the upload itself either way, like
	// cache.Gateway.Scanner/Policy's "seam, not a hard gate" posture.
	// e.Provenance is nil when no verifier is wired.
	if raw := up.value("attestations"); raw != "" && e.Provenance != nil {
		ingestPEP740Attestations(c.Request.Context(), e.Provenance, reg.TenantID, normalizedName, up.sha256, raw)
	}
	c.String(http.StatusOK, "")
}

// blobInfo checksums an in-memory blob (a wheel's METADATA) for its catalog
// record; sha256Hex is its already computed sha256.
func blobInfo(data []byte, sha256Hex string) cache.BlobInfo {
	sum1 := sha1.Sum(data) //nolint:gosec // see the imports
	sum512 := sha512.Sum512(data)
	return cache.BlobInfo{
		Size:   int64(len(data)),
		SHA256: sha256Hex,
		SHA1:   hex.EncodeToString(sum1[:]),
		SRI:    "sha512-" + base64.StdEncoding.EncodeToString(sum512[:]),
	}
}

// routingFields are the form fields that steer the upload, or are checked
// and dropped, and so are not kept as package metadata.
var routingFields = map[string]bool{
	"name": true, "version": true, "filetype": true, "pyversion": true,
	":action": true, "protocol_version": true,
	"md5_digest": true, "sha256_digest": true, "blake2_256_digest": true,
	"attestations": true,
}

// validateUpload applies the upload rules to a parsed upload and returns the
// file row to store, the normalized project name and, for a wheel, its
// METADATA.
func (e *Handler) validateUpload(up *upload) (f pypipackage.File, normalizedName string, metadata []byte, err *uploadError) {
	if action := up.value(":action"); action != "file_upload" {
		return f, "", nil, badRequest("Unsupported or missing :action %q: only file_upload is supported.", action)
	}
	if v := up.value("protocol_version"); v != "1" {
		return f, "", nil, badRequest("Unsupported or missing protocol_version %q: it must be 1.", v)
	}
	name, version := up.value("name"), up.value("version")
	if name == "" || version == "" {
		return f, "", nil, badRequest("Missing name or version.")
	}
	if !up.haveContent {
		return f, "", nil, badRequest("Missing \"content\" file field.")
	}
	normalizedName, uerr := validateProjectName(name)
	if uerr != nil {
		return f, "", nil, uerr
	}
	canonical, uerr := validateVersion(version)
	if uerr != nil {
		return f, "", nil, uerr
	}
	filetype := up.value("filetype")
	dist, uerr := parseDistribution(up.filename, filetype, normalizedName, canonical)
	if uerr != nil {
		return f, "", nil, uerr
	}
	if uerr := checkPyVersion(filetype, up.value("pyversion"), dist.pythonTag); uerr != nil {
		return f, "", nil, uerr
	}
	if uerr := checkClientDigests(up.value, up.sha256, up.md5, up.blake2b); uerr != nil {
		return f, "", nil, uerr
	}

	f = pypipackage.File{
		Version:          version,
		CanonicalVersion: canonical,
		Filename:         up.filename,
		FileType:         filetype,
		PyVersion:        up.value("pyversion"),
		SHA256:           up.sha256,
		MD5:              up.md5,
		Blake2b256:       up.blake2b,
		SizeBytes:        up.size,
		RequiresPython:   up.value("requires_python"),
		UploadTime:       time.Now().UTC(),
	}
	if filetype == pypipackage.FileTypeWheel {
		if metadata, uerr = readWheelMetadata(up.file, up.size, dist.metadataPath); uerr != nil {
			return f, "", nil, uerr
		}
		sum := sha256.Sum256(metadata)
		f.HasMetadata, f.MetadataSHA256 = true, hex.EncodeToString(sum[:])
		f.RequiresPython = requiresPython(metadata)
	}

	f.Metadata = map[string]any{}
	for k, v := range up.values {
		if !routingFields[k] {
			f.Metadata[k] = v
		}
	}
	return f, normalizedName, metadata, nil
}
