package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/bucket"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/rbac"
)

type putBucketRequest struct {
	Bucket               string          `json:"bucket"`
	Region               string          `json:"region"`
	AuthMode             bucket.AuthMode `json:"auth_mode"`
	Endpoint             string          `json:"endpoint,omitempty"`               // AuthModeStatic; custom S3-compatible endpoint (MinIO/RustFS), blank = real AWS
	PublicEndpoint       string          `json:"public_endpoint,omitempty"`        // AuthModeStatic; host presigned URLs are signed against when clients reach the bucket differently than kurra does; blank = endpoint
	AllowPrivateEndpoint bool            `json:"allow_private_endpoint,omitempty"` // AuthModeStatic; needs network_allowlist:write (an org owner) — permit endpoint to resolve to a private (RFC1918) address
	ForcePathStyle       bool            `json:"force_path_style,omitempty"`       // AuthModeStatic; required by most self-hosted S3-compatible backends
	RoleARN              string          `json:"role_arn,omitempty"`               // AuthModeAssumeRole; the tenant's own IAM role, created in their AWS account ahead of time
	AccessKeyID          string          `json:"access_key_id,omitempty"`          // AuthModeStatic
	SecretAccessKey      string          `json:"secret_access_key,omitempty"`      // AuthModeStatic; write-only, never returned, see bucketResponse
} //@name SetBucketRequest

// bucketResponse describes the tenant's configured S3-compatible bucket.
// None of its fields are secret — access_key_id is an identifier, not a
// credential, and the secret access key is never returned. For
// auth_mode "assume_role", it also includes the two IAM policy documents
// the tenant needs to paste into their own AWS account, so bucket setup
// only takes one PUT plus two copy-pastes.
type bucketResponse struct {
	bucket.Bucket
	TrustPolicy  string `json:"trust_policy,omitempty"`  // auth_mode "assume_role" only: paste as role_arn's trust policy
	BucketPolicy string `json:"bucket_policy,omitempty"` // auth_mode "assume_role" only: paste as the bucket's own bucket policy
} //@name Bucket

// putBucketHandler upserts the tenant's own S3-compatible bucket.
// Idempotent-upsert (PUT), not a POST-collection like upstreams/
// credentials, since it's "the" bucket, not one of many.
//
// @Summary		Set the tenant's S3-compatible bucket
// @Description	Requires the `admin` role on `tenant_id`. auth_mode "assume_role" (real AWS, cross-account
// @Description	STS) returns the IAM trust policy and bucket policy documents the tenant pastes
// @Description	into their own AWS account. auth_mode "static" (any S3-compatible endpoint,
// @Description	e.g. MinIO/RustFS/real AWS, with a long-lived access key) requires this deployment
// @Description	to allow tenant-managed buckets, and auth_mode "assume_role" requires this
// @Description	deployment to have an AWS role it can assume on the tenant's behalf.
// @Description	`allow_private_endpoint` also needs the private-network allowlist feature and the
// @Description	`network_allowlist:write` permission, held by the owner organization role.
// @Tags			storage
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string				true	"Tenant ID"
// @Param			body		body	putBucketRequest	true	"Bucket config"
// @Success		200	{object}	bucketResponse
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: missing/invalid fields for the given auth_mode"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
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

		// A private endpoint bypasses the SSRF guard, the same power as
		// managing the organization's private-network allowlist.
		if req.AllowPrivateEndpoint {
			if !privateEndpointLicensed(c, deps) ||
				!RequireOrgPermission(c, PrincipalFrom(c).OrganizationID, rbac.PermissionNetworkAllowlistWrite) {
				return
			}
		}

		details := validatePutBucketRequest(c.Request.Context(), PrincipalFrom(c).OrganizationID, deps, req)
		if len(details) > 0 {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError,
				"bucket config is invalid for the given auth_mode", details...)
			return
		}

		ctx := c.Request.Context()
		b, err := deps.Buckets.SetBucket(ctx, tenantID, bucket.SetBucketParams{
			Bucket:               req.Bucket,
			Region:               req.Region,
			AuthMode:             req.AuthMode,
			Endpoint:             req.Endpoint,
			PublicEndpoint:       req.PublicEndpoint,
			AllowPrivateEndpoint: req.AllowPrivateEndpoint,
			ForcePathStyle:       req.ForcePathStyle,
			RoleARN:              req.RoleARN,
			AccessKeyID:          req.AccessKeyID,
			SecretAccessKey:      req.SecretAccessKey,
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
		switch {
		case req.Endpoint == "":
		case req.AllowPrivateEndpoint:
			// Owner-approved private endpoint: still never loopback,
			// link-local or cloud-metadata, checked again at dial time.
			if !isHTTPURL(req.Endpoint) || !privateApprovableURL(req.Endpoint) {
				details = append(details, FieldError{Field: "endpoint", Message: "must be an http(s) URL that does not resolve to loopback, link-local, or metadata addresses"})
			}
		case !IsSafeUpstreamURL(ctx, orgID, req.Endpoint):
			details = append(details, FieldError{Field: "endpoint", Message: "must be a public, resolvable http(s) URL — not loopback, link-local, or a private address (an organization owner can approve a private endpoint with allow_private_endpoint)"})
		}
		// Presigned URLs only — kurra never dials it, so no SSRF check.
		if req.PublicEndpoint != "" && !isHTTPURL(req.PublicEndpoint) {
			details = append(details, FieldError{Field: "public_endpoint", Message: "must be an http(s) URL"})
		}

	default:
		details = append(details, FieldError{Field: "auth_mode", Message: "must be \"assume_role\" or \"static\""})
	}
	return details
}

