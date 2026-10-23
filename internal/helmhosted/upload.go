package helmhosted

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

// Published is a chart version a registry now holds after an upload.
type Published struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// Repository is the OCI repository the chart lives in, which `helm pull
	// oci://<registry host>/<repository>` takes.
	Repository    string `json:"repository"`
	ChartDigest   string `json:"chart_digest"`
	SizeBytes     int64  `json:"size_bytes"`
	HasProvenance bool   `json:"has_provenance"`
} //@name HelmChartPublished

// uploadError is why an upload was refused, with the status and the admin
// API's error code.
type uploadError struct {
	status  int
	code    string
	field   string
	message string
	// retryAfter is the Retry-After (seconds) to answer with, when not empty.
	retryAfter string
}

// governanceRetryAfter is the Retry-After (seconds) of an upload governance
// could not decide on.
const governanceRetryAfter = "5"

func (e *uploadError) Error() string { return e.message }

func invalidUpload(field, format string, args ...any) *uploadError {
	return &uploadError{status: http.StatusUnprocessableEntity, code: api.CodeValidationError, field: field, message: fmt.Sprintf(format, args...)}
}

// checkGovernance asks the registry's governance whether the chart may be
// published. It returns nil to continue, or the refusal (403 naming the
// check) or, when no decision could be made, a 503 to retry whose cause is
// only logged.
func (h *Handler) checkGovernance(ctx context.Context, reg registries.Registry, principal auth.Principal, name, version string, chart []byte) *uploadError {
	sum := sha256.Sum256(chart)
	outcome, dec, _ := hosted.Review(ctx, h.cfg.Governance, hosted.Request{
		Registry: reg, Operation: hosted.OpPublish, Name: name, Version: version,
		Size: int64(len(chart)), Digest: hex.EncodeToString(sum[:]),
		Actor: principal.Actor(), OrganizationID: principal.OrganizationID,
		Checks: hosted.ChecksFor(reg, hosted.OpPublish),
	})
	switch outcome {
	case hosted.Refused:
		return &uploadError{status: http.StatusForbidden, code: api.CodeForbidden, message: hosted.RefusalMessage(dec) + ". Nothing was uploaded."}
	case hosted.Unavailable:
		return &uploadError{status: http.StatusServiceUnavailable, code: api.CodeInternalError, retryAfter: governanceRetryAfter,
			message: "upload checks are unavailable; retry shortly. Nothing was uploaded."}
	}
	return nil
}

// publish stores a chart archive, and optionally its provenance file, as an
// OCI chart in the registry: the same blobs and manifests `helm push` makes,
// pushed through the engine so every rule of a push applies. A chart named for
// the first time goes in the repository of its own name; one that is already
// bound goes in its repository.
func (h *Handler) publish(ctx context.Context, reg registries.Registry, principal auth.Principal, chart, prov []byte) (Published, *uploadError) {
	md, err := ParseArchive(bytes.NewReader(chart))
	if err != nil {
		return Published{}, invalidUpload("chart", "is not a Helm chart archive: %v", err)
	}
	if !ValidChartName(md.Name) {
		return Published{}, invalidUpload("chart", "the chart name %q cannot be hosted: it must be a valid OCI repository name, so lowercase letters and digits separated by single ., _ or -", md.Name)
	}
	if _, err := VersionKey(md.Version); err != nil {
		return Published{}, invalidUpload("chart", "the chart version %q is not a semantic version", md.Version)
	}
	repo, bound, err := h.cfg.Charts.ChartRepo(ctx, reg.TenantID, reg.ID, md.Name)
	if err != nil {
		return Published{}, internalUpload(ctx, "chart repository lookup", err)
	}
	if !bound {
		repo = md.Name
	}
	allowed, err := h.oci.ReservationAllowed(ctx, reg, repo)
	if err != nil {
		return Published{}, internalUpload(ctx, "reservation lookup", err)
	}
	if !allowed {
		return Published{}, &uploadError{status: http.StatusForbidden, code: api.CodeForbidden,
			message: "no reservation of this registry covers the chart " + strconv.Quote(md.Name) + ", and the registry is in strict mode: " +
				"a user with the " + string(rbac.PermissionRegistriesAdmin) + " permission must reserve a prefix of the chart name on the registry, or turn strict mode off. Nothing was uploaded."}
	}
	if uerr := h.checkGovernance(ctx, reg, principal, md.Name, md.Version, chart); uerr != nil {
		return Published{}, uerr
	}
	eng, err := h.oci.NewEngine(ctx, reg)
	if api.IsBucketNotConfigured(err) {
		return Published{}, &uploadError{status: api.BucketNotConfiguredStatus, code: api.CodeConflict, message: api.BucketNotConfiguredMessage}
	}
	if err != nil {
		return Published{}, internalUpload(ctx, "engine", err)
	}

	config, err := json.Marshal(md.Raw)
	if err != nil {
		return Published{}, invalidUpload("chart", "the Chart.yaml cannot be stored: %v", err)
	}
	put := func(body []byte) (blobDesc, error) {
		d := blobDesc{Digest: sha256Digest(body), Size: int64(len(body))}
		_, err := eng.PutBlob(ctx, repo, d.Digest, bytes.NewReader(body))
		return d, err
	}
	configDesc, err := put(config)
	if err != nil {
		return Published{}, engineUploadError(ctx, err)
	}
	chartDesc, err := put(chart)
	if err != nil {
		return Published{}, engineUploadError(ctx, err)
	}
	var provDesc *blobDesc
	if len(prov) > 0 {
		d, err := put(prov)
		if err != nil {
			return Published{}, engineUploadError(ctx, err)
		}
		provDesc = &d
	}
	manifest := buildManifest(md.Name, md.Version, configDesc, chartDesc, provDesc)
	// The manifest goes in by digest first and then under the version tag,
	// as a push does; the rules run for both and the version is published
	// by the tag.
	for _, ref := range []string{sha256Digest(manifest), TagFor(md.Version)} {
		if _, err := eng.PutManifest(ctx, repo, ref, ociregistry.MediaTypeOCIManifest, manifest); err != nil {
			return Published{}, engineUploadError(ctx, err)
		}
	}
	return Published{Name: md.Name, Version: md.Version, Repository: repo, ChartDigest: chartDesc.Digest, SizeBytes: chartDesc.Size, HasProvenance: provDesc != nil}, nil
}

