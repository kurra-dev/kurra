package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/bucket"
)

type putBucketRequest struct {
	Bucket          string          `json:"bucket"`
	Region          string          `json:"region"`
	AuthMode        bucket.AuthMode `json:"auth_mode"`
	Endpoint        string          `json:"endpoint,omitempty"`          // AuthModeStatic; custom S3-compatible endpoint (MinIO/RustFS), blank = real AWS
	ForcePathStyle  bool            `json:"force_path_style,omitempty"`  // AuthModeStatic; required by most self-hosted S3-compatible backends
	RoleARN         string          `json:"role_arn,omitempty"`          // AuthModeAssumeRole; the tenant's own IAM role, created in their AWS account ahead of time
	AccessKeyID     string          `json:"access_key_id,omitempty"`     // AuthModeStatic
	SecretAccessKey string          `json:"secret_access_key,omitempty"` // AuthModeStatic; write-only, never returned, see bucketResponse
}

// bucketResponse embeds bucket.Bucket in full — none of its fields are
// secret (AccessKeyID is an identifier, not a credential; the paired
// SecretAccessKey never appears on bucket.Bucket at all — see
// bucket.ResolvedBucket) — plus, for AuthModeAssumeRole, the two IAM
// policy documents the tenant needs to paste into their AWS account, so
// onboarding is "PUT once, copy-paste twice" rather than a separate
// follow-up call.
type bucketResponse struct {
	bucket.Bucket
	TrustPolicy  string `json:"trust_policy,omitempty"`  // AuthModeAssumeRole only: paste as RoleARN's trust policy
	BucketPolicy string `json:"bucket_policy,omitempty"` // AuthModeAssumeRole only: paste as the bucket's own bucket policy
}

// putBucketHandler upserts the tenant's own S3-compatible bucket.
// Idempotent-upsert (PUT), not a POST-collection like upstreams/
// credentials, since it's "the" bucket, not one of many.
//
// @Summary		Set the tenant's S3-compatible bucket
// @Description	Requires RoleAdmin on tenant_id. auth_mode "assume_role" (real AWS, cross-account
// @Description	STS) returns the IAM trust policy and bucket policy documents the tenant pastes
// @Description	into their own AWS account. auth_mode "static" (any S3-compatible endpoint,
// @Description	e.g. MinIO/RustFS/real AWS, with a long-lived access key) requires this deployment
// @Description	to allow tenant buckets at all (KURRA_TENANT_BUCKETS_REQUIRED, or an operator
// @Description	assumer role for "assume_role").
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string				true	"Tenant ID"
// @Param			body		body	putBucketRequest	true	"Bucket config"
// @Success		200	{object}	bucketResponse
// @Failure		400	{object}	APIError	"bad_request: malformed body"
// @Failure		422	{object}	APIError	"validation_error: missing/invalid fields for the given auth_mode"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/bucket [put]
func putBucketHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		var req putBucketRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}

		details := validatePutBucketRequest(c.Request.Context(), PrincipalFrom(c).OrganizationID, deps, req)
		if len(details) > 0 {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError,
				"bucket config is invalid for the given auth_mode", details...)
			return
		}

		ctx := c.Request.Context()
		b, err := deps.Buckets.SetBucket(ctx, tenantID, bucket.SetBucketParams{
			Bucket:          req.Bucket,
			Region:          req.Region,
			AuthMode:        req.AuthMode,
			Endpoint:        req.Endpoint,
			ForcePathStyle:  req.ForcePathStyle,
			RoleARN:         req.RoleARN,
			AccessKeyID:     req.AccessKeyID,
			SecretAccessKey: req.SecretAccessKey,
		})
		if err != nil {
			WriteInternalError(c, err, "set bucket")
			return
		}

		// Detail deliberately omits AccessKeyID/SecretAccessKey/RoleARN —
		// bucket/region/auth_mode identify what changed without echoing
		// anything credential-shaped into the audit trail.
		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionBucketSet)
			event.Detail = fmt.Sprintf("bucket=%s region=%s auth_mode=%s", req.Bucket, req.Region, req.AuthMode)
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusOK, toBucketResponse(deps, b))
	}
}

