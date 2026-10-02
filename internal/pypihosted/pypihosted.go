// Package pypihosted serves a tenant's own uploaded PyPI releases: kurra
// is the origin (not a mirror of pypi.org) for that project name. See
// kurra's docs/pypi/README.md for the tenant-published-vs-mirror split
// this makes on every request. Handler satisfies api.PyPIHosted.
package pypihosted

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/usage"
)

// pypiPublishedEcosystem scopes a tenant's own uploaded files' storage
// keys away from the pypi.org mirror's ("pypi"), even though content
// addressing alone would usually keep them apart.
const pypiPublishedEcosystem = "pypi-published"

// ProvenanceIngester verifies and records a build-provenance bundle for an
// uploaded artifact. digest is "<algorithm>:<hex>" of the stored bytes.
type ProvenanceIngester interface {
	IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest string, evidence []byte) error
}

// Handler serves hosted PyPI uploads and reads from a Store, a Gateway
// (for file storage) and Usage (for metering).
type Handler struct {
	Store   pypipackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates uploads behind entitlement.FeatureHostedRegistry —
	// see requireHostedLicensed. Reads and release removal are never
	// gated. Required: a nil Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// Provenance recognizes and verifies a real PEP 740 `attestations`
	// field when one arrives inline in a `twine upload` payload. nil means
	// attestation recognition is skipped; the upload succeeds either way.
	Provenance ProvenanceIngester
	// MaxUploadBytes caps an uploaded file; 0 means
	// config.DefaultPyPIMaxUploadBytes.
	MaxUploadBytes int64
}

// pypiFormAllowance bounds the upload's non-file form fields (metadata,
// description, attestations) and multipart framing. UNVERIFIED.
const pypiFormAllowance int64 = 16 << 20

func (e *Handler) maxUploadBytes() int64 {
	if e.MaxUploadBytes > 0 {
		return e.MaxUploadBytes
	}
	return config.DefaultPyPIMaxUploadBytes
}

// upload is a parsed twine upload: its form values and the "content" file.
type upload struct {
	values      map[string][]string
	filename    string
	content     []byte
	haveContent bool
}

func (u upload) value(key string) string {
	if v := u.values[key]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// readUpload streams the multipart body, holding at most the size limit
// for the "content" file and pypiFormAllowance for everything else.
// Writes 413 (or 400) and returns false when it can't.
func (e *Handler) readUpload(c *gin.Context) (upload, bool) {
	maxFile := e.maxUploadBytes()
	tooLarge := func() (upload, bool) {
		c.String(http.StatusRequestEntityTooLarge, "File too large. Limit is %d bytes.", maxFile)
		return upload{}, false
	}
	bodyLimit := maxFile + pypiFormAllowance
	if c.Request.ContentLength > bodyLimit {
		return tooLarge()
	}
	c.Request.Body = io.NopCloser(registry.NewBoundedReader(c.Request.Body, bodyLimit))
	mr, err := c.Request.MultipartReader()
	if err != nil {
		c.String(http.StatusBadRequest, "invalid multipart upload: %v", err)
		return upload{}, false
	}

	up := upload{values: map[string][]string{}}
	formBytes := int64(0)
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return up, true
		}
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge()
		}
		if err != nil {
			c.String(http.StatusBadRequest, "invalid multipart upload: %v", err)
			return upload{}, false
		}

		var data []byte
		isContent := part.FormName() == "content" && part.FileName() != "" && !up.haveContent
		if isContent {
			data, err = registry.ReadAllBounded(part, -1, maxFile)
		} else {
			data, err = registry.ReadAllBounded(part, -1, pypiFormAllowance-formBytes)
			formBytes += int64(len(data))
		}
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge()
		}
		if err != nil {
			c.String(http.StatusBadRequest, "invalid multipart upload: %v", err)
			return upload{}, false
		}

		switch {
		case isContent:
			up.filename, up.content, up.haveContent = part.FileName(), data, true
		case part.FileName() == "":
			up.values[part.FormName()] = append(up.values[part.FormName()], string(data))
		}
	}
}

var _ api.PyPIHosted = (*Handler)(nil)

// requireHostedLicensed answers 403 (a plain-text body, which is what
// twine prints) unless the organization holds the hosted-registry
// entitlement. Called only for uploads: reads and removal stay available
// to a lapsed organization.
func (e *Handler) requireHostedLicensed(c *gin.Context) bool {
	orgID := api.PrincipalFrom(c).OrganizationID
	licensed, err := e.Entitlement.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
	if err != nil {
		c.String(http.StatusInternalServerError, "entitlement lookup failed: %v", err)
		return false
	}
	if !licensed {
		c.String(http.StatusForbidden, "hosted PyPI publishing is not licensed for this organization")
		return false
	}
	return true
}