func sha256Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func internalUpload(ctx context.Context, what string, err error) *uploadError {
	slog.ErrorContext(ctx, "helm upload failed", "what", what, "err", err)
	return &uploadError{status: http.StatusInternalServerError, code: api.CodeInternalError, message: "internal error"}
}

// engineUploadError maps an engine refusal to an upload error. A rule of the
// registry (a version that exists with other content, a removed version, a
// name bound elsewhere) is a 409, a blob past the limit a 413.
func engineUploadError(ctx context.Context, err error) *uploadError {
	status, message, ok := statusOf(err)
	if !ok {
		return internalUpload(ctx, "engine", err)
	}
	code := api.CodeValidationError
	switch status {
	case http.StatusConflict:
		code = api.CodeConflict
	case http.StatusForbidden:
		code = api.CodeForbidden
	case http.StatusRequestEntityTooLarge:
		code = api.CodeBadRequest
	case http.StatusNotFound:
		code = api.CodeNotFound
	}
	return &uploadError{status: status, code: code, message: message}
}

// readUpload reads the "chart" and optional "prov" files of a multipart
// upload, each bounded by the registry's chart size limit.
func (h *Handler) readUpload(c *gin.Context) (chart, prov []byte, uerr *uploadError) {
	limit := h.cfg.MaxChartBytes
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2*limit+(1<<20))
	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return nil, nil, &uploadError{status: http.StatusRequestEntityTooLarge, code: api.CodeBadRequest, message: "the upload is too large"}
		}
		return nil, nil, &uploadError{status: http.StatusBadRequest, code: api.CodeBadRequest, message: "the request must be a multipart form with a chart file"}
	}
	defer func() { _ = c.Request.MultipartForm.RemoveAll() }()
	read := func(field string, required bool) ([]byte, *uploadError) {
		files := c.Request.MultipartForm.File[field]
		if len(files) == 0 {
			if required {
				return nil, invalidUpload(field, "is required: the chart archive (.tgz)")
			}
			return nil, nil
		}
		return readPart(files[0], field, limit)
	}
	if chart, uerr = read("chart", true); uerr != nil {
		return nil, nil, uerr
	}
	if prov, uerr = read("prov", false); uerr != nil {
		return nil, nil, uerr
	}
	return chart, prov, nil
}

func readPart(fh *multipart.FileHeader, field string, limit int64) ([]byte, *uploadError) {
	f, err := fh.Open()
	if err != nil {
		return nil, &uploadError{status: http.StatusBadRequest, code: api.CodeBadRequest, message: "the " + field + " file could not be read"}
	}
	defer func() { _ = f.Close() }()
	body, err := io.ReadAll(io.LimitReader(f, limit+1))
	switch {
	case err != nil:
		return nil, &uploadError{status: http.StatusBadRequest, code: api.CodeBadRequest, message: "the " + field + " file could not be read"}
	case int64(len(body)) > limit:
		return nil, &uploadError{status: http.StatusRequestEntityTooLarge, code: api.CodeBadRequest, message: "the " + field + " file is larger than " + strconv.FormatInt(limit, 10) + " bytes"}
	case len(body) == 0:
		return nil, invalidUpload(field, "is empty")
	}
	return body, nil
}