// validatePutBucketRequest checks req's fields against its own auth_mode,
// plus (for assume_role) that this deployment even has an assumer role
// identity configured to assume from.
func validatePutBucketRequest(ctx context.Context, orgID string, deps Deps, req putBucketRequest) []FieldError {
	var details []FieldError
	if req.Bucket == "" {
		details = append(details, FieldError{Field: "bucket", Message: "is required"})
	}
	if req.Region == "" {
		details = append(details, FieldError{Field: "region", Message: "is required"})
	}
	switch req.AuthMode {
	case bucket.AuthModeAssumeRole:
		if deps.AWSAssumerRoleARN == "" {
			details = append(details, FieldError{Field: "auth_mode", Message: "this deployment has no AWS assumer role configured — use \"static\" instead"})
		}
		if !isValidRoleARN(req.RoleARN) {
			details = append(details, FieldError{Field: "role_arn", Message: "must look like arn:aws:iam::<account>:role/<name>"})
		}
	case bucket.AuthModeStatic:
		if req.AccessKeyID == "" {
			details = append(details, FieldError{Field: "access_key_id", Message: "is required"})
		}
		if req.SecretAccessKey == "" {
			details = append(details, FieldError{Field: "secret_access_key", Message: "is required"})
		}
		// Endpoint is optional (blank means real AWS), but once set it's
		// an outbound fetch target this deployment will actually dial
		// (bucketTestConnectionHandler's live connectivity check, and any
		// real object GET/PUT against a backend that doesn't support
		// presigning) — same tenant-supplied-host SSRF exposure as OCI's
		// upstream_host/apt's upstream_base, so it gets the same
		// IsSafeUpstreamURL check they already have.
		if req.Endpoint != "" && !IsSafeUpstreamURL(ctx, orgID, req.Endpoint) {
			details = append(details, FieldError{Field: "endpoint", Message: "must be a public, resolvable http(s) URL — not loopback, link-local, or a private address"})
		}
	default:
		details = append(details, FieldError{Field: "auth_mode", Message: "must be \"assume_role\" or \"static\""})
	}
	return details
}

// getBucketHandler returns the tenant's configured S3-compatible bucket.
//
// @Summary		Get the tenant's S3-compatible bucket
// @Description	Requires RoleReadOnly on tenant_id.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	bucketResponse
// @Failure		404	{object}	APIError	"not_found: bucket not configured"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/bucket [get]
func getBucketHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		b, err := deps.Buckets.GetBucket(c.Request.Context(), tenantID)
		if errors.Is(err, bucket.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "bucket not configured")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "bucket lookup")
			return
		}
		c.JSON(http.StatusOK, toBucketResponse(deps, b))
	}
}

func toBucketResponse(deps Deps, b bucket.Bucket) bucketResponse {
	if b.AuthMode != bucket.AuthModeAssumeRole {
		return bucketResponse{Bucket: b}
	}
	return bucketResponse{
		Bucket:       b,
		TrustPolicy:  trustPolicyJSON(deps.AWSAssumerRoleARN, b.ExternalID),
		BucketPolicy: bucketPolicyJSON(b.RoleARN, b.Name),
	}
}

// DefaultStorageInfo describes the deployment's own default blob store —
// what a tenant with no bucket of their own configured (PUT
// .../tenants/{id}/bucket) actually falls back to, when this deployment
// doesn't require tenant buckets (KURRA_TENANT_BUCKETS_REQUIRED unset —
// see cache.Gateway.storageFor). Populated once in cmd/kurra/main.go from
// the same Config fields that chose the store itself (see the S3Bucket
// check there), never re-derived from the storage.Store instance — it has
// no "describe yourself" method and shouldn't grow one just for this. No
// secrets: bucket/endpoint/region are already visible in any deployment's
// own env/compose config; this only makes them visible in the console
// too, instead of only in kurra's own startup log line.
type DefaultStorageInfo struct {
	Kind     string `json:"kind"` // always "s3": kurra has no other storage backend
	Bucket   string `json:"bucket,omitempty"`
	Endpoint string `json:"endpoint,omitempty"` // empty means real AWS, not a custom/rustfs endpoint
	Region   string `json:"region,omitempty"`
}

// getDefaultStorageHandler reports the deployment's own default blob
// store — see DefaultStorageInfo's doc. No RequireAdminRole, same
// posture as meHandler: deployment-wide, non-secret config every
// authenticated principal can see, not a tenant resource gated by role.
//
// @Summary		Get the deployment's default blob store
// @Description	No secrets: bucket/endpoint/region only. Every authenticated principal can see this, any role; it's deployment-wide config, not a tenant resource.
// @Tags			admin
// @Security		BearerAuth
// @Success		200	{object}	DefaultStorageInfo
// @Router			/api/v1/storage [get]
func getDefaultStorageHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, deps.DefaultStorage)
	}
}