// ServeSimpleIndex tries to build normalizedName's simple-index document
// (PEP 691 JSON or PEP 503 HTML per Accept) from a tenant's own uploaded
// files; reports false (caller falls through to the mirror) only if none
// exists by this name. A failed lookup is answered with 502 here, never
// reported as false: the mirror could serve a public namesake. Server-built
// from Store rows on every read — same posture as npm's packument and
// Maven's maven-metadata.xml.
func (e *Handler) ServeSimpleIndex(c *gin.Context, principal auth.Principal, normalizedName string) bool {
	ctx := c.Request.Context()

	pkg, err := e.Store.GetPackage(ctx, principal.TenantID, normalizedName)
	if err != nil {
		if errors.Is(err, pypipackage.ErrNotFound) {
			return false
		}
		slog.WarnContext(ctx, "pypi published-package lookup failed", "name", normalizedName, "err", err)
		c.String(http.StatusBadGateway, "hosted index unavailable")
		return true
	}

	files, err := e.Store.ListFiles(ctx, principal.TenantID, normalizedName)
	if err != nil {
		slog.WarnContext(ctx, "pypi published-package list files failed", "name", normalizedName, "err", err)
		c.String(http.StatusBadGateway, "hosted index unavailable")
		return true
	}

	format, ok := negotiateIndexFormat(c.GetHeader("Accept"))
	if !ok {
		c.String(http.StatusNotAcceptable, "supported types: application/vnd.pypi.simple.v1+json, application/vnd.pypi.simple.v1+html, text/html")
		return true
	}
	c.Header("Vary", "Accept")

	base := api.SelfBaseURL(c) + "/pypi/files/" + normalizedName + "/"
	versionSet := map[string]struct{}{}
	fileEntries := make([]map[string]any, 0, len(files))
	for _, f := range files {
		versionSet[f.Version] = struct{}{}
		fileEntries = append(fileEntries, map[string]any{
			"filename": f.Filename,
			"url":      base + f.Filename,
			"hashes":   map[string]any{"sha256": f.ContentDigest},
			"size":     f.SizeBytes,
		})
	}
	versions := make([]string, 0, len(versionSet))
	for v := range versionSet {
		versions = append(versions, v)
	}

	if format.contentType != formatJSON.contentType {
		links := make([]indexLink, 0, len(files))
		for _, f := range files {
			links = append(links, indexLink{filename: f.Filename, url: base + f.Filename, sha256: f.ContentDigest})
		}
		c.Data(http.StatusOK, format.contentType, renderSimpleHTML(pkg.DisplayName, links))
		return true
	}
	doc, err := json.Marshal(gin.H{
		"meta":     gin.H{"api-version": "1.1"},
		"name":     pkg.DisplayName,
		"versions": versions,
		"files":    fileEntries,
	})
	if err != nil {
		slog.WarnContext(ctx, "pypi simple-index encode failed", "name", normalizedName, "err", err)
		c.String(http.StatusInternalServerError, "index encode failed")
		return true
	}
	c.Data(http.StatusOK, format.contentType, doc)
	return true
}

// ServeFile tries to serve path (a filename) from a tenant's own
// uploaded files; reports false if no such file was uploaded.
func (e *Handler) ServeFile(c *gin.Context, principal auth.Principal, normalizedName, path string) bool {
	ctx := c.Request.Context()

	f, err := e.Store.GetFile(ctx, principal.TenantID, normalizedName, path)
	switch {
	case err == nil:
		art := registry.Artifact{Ecosystem: pypiPublishedEcosystem, Name: normalizedName, Version: f.Version, Path: path}
		rc, err := e.Gateway.GetDirect(ctx, principal, art)
		if err != nil {
			c.String(http.StatusNotFound, "file not found")
			return true
		}
		defer func() { _ = rc.Close() }()

		n, copyErr := io.Copy(c.Writer, rc)
		if copyErr != nil {
			slog.WarnContext(ctx, "pypi published file copy interrupted", "name", normalizedName, "path", path, "err", copyErr)
		}
		if err := e.Usage.RecordRequest(ctx, principal.TenantID, pypiPublishedEcosystem, n, true); err != nil {
			slog.WarnContext(ctx, "usage record failed", "err", err)
		}
		return true
	case errors.Is(err, pypipackage.ErrNotFound):
		return false
	default:
		slog.WarnContext(ctx, "pypi published-package lookup failed", "name", normalizedName, "path", path, "err", err)
		c.String(http.StatusBadGateway, "hosted file unavailable")
		return true
	}
}