// getBucketHandler returns the tenant's configured S3-compatible bucket.
//
// @Summary		Get the tenant's S3-compatible bucket
// @Description	Requires the `bucket:read` permission on `tenant_id`.
// @Tags			storage
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	bucketResponse
// @Failure		404	{object}	ErrorEnvelope	"not_found: bucket not configured"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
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

// DefaultStorageInfo describes this deployment's default blob store —
// what a tenant with no bucket of their own configured (PUT
// .../tenants/{id}/bucket) falls back to, on a deployment that doesn't
// require every tenant to configure their own bucket. No secrets:
// bucket, endpoint, and region are the only fields returned.
type DefaultStorageInfo struct {
	Kind     string `json:"kind"` // always "s3": kurra has no other storage backend
	Bucket   string `json:"bucket,omitempty"`
	Endpoint string `json:"endpoint,omitempty"` // empty means real AWS, not a custom/rustfs endpoint
	Region   string `json:"region,omitempty"`
} //@name DefaultStorageInfo

// getDefaultStorageHandler reports the deployment's own default blob
// store — see DefaultStorageInfo's doc. No RequireAdminPermission, same
// posture as meHandler: deployment-wide, non-secret config every
// authenticated principal can see, not a tenant resource gated by role.
//
// @Summary		Get the deployment's default blob store
// @Description	No secrets: bucket/endpoint/region only. Every authenticated principal can see this, any role; it's deployment-wide config, not a tenant resource.
// @Tags			storage
// @Produce		json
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
// @Description	Requires the `admin` role on `tenant_id`.
// @Tags			storage
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		204	"no body"
// @Failure		404	{object}	ErrorEnvelope	"not_found: bucket not configured"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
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

// bucketTestConnectionResponse reports a bucket connectivity check as a
// discriminated success/failure rather than an HTTP error status — a
// failed connection to the tenant's own AWS/S3-compatible setup is an
// expected, non-exceptional outcome to report, not a server error.
type bucketTestConnectionResponse struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
} //@name BucketConnectionTestResult

// bucketTestConnectionHandler tests the tenant's already-saved bucket
// config — never a client-supplied one. Testing an arbitrary role_arn/
// endpoint/access key the caller typed into the form but hasn't saved
// isn't a legitimate action here: for auth_mode assume_role, kurra can
// only correctly assume a role whose trust policy already references
// kurra's own identity and the bucket's real, persisted ExternalID (see
// bucket.Bucket.ExternalID's doc) — an unsaved edit has neither yet.
//
// @Summary		Test the tenant's configured S3-compatible bucket
// @Description	Requires the `bucket:test` permission on `tenant_id`. Performs a real connectivity check (STS
// @Description	AssumeRole + a cheap S3 call for auth_mode assume_role; a direct S3 call for
// @Description	auth_mode static) against the tenant's already-saved bucket config, never
// @Description	client-supplied values. A connectivity failure is reported as ok:false with a
// @Description	reason, not an HTTP error status.
// @Tags			storage
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	bucketTestConnectionResponse
// @Failure		404	{object}	ErrorEnvelope	"not_found: no bucket configured, or this deployment has no bucket-testing capability configured"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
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
			slog.WarnContext(ctx, "bucket test connection failed", "tenant_id", tenantID, "error", err)
			c.JSON(http.StatusOK, bucketTestConnectionResponse{OK: false, Reason: describeBucketTestError(err)})
			return
		}
		c.JSON(http.StatusOK, bucketTestConnectionResponse{OK: true})
	}
}

// privateEndpointLicensed reports whether the principal's organization holds
// the private-network allowlist feature, which allow_private_endpoint needs.
// Without an entitlement checker (OSS) or the feature (SaaS) it writes a 403.
func privateEndpointLicensed(c *gin.Context, deps Deps) bool {
	if deps.Entitlement == nil {
		WriteError(c, http.StatusForbidden, CodeForbidden, "private endpoints are not available")
		return false
	}
	ok, err := deps.Entitlement.HasFeature(c.Request.Context(), PrincipalFrom(c).OrganizationID, entitlement.FeaturePrivateNetworkAllowlist)
	if err != nil {
		WriteInternalError(c, err, "entitlement lookup")
		return false
	}
	if !ok {
		WriteError(c, http.StatusForbidden, CodeForbidden, "private endpoints are not available")
		return false
	}
	return true
}

var errUnclassifiedProbe = errors.New("unclassified")

// describeBucketTestError maps a bucket test error to a fixed sentence: the
// network classes describeProbeError knows, else a generic bucket failure.
// The raw error can carry endpoints, resolved addresses and provider detail,
// so it is never returned.
func describeBucketTestError(err error) string {
	if msg := describeProbeError(err); msg != describeProbeError(errUnclassifiedProbe) {
		return msg
	}
	return "The bucket check failed. Verify the bucket name, region, credentials and role."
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

func isHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

func privateApprovableURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && netguard.IsPrivateApprovableHost(u.Hostname())
}