// deleteBucketHandler removes the tenant's configured S3-compatible
// bucket.
//
// @Summary		Delete the tenant's S3-compatible bucket
// @Description	Requires RoleAdmin on tenant_id.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		204	"no body"
// @Failure		404	{object}	APIError	"not_found: bucket not configured"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/bucket [delete]
func deleteBucketHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		ctx := c.Request.Context()
		err := deps.Buckets.DeleteBucket(ctx, tenantID)
		if errors.Is(err, bucket.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "bucket not configured")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "delete bucket")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionBucketDelete)
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// bucketTestConnectionResponse is bucketTestConnectionHandler's shape —
// a discriminated success/failure, not an HTTP error status, since a
// connectivity failure is a real, expected, non-exceptional outcome to
// report (same posture as api.ArtifactDownload's not_available case) —
// the caller's own AWS/S3-compatible setup being wrong isn't a kurra-side
// error.
type bucketTestConnectionResponse struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
}

// bucketTestConnectionHandler tests the tenant's already-saved bucket
// config — never a client-supplied one. Testing an arbitrary role_arn/
// endpoint/access key the caller typed into the form but hasn't saved
// isn't a legitimate action here: for auth_mode assume_role, kurra can
// only correctly assume a role whose trust policy already references
// kurra's own identity and the bucket's real, persisted ExternalID (see
// bucket.Bucket.ExternalID's doc) — an unsaved edit has neither yet.
//
// @Summary		Test the tenant's configured S3-compatible bucket
// @Description	Requires RoleReadOnly on tenant_id. Performs a real connectivity check (STS
// @Description	AssumeRole + a cheap S3 call for auth_mode assume_role; a direct S3 call for
// @Description	auth_mode static) against the tenant's already-saved bucket config, never
// @Description	client-supplied values. A connectivity failure is reported as ok:false with a
// @Description	reason, not an HTTP error status.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	bucketTestConnectionResponse
// @Failure		404	{object}	APIError	"not_found: no bucket configured, or this deployment has no bucket-testing capability configured"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/bucket/test-connection [post]
func bucketTestConnectionHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		if deps.BucketTester == nil {
			WriteError(c, http.StatusNotFound, CodeNotFound, "not found")
			return
		}

		ctx := c.Request.Context()
		b, err := deps.Buckets.ResolveBucket(ctx, tenantID)
		if errors.Is(err, bucket.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "bucket not configured")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "get bucket")
			return
		}

		if err := deps.BucketTester.Test(ctx, b); err != nil {
			c.JSON(http.StatusOK, bucketTestConnectionResponse{OK: false, Reason: err.Error()})
			return
		}
		c.JSON(http.StatusOK, bucketTestConnectionResponse{OK: true})
	}
}

// isValidRoleARN checks the coarse shape of an IAM role ARN
// (arn:aws:iam::<account>:role/<name>) — not a full validation, just
// enough to catch an obviously wrong value early.
func isValidRoleARN(arn string) bool {
	return strings.HasPrefix(arn, "arn:aws:iam::") && strings.Contains(arn, ":role/")
}

// trustPolicyJSON is the IAM trust policy the tenant pastes onto their own
// RoleARN, allowing kurra's AWS identity (assumerRoleARN) to assume it
// — and only when the request carries the sts:ExternalId kurra
// generated for this tenant, per AWS's confused-deputy guidance (see
// bucket.GenerateExternalID).
func trustPolicyJSON(assumerRoleARN, externalID string) string {
	doc := map[string]any{
		"Version": "2012-10-17",
		"Statement": []map[string]any{{
			"Effect":    "Allow",
			"Principal": map[string]string{"AWS": assumerRoleARN},
			"Action":    "sts:AssumeRole",
			"Condition": map[string]any{
				"StringEquals": map[string]string{"sts:ExternalId": externalID},
			},
		}},
	}
	out, _ := json.MarshalIndent(doc, "", "  ")
	return string(out)
}

// bucketPolicyJSON is the bucket policy the tenant pastes onto their own
// bucket, granting roleARN (the same role their trust policy above lets
// kurra assume) access to objects in it.
func bucketPolicyJSON(roleARN, bucketName string) string {
	doc := map[string]any{
		"Version": "2012-10-17",
		"Statement": []map[string]any{{
			"Effect":    "Allow",
			"Principal": map[string]string{"AWS": roleARN},
			"Action":    []string{"s3:GetObject", "s3:PutObject", "s3:DeleteObject"},
			"Resource":  "arn:aws:s3:::" + bucketName + "/*",
		}},
	}
	out, _ := json.MarshalIndent(doc, "", "  ")
	return string(out)
}