// HandleUpload serves `twine upload` — POST /pypi/legacy/, a
// multipart/form-data body per Warehouse's legacy upload API. Every
// non-file form field round-trips into File.Metadata verbatim (as
// []string, since a real upload can repeat a key like "classifiers"
// multiple times); the client-declared md5_digest/sha256_digest/
// blake2_256_digest fields are dropped and never trusted — the stored
// digest is always computed from the actual uploaded bytes.
//
// @Summary		twine upload
// @Description	multipart/form-data per Warehouse's legacy upload API (PEP
// @Description	instructions: https://warehouse.pypa.io/api-reference/legacy.html).
// @Description	name/version are read from the form's own "name"/"version" fields.
// @Tags			pypi
// @Security		BasicAuth
// @Success		200	{string}	string	"ok"
// @Failure		400	{string}	string	"invalid upload payload"
// @Failure		403	{string}	string	"hosted registry not licensed"
// @Failure		409	{string}	string	"file already uploaded"
// @Router			/pypi/legacy/ [post]
func (e *Handler) HandleUpload(c *gin.Context) {
	if !e.requireHostedLicensed(c) {
		return
	}

	up, ok := e.readUpload(c)
	if !ok {
		return
	}

	name := up.value("name")
	version := up.value("version")
	filetype := up.value("filetype")
	if name == "" || version == "" {
		c.String(http.StatusBadRequest, "missing name or version")
		return
	}
	if registry.HasPathTraversalSegment(name) || registry.HasPathTraversalSegment(version) {
		c.String(http.StatusBadRequest, "invalid name or version")
		return
	}
	if !up.haveContent {
		c.String(http.StatusBadRequest, "missing \"content\" file field")
		return
	}
	body := up.content

	metadata := map[string]any{}
	var attestationsRaw string
	for k, v := range up.values {
		switch k {
		case "name", "version", "filetype", ":action", "protocol_version",
			"md5_digest", "sha256_digest", "blake2_256_digest":
			continue // routing fields and client-declared digests — never trusted, see the doc above
		case "attestations":
			// PEP 740's own form field, not free-text metadata — see
			// pep740Attestations' doc. Held aside, not copied into
			// metadata: it's cryptographic evidence to verify, not a
			// descriptive package field to display.
			if len(v) > 0 {
				attestationsRaw = v[0]
			}
			continue
		}
		metadata[k] = v
	}

	if registry.HasPathTraversalSegment(up.filename) {
		c.String(http.StatusBadRequest, "invalid uploaded filename")
		return
	}

	normalizedName := pypipackage.NormalizeName(name)
	sum := sha256.Sum256(body)
	sha256Hex := hex.EncodeToString(sum[:])
	principal := api.PrincipalFrom(c)
	art := registry.Artifact{Ecosystem: pypiPublishedEcosystem, Name: normalizedName, Version: version, Path: up.filename}

	f := pypipackage.File{
		Version:       version,
		Filename:      up.filename,
		FileType:      filetype,
		Metadata:      metadata,
		ContentDigest: sha256Hex,
		SizeBytes:     int64(len(body)),
	}
	// The file row is the claim: the file is written only
	// once it's held, so a duplicate gets 409 before touching storage and
	// nothing here ever deletes a key another upload owns. PutFromBytes
	// overwrites any orphan of an earlier failed attempt and records the
	// catalog row the console's package-detail page reads.
	storeFile := func(ctx context.Context) error {
		return e.Gateway.PutFromBytes(ctx, principal, art, body)
	}
	if _, _, err := e.Store.PutFile(c.Request.Context(), principal.TenantID, normalizedName, name, f, storeFile); err != nil {
		if errors.Is(err, pypipackage.ErrFileExists) {
			c.String(http.StatusConflict, "File already exists.")
			return
		}
		if api.IsBucketNotConfigured(err) {
			c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
			return
		}
		slog.WarnContext(c.Request.Context(), "pypi upload failed", "name", normalizedName, "version", version, "filename", up.filename, "err", err)
		c.String(http.StatusBadGateway, fmt.Sprintf("upload failed: %v", err))
		return
	}

	// Attestations, if any arrived, are verified after the file is
	// durably stored — never blocking the upload itself either way, like
	// cache.Gateway.Scanner/Policy's "seam, not a hard gate" posture.
	// e.Provenance is nil when no verifier is wired.
	if attestationsRaw != "" && e.Provenance != nil {
		ingestPEP740Attestations(c.Request.Context(), e.Provenance, principal.TenantID, normalizedName, sha256Hex, attestationsRaw)
	}

	c.String(http.StatusOK, "")
}