// upload is the whole of a chart upload for the REST handlers: the license,
// the files, the publish and the audit and ever-hosted record that go with it.
// The caller has checked the push permission.
func (h *Handler) upload(c *gin.Context, reg registries.Registry, principal auth.Principal) (Published, *uploadError) {
	ctx := c.Request.Context()
	licensed, err := h.licensed(ctx, principal.OrganizationID)
	if err != nil {
		return Published{}, internalUpload(ctx, "entitlement lookup", err)
	}
	if !licensed {
		e := &uploadError{status: http.StatusForbidden, code: api.CodeQuotaExceeded, message: "hosted registry publishing is not licensed for this organization"}
		h.reportRefused(ctx, reg, principal, "", "", e)
		return Published{}, e
	}
	chart, prov, uerr := h.readUpload(c)
	if uerr != nil {
		h.reportRefused(ctx, reg, principal, "", "", uerr)
		return Published{}, uerr
	}
	pub, uerr := h.publish(ctx, reg, principal, chart, prov)
	if uerr != nil {
		if uerr.retryAfter != "" {
			c.Header("Retry-After", uerr.retryAfter)
		}
		h.reportRefused(ctx, reg, principal, "", "", uerr)
		return Published{}, uerr
	}
	h.oci.Report(ctx, reg, principal, hosted.Event{
		Kind: hosted.EventPublish, Name: pub.Name, Version: pub.Version, Outcome: hosted.OutcomeSuccess, Bytes: pub.SizeBytes,
		Detail: "via=upload repository=" + strconv.Quote(pub.Repository) + " provenance=" + strconv.FormatBool(pub.HasProvenance),
	})
	h.oci.RecordEverHosted(ctx, reg, principal, pub.Repository)
	return pub, nil
}

// reportRefused audits an upload that changed nothing.
func (h *Handler) reportRefused(ctx context.Context, reg registries.Registry, principal auth.Principal, name, version string, e *uploadError) {
	outcome := hosted.OutcomeRefused
	switch {
	case e.status == http.StatusConflict:
		outcome = hosted.OutcomeConflict
	case e.status >= http.StatusInternalServerError:
		outcome = hosted.OutcomeFailed
	}
	h.oci.Report(ctx, reg, principal, hosted.Event{
		Kind: hosted.EventRefused, Name: name, Version: version, Outcome: outcome,
		Detail: "operation=" + strconv.Quote("upload chart") + " status=" + strconv.Itoa(e.status) + " reason=" + strconv.Quote(e.message),
	})
}

// HandleUpload answers POST /helm/<slug>/api/charts, the ChartMuseum upload
// that `helm cm-push` and `curl --data-binary` use: a multipart form with the
// chart archive in "chart" and an optional provenance file in "prov".
//
// @Summary		Upload a chart to a hosted Helm registry (ChartMuseum API)
// @Description	Requires the `helm:publish` permission and a license that includes hosted registries.
// @Description	A multipart form with the chart archive in `chart` and an optional `.prov` file in
// @Description	`prov`. The chart name must be a valid OCI repository name (lowercase), else 422; a
// @Description	chart name lives in one repository of the registry, fixed by its first push. A
// @Description	version that already exists is accepted when the chart is the same, and refused with
// @Description	409 when its content differs, when it was removed, or when the upload would drop an
// @Description	existing provenance file. The chart appears in `helm pull oci://` and in the index.
// @Tags			helm-classic
// @Accept			mpfd
// @Produce		json
// @Security		BasicAuth
// @Param			slug	path		string	true	"Registry slug"
// @Param			chart	formData	file	true	"Chart archive (.tgz)"
// @Param			prov	formData	file	false	"Provenance file (.tgz.prov)"
// @Success		201		{object}	map[string]bool	"saved"
// @Failure		403		{object}	map[string]string	"missing permission, no license, or strict mode"
// @Failure		409		{object}	map[string]string	"conflicts with a published version"
// @Failure		413		{object}	map[string]string	"too large"
// @Failure		422		{object}	map[string]string	"not a valid chart"
// @Router			/helm/{slug}/api/charts [post]
func (h *Handler) HandleUpload(c *gin.Context) {
	reg, principal := api.RegistryFrom(c), api.PrincipalFrom(c)
	if !api.HasPermission(principal, rbac.PermissionHelmPublish) {
		e := &uploadError{status: http.StatusForbidden, code: api.CodeForbidden, message: "insufficient permission: this token lacks the " + string(rbac.PermissionHelmPublish) + " permission"}
		h.reportRefused(c.Request.Context(), reg, principal, "", "", e)
		c.JSON(e.status, gin.H{"error": e.message})
		return
	}
	if _, e := h.upload(c, reg, principal); e != nil {
		c.JSON(e.status, gin.H{"error": e.message})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"saved": true})
}
