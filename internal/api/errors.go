package api

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
)

// The fixed, stable error-code vocabulary from contributing/api.md §3/§4
// — a client switches on these, not on Message. Don't add a new one per
// endpoint; a handler-specific reason belongs in Message/Details instead.
const (
	CodeBadRequest      = "bad_request"
	CodeUnauthorized    = "unauthorized"
	CodeForbidden       = "forbidden"
	CodeQuotaExceeded   = "quota_exceeded"
	CodeNotFound        = "not_found"
	CodeConflict        = "conflict"
	CodeValidationError = "validation_error"
	CodeRateLimited     = "rate_limited"
	CodeInternalError   = "internal_error"
	// CodeBadGateway is a 502 when data kurra depends on from an upstream
	// (a registry, an advisory source) failed or timed out.
	CodeBadGateway = "bad_gateway"
	// CodeNotImplemented is a 501 for an operation this deployment's
	// configuration cannot perform (e.g. a storage backend without the
	// capability it needs).
	CodeNotImplemented = "not_implemented"
	// CodePermissionEscalation is a 403 for a custom role write that would
	// grant permissions the caller does not hold (the offending keys are
	// listed in details). The one deliberate exception to "no
	// per-endpoint codes": a client needs to tell it apart from a plain
	// forbidden to point at the permission picker.
	CodePermissionEscalation = "permission_escalation"
	// CodeBucketNotConfigured marks a request that needs the tenant's
	// storage when the tenant has none: 424 on data paths, 404 on the bucket
	// resource itself. A client tells it apart to point an admin at storage
	// configuration.
	CodeBucketNotConfigured = "bucket_not_configured"
	// CodeNoTenant is a 403 for a tenant route called from an organization
	// session, which has no tenant to act in. A client tells it apart to
	// point the person at the organization pages or a tenant to switch into.
	CodeNoTenant = "no_tenant"
)

// FieldError names one field at fault in a validation_error response.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
} //@name FieldError

// APIError is the body of every non-2xx response from kurra's own
// /api/v1 admin API — see contributing/api.md §4. Ecosystem adapter
// routes (npm.go, pypi.go, oci.go, ...) intentionally don't use this:
// their error format is dictated by the registry protocol they mimic,
// not by kurra, so they keep using c.String.
type APIError struct {
	Code    string       `json:"code"`
	Message string       `json:"message"`
	Details []FieldError `json:"details,omitempty"`
} //@name ApiError

// ErrorEnvelope is the actual wire shape of every non-2xx response WriteError
// produces: APIError wrapped under an "error" key, not the bare object. Swag
// @Failure annotations reference this type, not APIError directly — see
// contributing/api.md §10.
type ErrorEnvelope struct {
	Error APIError `json:"error"`
} //@name ApiErrorResponse

// WriteError writes the shared APIError envelope and aborts the chain —
// the /api/v1 admin API's replacement for c.String. See
// contributing/api.md §4.
func WriteError(c *gin.Context, status int, code, message string, details ...FieldError) {
	c.JSON(status, gin.H{"error": APIError{Code: code, Message: message, Details: details}})
	c.Abort()
}

// setNoStore marks the response uncacheable. Call it before writing any
// body that carries a credential.
func setNoStore(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
}

// WriteInternalError writes a generic 500 — the message is always the
// fixed string below; the real cause goes to the server-side log via
// slog, never to the client. context is a short, static description of
// what failed (e.g. "create tenant"), logged alongside err.
func WriteInternalError(c *gin.Context, err error, context string) {
	slog.ErrorContext(c.Request.Context(), context, "error", err)
	WriteError(c, http.StatusInternalServerError, CodeInternalError, "internal error")
}
