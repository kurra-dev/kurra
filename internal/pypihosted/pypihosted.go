// Package pypihosted serves the PyPI registries of kind hosted: kurra is the
// origin for what is uploaded to them, and a miss is a 404, never a fetch
// from pypi.org. See kurra's docs/pypi/README.md. Handler satisfies
// api.PyPIHosted.
package pypihosted

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/usage"
)

// pypiPublishedEcosystem is the ecosystem name uploaded files carry in the
// catalog, usage and provenance records, distinct from the mirror's "pypi".
const pypiPublishedEcosystem = "pypi-published"

// ProvenanceIngester verifies and records a build-provenance bundle for an
// uploaded artifact. digest is "<algorithm>:<hex>" of the stored bytes.
type ProvenanceIngester interface {
	IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest string, evidence []byte) error
}

// Handler serves hosted PyPI registries from a Store, a Gateway (for file
// storage) and Usage (for metering).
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
	// BaseURL is the instance's public base URL (KURRA_BASE_URL); the file
	// URLs in an index are built on it.
	BaseURL string
}

func (e *Handler) maxUploadBytes() int64 {
	if e.MaxUploadBytes > 0 {
		return e.MaxUploadBytes
	}
	return config.DefaultPyPIMaxUploadBytes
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

// uploadTimeLayout is the upload-time format of the simple API: UTC with six
// fractional digits.
const uploadTimeLayout = "2006-01-02T15:04:05.000000Z"

// ServeSimpleIndex builds normalizedName's simple-index document (PEP 691
// JSON or PEP 503 HTML per Accept) from the hosted registry reg's files. A
// project the registry does not have is a 404, never a fetch from pypi.org.
// Server-built from Store rows on every read.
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

	files, err := e.Store.ListFiles(ctx, reg.TenantID, reg.ID, normalizedName)
	if err != nil {
		slog.WarnContext(ctx, "pypi hosted list files failed", "name", normalizedName, "err", err)
		c.String(http.StatusBadGateway, "hosted index unavailable")
		return
	}

	format, ok := negotiateIndexFormat(c.GetHeader("Accept"))
	if !ok {
		c.String(http.StatusNotAcceptable, "supported types: application/vnd.pypi.simple.v1+json, application/vnd.pypi.simple.v1+html, text/html")
		return
	}
	c.Header("Vary", "Accept")

	base := api.RegistryPublicURL(c, e.BaseURL, reg) + "/files/" + normalizedName + "/"
	seen := map[string]bool{}
	versions := make([]string, 0, len(files))
	fileEntries := make([]map[string]any, 0, len(files))
	links := make([]indexLink, 0, len(files))
	for _, f := range files {
		if !seen[f.CanonicalVersion] {
			seen[f.CanonicalVersion] = true
			versions = append(versions, f.Version)
		}
		url := base + f.Filename
		entry := map[string]any{
			"filename":    f.Filename,
			"url":         url,
			"hashes":      map[string]any{"sha256": f.SHA256},
			"size":        f.SizeBytes,
			"upload-time": f.UploadTime.UTC().Format(uploadTimeLayout),
		}
		link := indexLink{filename: f.Filename, url: url, sha256: f.SHA256, requiresPython: f.RequiresPython, yanked: f.Yanked, yankedReason: f.YankedReason}
		if f.RequiresPython != "" {
			entry["requires-python"] = f.RequiresPython
		}
		if f.HasMetadata {
			entry["core-metadata"] = map[string]any{"sha256": f.MetadataSHA256}
			link.coreMetadata = f.MetadataSHA256
		}
		if f.Yanked {
			if f.YankedReason != "" {
				entry["yanked"] = f.YankedReason
			} else {
				entry["yanked"] = true
			}
		}
		fileEntries = append(fileEntries, entry)
		links = append(links, link)
	}

	if format.contentType != formatJSON.contentType {
		c.Data(http.StatusOK, format.contentType, renderSimpleHTML(pkg.DisplayName, links))
		return
	}
	doc, err := json.Marshal(gin.H{
		"meta":     gin.H{"api-version": "1.3"},
		"name":     pkg.NormalizedName,
		"versions": versions,
		"files":    fileEntries,
	})
	if err != nil {
		slog.WarnContext(ctx, "pypi simple-index encode failed", "name", normalizedName, "err", err)
		c.String(http.StatusInternalServerError, "index encode failed")
		return
	}
	c.Data(http.StatusOK, format.contentType, doc)
}

// ServeFile serves path, a filename or a filename plus ".metadata", of the
// hosted registry reg. Only a ready file is served: a removed one is a 404
// whatever is still in storage, and a miss never reaches pypi.org.
func (e *Handler) ServeFile(c *gin.Context, reg registries.Registry, normalizedName, path string) {
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)

	filename, wantMetadata := path, false
	if trimmed, ok := strings.CutSuffix(path, ".metadata"); ok {
		filename, wantMetadata = trimmed, true
	}
	f, err := e.Store.GetFile(ctx, reg.TenantID, reg.ID, normalizedName, filename)
	switch {
	case errors.Is(err, pypipackage.ErrNotFound):
		c.String(http.StatusNotFound, "file not found")
		return
	case err != nil:
		slog.WarnContext(ctx, "pypi hosted file lookup failed", "name", normalizedName, "path", path, "err", err)
		c.String(http.StatusBadGateway, "hosted file unavailable")
		return
	}

	art := registry.Artifact{Ecosystem: pypiPublishedEcosystem, Name: normalizedName, Version: f.Version, Path: filename, StorageKey: f.BlobKey(reg.ID)}
	size, contentType := f.SizeBytes, "application/octet-stream"
	if wantMetadata {
		if !f.HasMetadata {
			c.String(http.StatusNotFound, "file not found")
			return
		}
		art.Path, art.StorageKey = filename+".metadata", f.MetadataKey(reg.ID)
		size, contentType = -1, "text/plain; charset=utf-8"
	}
	rc, err := e.Gateway.GetDirect(ctx, principal, art)
	if err != nil {
		c.String(http.StatusNotFound, "file not found")
		return
	}
	defer func() { _ = rc.Close() }()

	c.Header("Content-Type", contentType)
	if size >= 0 {
		c.Header("Content-Length", strconv.FormatInt(size, 10))
	}
	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "pypi hosted file copy interrupted", "name", normalizedName, "path", path, "err", copyErr)
	}
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, pypiPublishedEcosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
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
