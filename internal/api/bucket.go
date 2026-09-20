package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/bucket"
)

type putBucketRequest struct {
	Bucket  string `json:"bucket"`
	Region  string `json:"region"`
	RoleARN string `json:"role_arn"` // the tenant's own IAM role, created in their AWS account ahead of time
}

// bucketResponse embeds bucket.Bucket in full — unlike credential.Credential
// there's no secret to withhold; role_arn/external_id are non-sensitive
// operational config — plus the two IAM policy documents the tenant needs
// to paste into their AWS account, so onboarding is "PUT once, copy-paste
// twice" rather than a separate follow-up call.
type bucketResponse struct {
	bucket.Bucket
	TrustPolicy  string `json:"trust_policy"`  // paste as RoleARN's trust policy
	BucketPolicy string `json:"bucket_policy"` // paste as the bucket's own bucket policy
}

// putBucketHandler upserts the tenant's own cross-account S3 bucket.
// Idempotent-upsert (PUT), not a POST-collection like upstreams/
// credentials, since it's "the" bucket, not one of many.
//
// @Summary		Set the tenant's S3 bucket
// @Description	Requires RoleAdmin on tenant_id. Returns the IAM trust policy and bucket
// @Description	policy documents the tenant pastes into their own AWS account.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string				true	"Tenant ID"
// @Param			body		body	putBucketRequest	true	"Bucket config"
// @Success		200	{object}	bucketResponse
// @Failure		400	{object}	APIError	"bad_request: malformed body"
// @Failure		422	{object}	APIError	"validation_error: missing/invalid bucket, region, or role_arn"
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
		var details []FieldError
		if req.Bucket == "" {
			details = append(details, FieldError{Field: "bucket", Message: "is required"})
		}
		if req.Region == "" {
			details = append(details, FieldError{Field: "region", Message: "is required"})
		}
		if !isValidRoleARN(req.RoleARN) {
			details = append(details, FieldError{Field: "role_arn", Message: "must look like arn:aws:iam::<account>:role/<name>"})
		}
		if len(details) > 0 {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError,
				"bucket, region, and a valid role_arn (arn:aws:iam::<account>:role/<name>) are required", details...)
			return
		}

		b, err := deps.Buckets.SetBucket(c.Request.Context(), tenantID, req.Bucket, req.Region, req.RoleARN)
		if err != nil {
			WriteInternalError(c, err, "set bucket")
			return
		}
		c.JSON(http.StatusOK, bucketResponse{
			Bucket:       b,
			TrustPolicy:  trustPolicyJSON(deps.AWSAssumerRoleARN, b.ExternalID),
			BucketPolicy: bucketPolicyJSON(req.RoleARN, req.Bucket),
		})
	}
}

// getBucketHandler returns the tenant's configured S3 bucket.
//
// @Summary		Get the tenant's S3 bucket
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
		c.JSON(http.StatusOK, bucketResponse{
			Bucket:       b,
			TrustPolicy:  trustPolicyJSON(deps.AWSAssumerRoleARN, b.ExternalID),
			BucketPolicy: bucketPolicyJSON(b.RoleARN, b.Bucket),
		})
	}
}

// DefaultStorageInfo describes the deployment's own default blob store —
// what a tenant with no bucket of their own configured (PUT
// .../tenants/{id}/bucket) actually falls back to. Populated once in
// cmd/kurra/main.go from the same Config fields that chose the store
// itself (see the S3Bucket check there), never re-derived from the
// storage.Store instance — it has no "describe yourself" method and
// shouldn't grow one just for this. No secrets: bucket/endpoint/region
// are already visible in any deployment's own env/compose config; this
// only makes them visible in the console too, instead of only in
// kurra's own startup log line ("blob storage is S3-compatible").
type DefaultStorageInfo struct {
	Kind     string `json:"kind"` // always "s3" — kurra has no other storage backend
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
// @Description	No secrets — bucket/endpoint/region only. Every authenticated principal can see this, any role — it's deployment-wide config, not a tenant resource.
// @Tags			admin
// @Security		BearerAuth
// @Success		200	{object}	DefaultStorageInfo
// @Router			/api/v1/storage [get]
func getDefaultStorageHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, deps.DefaultStorage)
	}
}

// deleteBucketHandler removes the tenant's configured S3 bucket.
//
// @Summary		Delete the tenant's S3 bucket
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

		err := deps.Buckets.DeleteBucket(c.Request.Context(), tenantID)
		if errors.Is(err, bucket.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "bucket not configured")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "delete bucket")
			return
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// bucketTestConnectionResponse is bucketTestConnectionHandler's shape —
// a discriminated success/failure, not an HTTP error status, since a
// connectivity failure is a real, expected, non-exceptional outcome to
// report (same posture as api.ArtifactDownload's not_available case) —
// the caller's own AWS setup being wrong isn't a kurra-side error.
type bucketTestConnectionResponse struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
}

// bucketTestConnectionHandler tests the tenant's already-saved bucket
// config — never a client-supplied one. Testing an arbitrary role_arn
// the caller typed into the form but hasn't saved isn't a legitimate
// action here: kurra can only correctly assume a role whose trust
// policy already references kurra's own identity and the bucket's real,
// persisted ExternalID (see bucket.Bucket.ExternalID's doc) — an
// unsaved edit has neither yet.
//
// @Summary		Test the tenant's configured S3 bucket
// @Description	Requires RoleReadOnly on tenant_id. Performs a real AssumeRole + a cheap S3
// @Description	call against the tenant's already-saved bucket config — never client-supplied
// @Description	values. A connectivity failure is reported as ok:false with a reason, not an
// @Description	HTTP error status.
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
		b, err := deps.Buckets.GetBucket(ctx, tenantID)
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