// pep740Attestation mirrors one entry of PEP 740's `attestations` JSON
// array — confirmed against a real PyPI provenance response
// (https://pypi.org/integrity/pip/25.2/pip-25.2-py3-none-any.whl/provenance,
// see testdata/pip-25.2-pep740-provenance.json), not assumed from the
// spec text alone.
type pep740Attestation struct {
	VerificationMaterial struct {
		Certificate         string            `json:"certificate"`
		TransparencyEntries []json.RawMessage `json:"transparency_entries"`
	} `json:"verification_material"`
	Envelope struct {
		Statement string `json:"statement"`
		Signature string `json:"signature"`
	} `json:"envelope"`
}

// pep740ToSigstoreBundle re-shapes one PEP 740 Attestation object into a
// canonical Sigstore Bundle (application/vnd.dev.sigstore.bundle+json) —
// confirmed via a real fetched example (see pep740Attestation's doc) that
// PEP 740's own schema is NOT byte-compatible with a real Bundle (the
// spec's "envelope"/"verification_material" wrapper is PyPI-specific),
// even though transparency_entries[] items are already shaped exactly
// like a Bundle's tlogEntries[] — same field names (logIndex, logId,
// kindVersion, integratedTime, inclusionPromise, inclusionProof,
// canonicalizedBody) confirmed byte-for-byte against that same real
// example, so only the outer envelope needs re-wrapping, not each entry.
// provenance.Verifier only ever sees the result of this conversion, never
// a raw PEP 740 object.
func pep740ToSigstoreBundle(a pep740Attestation) ([]byte, error) {
	tlogEntries := a.VerificationMaterial.TransparencyEntries
	if tlogEntries == nil {
		tlogEntries = []json.RawMessage{}
	}
	bundle := map[string]any{
		"mediaType": "application/vnd.dev.sigstore.bundle.v0.3+json",
		"verificationMaterial": map[string]any{
			"certificate": map[string]any{"rawBytes": a.VerificationMaterial.Certificate},
			"tlogEntries": tlogEntries,
		},
		"dsseEnvelope": map[string]any{
			"payload":     a.Envelope.Statement,
			"payloadType": "application/vnd.in-toto+json",
			"signatures": []map[string]any{
				{"sig": a.Envelope.Signature, "keyid": ""},
			},
		},
	}
	return json.Marshal(bundle)
}

// ingestPEP740Attestations parses attestationsRaw (PEP 740's own "SHALL
// be a JSON array" of one-or-more Attestation objects) and verifies each
// one independently against the just-uploaded file's own sha256 — PyPI's
// real subject digest algorithm (confirmed against the same real
// pip-25.2 example; unlike npm, whose real bundle carries a sha512
// subject). A single upload can
// legitimately carry more than one attestation (e.g. GitHub's + a
// separate publisher's), each recorded as its own Statement, matching
// PEP 740's "one or more items" requirement. Malformed JSON is logged,
// not surfaced — same "attestation trouble never blocks the upload"
// posture as a verification failure itself.
func ingestPEP740Attestations(ctx context.Context, ing ProvenanceIngester, tenantID, normalizedName, sha256Hex, attestationsRaw string) {
	var attestations []pep740Attestation
	if err := json.Unmarshal([]byte(attestationsRaw), &attestations); err != nil {
		slog.WarnContext(ctx, "pypi upload: malformed attestations field", "name", normalizedName, "err", err)
		return
	}
	for i, a := range attestations {
		bundle, err := pep740ToSigstoreBundle(a)
		if err != nil {
			slog.WarnContext(ctx, "pypi upload: attestation conversion failed", "name", normalizedName, "index", i, "err", err)
			continue
		}
		if err := ing.IngestProvenance(ctx, tenantID, pypiPublishedEcosystem, normalizedName, "sha256:"+sha256Hex, bundle); err != nil {
			slog.WarnContext(ctx, "pypi upload: provenance ingestion failed", "name", normalizedName, "index", i, "err", err)
		}
	}
}
