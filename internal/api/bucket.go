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
	"time"

	"github.com/aws/smithy-go"
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/bucket"
	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/rbac"
)

type putBucketRequest struct {
	Bucket               string          `json:"bucket"`
	Region               string          `json:"region"`
	AuthMode             bucket.AuthMode `json:"auth_mode"`
	Endpoint             string          `json:"endpoint,omitempty"`               // AuthModeStatic; custom S3-compatible endpoint (MinIO/RustFS), blank = real AWS
	PublicEndpoint       string          `json:"public_endpoint,omitempty"`        // both auth modes; the address presigned URLs are signed for when clients reach storage at a different address than kurra does; blank = endpoint
	AllowPrivateEndpoint bool            `json:"allow_private_endpoint,omitempty"` // AuthModeStatic; needs network_allowlist:write (an org owner) — permit endpoint to resolve to a private (RFC1918) address
	ForcePathStyle       bool            `json:"force_path_style,omitempty"`       // AuthModeStatic; required by most self-hosted S3-compatible backends
	RoleARN              string          `json:"role_arn,omitempty"`               // AuthModeAssumeRole; the tenant's own IAM role, created in their AWS account ahead of time
	AccessKeyID          string          `json:"access_key_id,omitempty"`          // AuthModeStatic
	SecretAccessKey      string          `json:"secret_access_key,omitempty"`      // AuthModeStatic; write-only, never returned, see bucketResponse
	ServiceAccount       string          `json:"service_account,omitempty"`        // AuthModeGCPServiceAccount; the tenant's Google service account email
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
	// GCPSetup is auth_mode "gcp_service_account" only: the grants and claim
	// object the bucket needs.
	GCPSetup *gcpSetupResponse `json:"gcp_setup,omitempty"`
	// CanPresign reports whether this storage can mint presigned URLs, which
	// a registry's redirect delivery mode needs.
	CanPresign bool `json:"can_presign"`
	// HasContent reports whether the tenant has stored anything. Once it
	// has, the bucket name can't change and the config can't be deleted:
	// switching a tenant to a different bucket isn't supported.
	HasContent bool `json:"has_content"`
} //@name Bucket

// putBucketHandler upserts the tenant's own S3-compatible bucket.
//
// @Summary		Set the tenant's S3-compatible bucket
// @Description	Requires the `bucket:write` permission on `tenant_id`. Every tenant must configure its own bucket before
// @Description	anything can be fetched, published or downloaded. auth_mode "assume_role" (real AWS, cross-account STS)
// @Description	returns the IAM trust policy and bucket policy documents the tenant pastes into their own AWS account, and
// @Description	requires this deployment to have an AWS role it can assume. auth_mode "static" reaches any S3-compatible
// @Description	endpoint (RustFS, AWS) with a long-lived access key. auth_mode "gcp_service_account" reaches a Google
// @Description	Cloud Storage bucket by impersonating service_account; it needs this deployment to have a Google service
// @Description	account, and is refused (422) until the bucket holds the claim object POST .../bucket/gcp-setup describes.
// @Description	`allow_private_endpoint` also needs the `network_allowlist:write` permission, held by the owner
// @Description	organization role.
// @Description
// @Description	public_endpoint is the address presigned URLs are signed for, when clients reach storage at a different
// @Description	address than kurra does. It must be https (unless the deployment allows http), have no path, query or
// @Description	fragment, and not be kurra's own host or a subdomain of it. The proxy in front of it must pass the Host header
// @Description	and path through unchanged.
// @Description
// @Description	One bucket belongs to one tenant: a bucket another tenant uses is refused (409). Once the tenant has stored
// @Description	content, the bucket name can't change (409), and a change to the endpoint, region, auth mode or credentials is
// @Description	accepted only if kurra can read the bucket's ownership marker through the new settings and it names this
// @Description	tenant (409 otherwise). public_endpoint and force_path_style stay editable. Refusals are audited.
// @Tags			storage
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string				true	"Tenant ID"
// @Param			body		body	putBucketRequest	true	"Bucket config"
// @Success		200	{object}	bucketResponse
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		409	{object}	ErrorEnvelope	"conflict: another tenant uses this bucket, or the change would point the tenant at a different bucket"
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
		if !BindJSON(c, &req) {
			return
		}

		// A private endpoint bypasses the SSRF guard, the same power as
		// managing the organization's private-network allowlist.
		if req.AllowPrivateEndpoint {
			if !RequireOrgPermission(c, PrincipalFrom(c).OrganizationID, rbac.PermissionNetworkAllowlistWrite) {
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
		existing, ok := checkBucketChange(c, deps, tenantID, req)
		if !ok {
			return
		}
		if !checkGCPClaim(c, deps, tenantID, existing, req) {
			return
		}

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
			ServiceAccount:       req.ServiceAccount,
		})
		if err != nil {
			WriteInternalError(c, err, "set bucket")
			return
		}
		invalidateBucket(deps, tenantID)

		recordBucketAudit(c, deps, tenantID, audit.ActionBucketSet, bucketSetAuditMetadata(existing, req))
		c.JSON(http.StatusOK, toBucketResponse(ctx, deps, b))
	}
}

// bucketSetAuditMetadata is a bucket write's audit metadata: the new
// settings for a first bucket, else what changed on existing. Credentials
// (role ARN, access key id, secret) are only ever marked changed.
func bucketSetAuditMetadata(existing *bucket.ResolvedBucket, req putBucketRequest) map[string]any {
	m := map[string]any{
		"bucket":    req.Bucket,
		"region":    req.Region,
		"auth_mode": string(req.AuthMode),
	}
	if existing == nil {
		m["created"] = true
		m["endpoint"] = req.Endpoint
		m["public_endpoint"] = req.PublicEndpoint
		m["allow_private_endpoint"] = req.AllowPrivateEndpoint
		m["force_path_style"] = req.ForcePathStyle
		if req.ServiceAccount != "" {
			m["service_account"] = req.ServiceAccount
		}
		return m
	}
	ch := audit.Changes{}
	ch.Set("bucket", existing.Name, req.Bucket)
	ch.Set("endpoint", existing.Endpoint, req.Endpoint)
	ch.Set("region", existing.Region, req.Region)
	ch.Set("auth_mode", string(existing.AuthMode), string(req.AuthMode))
	ch.Set("allow_private_endpoint", existing.AllowPrivateEndpoint, req.AllowPrivateEndpoint)
	ch.Set("public_endpoint", existing.PublicEndpoint, req.PublicEndpoint)
	ch.Set("force_path_style", existing.ForcePathStyle, req.ForcePathStyle)
	ch.Set("service_account", existing.ServiceAccount, req.ServiceAccount)
	ch.SetSensitive("role_arn", existing.RoleARN != req.RoleARN)
	ch.SetSensitive("access_key_id", existing.AccessKeyID != req.AccessKeyID)
	ch.SetSensitive("secret_access_key", existing.SecretAccessKey != req.SecretAccessKey)
	return ch.Apply(m)
}

// checkBucketChange enforces that a tenant keeps one bucket: the bucket isn't
// another tenant's, and once the tenant has content, the change still points
// at the same bucket. It returns the tenant's current bucket (nil when it has
// none), and false after writing (and auditing) a refusal.
func checkBucketChange(c *gin.Context, deps Deps, tenantID string, req putBucketRequest) (*bucket.ResolvedBucket, bool) {
	ctx := c.Request.Context()
	others, err := deps.Buckets.BucketsNamed(ctx, req.Bucket)
	if err != nil {
		WriteInternalError(c, err, "bucket lookup")
		return nil, false
	}
	if err := bucket.CheckNotShared(tenantID, req.AuthMode, req.Endpoint, req.Bucket, others); err != nil {
		refuseBucket(c, deps, tenantID, "another tenant already uses this bucket; each tenant needs a bucket of its own",
			map[string]any{"bucket": req.Bucket, "reason": "in_use"})
		return nil, false
	}

	existing, err := deps.Buckets.ResolveBucket(ctx, tenantID)
	if errors.Is(err, bucket.ErrNotFound) {
		return nil, true
	}
	if err != nil {
		WriteInternalError(c, err, "bucket lookup")
		return nil, false
	}
	changes := bucketChanges(existing, req)
	connection := connectionChanges(changes)
	if len(changes) == 0 || (existing.Name == req.Bucket && len(connection) == 0) {
		return &existing, true
	}
	hasContent, err := tenantHasContent(ctx, deps, tenantID)
	if err != nil {
		WriteInternalError(c, err, "tenant content lookup")
		return nil, false
	}
	if !hasContent {
		return &existing, true
	}
	if existing.Name != req.Bucket {
		refuseBucket(c, deps, tenantID,
			"the bucket name can't change once this tenant has stored content; switching a tenant to a different bucket isn't supported",
			map[string]any{"bucket": existing.Name, "requested_bucket": req.Bucket, "reason": "name_change"})
		return nil, false
	}
	candidate := bucket.ResolvedBucket{
		Bucket: bucket.Bucket{
			TenantID: tenantID, Name: req.Bucket, Region: req.Region, AuthMode: req.AuthMode,
			Endpoint: req.Endpoint, PublicEndpoint: req.PublicEndpoint, ForcePathStyle: req.ForcePathStyle,
			AllowPrivateEndpoint: req.AllowPrivateEndpoint, RoleARN: req.RoleARN, ExternalID: existing.ExternalID,
			AccessKeyID: req.AccessKeyID, ServiceAccount: req.ServiceAccount,
		},
		SecretAccessKey: req.SecretAccessKey,
	}
	if deps.BucketTester == nil {
		refuseBucket(c, deps, tenantID, "this deployment can't verify that the new settings reach the same bucket",
			map[string]any{"bucket": req.Bucket, "reason": "no_tester"})
		return nil, false
	}
	if err := deps.BucketTester.VerifyMarker(ctx, tenantID, candidate); err != nil {
		slog.WarnContext(ctx, "bucket change refused: marker check failed", "tenant_id", tenantID, "error", err)
		refuseBucket(c, deps, tenantID,
			fmt.Sprintf("the new %s don't reach this tenant's bucket: %s", strings.Join(connection, ", "), describeMarkerError(err)),
			map[string]any{"bucket": req.Bucket, "fields": connection, "reason": "marker"})
		return nil, false
	}
	return &existing, true
}

// bucketChanges lists the fields req changes on existing.
func bucketChanges(existing bucket.ResolvedBucket, req putBucketRequest) []string {
	var changes []string
	add := func(changed bool, name string) {
		if changed {
			changes = append(changes, name)
		}
	}
	add(existing.Name != req.Bucket, "bucket")
	add(existing.Endpoint != req.Endpoint, "endpoint")
	add(existing.Region != req.Region, "region")
	add(existing.AuthMode != req.AuthMode, "auth_mode")
	add(existing.RoleARN != req.RoleARN || existing.AccessKeyID != req.AccessKeyID || existing.SecretAccessKey != req.SecretAccessKey ||
		existing.ServiceAccount != req.ServiceAccount, "credentials")
	add(existing.AllowPrivateEndpoint != req.AllowPrivateEndpoint, "allow_private_endpoint")
	add(existing.PublicEndpoint != req.PublicEndpoint, "public_endpoint")
	add(existing.ForcePathStyle != req.ForcePathStyle, "force_path_style")
	return changes
}

// connectionChanges keeps the changes that could point kurra at a different
// bucket. public_endpoint and force_path_style only affect how URLs are
// formed, so they stay editable.
func connectionChanges(changes []string) []string {
	var out []string
	for _, ch := range changes {
		switch ch {
		case "endpoint", "region", "auth_mode", "credentials", "allow_private_endpoint":
			out = append(out, ch)
		}
	}
	return out
}

func describeMarkerError(err error) string {
	switch {
	case errors.Is(err, bucket.ErrMarkerMismatch):
		return "the bucket they reach belongs to another tenant"
	case errors.Is(err, bucket.ErrMarkerMissing):
		return "the bucket they reach has no kurra ownership marker, so it isn't this tenant's bucket"
	case errors.Is(err, bucket.ErrClaimMissing):
		return "The bucket has no claim object. Upload " + bucket.ClaimKey + " holding this tenant's ID, as POST .../bucket/gcp-setup shows, to prove the bucket is this tenant's."
	case errors.Is(err, bucket.ErrClaimMismatch):
		return "The bucket's claim object names another tenant."
	default:
		return describeBucketTestError(err)
	}
}

// tenantHasContent reports whether tenantID has stored anything; without a
// checker it answers true, which refuses rather than risks a switch.
func tenantHasContent(ctx context.Context, deps Deps, tenantID string) (bool, error) {
	if deps.TenantContent == nil {
		return true, nil
	}
	return deps.TenantContent.HasAny(ctx, tenantID)
}

// refuseBucket answers a refused bucket change with 409 and audits it.
func refuseBucket(c *gin.Context, deps Deps, tenantID, message string, meta map[string]any) {
	recordBucketAudit(c, deps, tenantID, audit.ActionBucketRefused, meta)
	WriteError(c, http.StatusConflict, CodeConflict, message)
}

func recordBucketAudit(c *gin.Context, deps Deps, tenantID, action string, meta map[string]any) {
	if deps.Audit == nil {
		return
	}
	ctx := c.Request.Context()
	event := newAuditEvent(c, action)
	for k, v := range meta {
		event.Metadata[k] = v
	}
	event.TenantID = tenantID
	if err := deps.Audit.Record(ctx, event); err != nil {
		slog.WarnContext(ctx, "audit record failed", "err", err)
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
	if req.Region == "" && req.AuthMode != bucket.AuthModeGCPServiceAccount {
		details = append(details, FieldError{Field: "region", Message: "is required"})
	}
	switch req.AuthMode {
	case bucket.AuthModeGCPServiceAccount:
		details = append(details, validateGCPBucketRequest(deps, req)...)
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
		// Endpoint is optional (blank means real AWS), but once set it's an
		// outbound target kurra dials, so it gets the same SSRF check as an
		// upstream URL.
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
	default:
		details = append(details, FieldError{Field: "auth_mode", Message: "must be \"assume_role\", \"static\" or \"gcp_service_account\""})
	}
	if req.ServiceAccount != "" && req.AuthMode != bucket.AuthModeGCPServiceAccount {
		details = append(details, FieldError{Field: "service_account", Message: "applies only to auth_mode \"gcp_service_account\""})
	}
	if req.PublicEndpoint != "" && req.AuthMode != bucket.AuthModeGCPServiceAccount {
		if msg := validatePublicEndpoint(req.PublicEndpoint, deps.AllowHTTPPublicEndpoint); msg != "" {
			details = append(details, FieldError{Field: "public_endpoint", Message: msg})
		}
	}
	return details
}

// validatePublicEndpoint checks a bucket's public endpoint, returning why it
// is refused or "". Presigned URLs carry this host to clients, so:
//   - https, unless allowHTTP: apt and the go command refuse an https-to-http
//     redirect, and a signed URL sent over http can be read on the wire;
//   - no path, query or fragment: SigV4 signs the request path, so storage
//     served under a path prefix fails every request with
//     SignatureDoesNotMatch.
func validatePublicEndpoint(raw string, allowHTTP bool) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.Opaque != "" {
		return "must be an absolute URL such as https://storage.example.com"
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !allowHTTP {
			return "must use https: clients such as apt and go refuse a redirect from https to http, and a signed URL sent over http can be read on the wire"
		}
	default:
		return "must be an https URL"
	}
	if u.User != nil {
		return "must not carry credentials"
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return "must have no path, query or fragment: storage must be served at the root of the public host, because signed URLs cover the request path"
	}
	return ""
}

// getBucketHandler returns the tenant's configured S3-compatible bucket.
//
// @Summary		Get the tenant's S3-compatible bucket
// @Description	Requires the `bucket:read` permission on `tenant_id`. can_presign reports whether this storage can mint
// @Description	presigned URLs (needed by the redirect delivery mode); has_content whether the tenant has stored anything,
// @Description	which freezes the bucket name. A tenant without storage gets 404 with code bucket_not_configured: nothing
// @Description	can be fetched, published or downloaded until an admin configures it.
// @Tags			storage
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	bucketResponse
// @Failure		404	{object}	ErrorEnvelope	"bucket_not_configured: this tenant has no storage configured"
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
			WriteError(c, http.StatusNotFound, CodeBucketNotConfigured, BucketNotConfiguredMessage)
			return
		}
		if err != nil {
			WriteInternalError(c, err, "bucket lookup")
			return
		}
		c.JSON(http.StatusOK, toBucketResponse(c.Request.Context(), deps, b))
	}
}

type assumeRolePoliciesRequest struct {
	// RoleARN is the role the tenant will switch the bucket to.
	RoleARN string `json:"role_arn"`
} //@name AssumeRolePoliciesRequest

// assumeRolePoliciesResponse holds the policies a role needs before the
// tenant's bucket can switch to it.
type assumeRolePoliciesResponse struct {
	ExternalID   string `json:"external_id"`   // the tenant's stored external ID, which the trust policy requires
	TrustPolicy  string `json:"trust_policy"`  // paste as role_arn's trust policy
	BucketPolicy string `json:"bucket_policy"` // paste as the bucket's own bucket policy
} //@name AssumeRolePolicies

// assumeRolePoliciesHandler returns the trust and bucket policies for
// role_arn, built from the tenant's saved bucket, without changing it.
//
// @Summary		Get the AWS policies for switching the tenant's bucket to a role
// @Description	Requires the `bucket:write` permission on `tenant_id`. Returns the trust policy and bucket policy that
// @Description	role_arn needs, built from the saved bucket and its external ID, and changes nothing. Apply both in AWS
// @Description	before a PUT that switches a bucket with content to auth_mode "assume_role": that PUT assumes the role to
// @Description	check the bucket's ownership marker, so the role must already trust kurra with this external ID. Needs
// @Description	this deployment to have an AWS role it can assume.
// @Tags			storage
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string						true	"Tenant ID"
// @Param			body		body	assumeRolePoliciesRequest	true	"Role to switch to"
// @Success		200	{object}	assumeRolePoliciesResponse
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		404	{object}	ErrorEnvelope	"bucket_not_configured: this tenant has no storage configured"
// @Failure		409	{object}	ErrorEnvelope	"conflict: the saved bucket has no external ID yet; save it once to generate one"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: role_arn is invalid, or this deployment has no AWS assumer role"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/bucket/assume-role-policies [post]
func assumeRolePoliciesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		var req assumeRolePoliciesRequest
		if !BindJSON(c, &req) {
			return
		}
		var details []FieldError
		if deps.AWSAssumerRoleARN == "" {
			details = append(details, FieldError{Field: "auth_mode", Message: "this deployment has no AWS assumer role configured — use \"static\" instead"})
		}
		if !isValidRoleARN(req.RoleARN) {
			details = append(details, FieldError{Field: "role_arn", Message: "must look like arn:aws:iam::<account>:role/<name>"})
		}
		if len(details) > 0 {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "these settings can't assume a role", details...)
			return
		}

		b, err := deps.Buckets.GetBucket(c.Request.Context(), tenantID)
		if errors.Is(err, bucket.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeBucketNotConfigured, BucketNotConfiguredMessage)
			return
		}
		if err != nil {
			WriteInternalError(c, err, "bucket lookup")
			return
		}
		if b.ExternalID == "" {
			WriteError(c, http.StatusConflict, CodeConflict, "this bucket has no external ID yet; save it once to generate one")
			return
		}

		c.JSON(http.StatusOK, assumeRolePoliciesResponse{
			ExternalID:   b.ExternalID,
			TrustPolicy:  trustPolicyJSON(deps.AWSAssumerRoleARN, b.ExternalID),
			BucketPolicy: bucketPolicyJSON(req.RoleARN, b.Name),
		})
	}
}

func toBucketResponse(ctx context.Context, deps Deps, b bucket.Bucket) bucketResponse {
	resp := bucketResponse{Bucket: b}
	if deps.Gateway != nil {
		if ok, err := deps.Gateway.CanPresign(ctx, b.TenantID); err == nil {
			resp.CanPresign = ok
		}
	}
	if has, err := tenantHasContent(ctx, deps, b.TenantID); err == nil {
		resp.HasContent = has
	} else {
		resp.HasContent = true
	}
	if b.AuthMode == bucket.AuthModeAssumeRole {
		resp.TrustPolicy = trustPolicyJSON(deps.AWSAssumerRoleARN, b.ExternalID)
		resp.BucketPolicy = bucketPolicyJSON(b.RoleARN, b.Name)
	}
	if b.AuthMode == bucket.AuthModeGCPServiceAccount && deps.GCPServiceAccount != "" {
		setup := gcpSetup(deps.GCPServiceAccount, b.TenantID, b.Name, b.ServiceAccount)
		resp.GCPSetup = &setup
	}
	return resp
}

// deleteBucketHandler removes the tenant's configured S3-compatible
// bucket.
//
// @Summary		Delete the tenant's S3-compatible bucket
// @Description	Requires the `bucket:write` permission on `tenant_id`. Refused (409) while the tenant has stored content:
// @Description	switching a tenant to a different bucket isn't supported. Refusals are audited.
// @Tags			storage
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		204	"no body"
// @Failure		404	{object}	ErrorEnvelope	"bucket_not_configured: this tenant has no storage configured"
// @Failure		409	{object}	ErrorEnvelope	"conflict: the tenant has stored content"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/bucket [delete]
func deleteBucketHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		ctx := c.Request.Context()
		current, err := deps.Buckets.GetBucket(ctx, tenantID)
		if errors.Is(err, bucket.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeBucketNotConfigured, BucketNotConfiguredMessage)
			return
		} else if err != nil {
			WriteInternalError(c, err, "bucket lookup")
			return
		}
		hasContent, err := tenantHasContent(ctx, deps, tenantID)
		if err != nil {
			WriteInternalError(c, err, "tenant content lookup")
			return
		}
		if hasContent {
			refuseBucket(c, deps, tenantID,
				"storage can't be removed while this tenant has stored content; switching a tenant to a different bucket isn't supported",
				map[string]any{"bucket": current.Name, "reason": "delete_with_content"})
			return
		}

		err = deps.Buckets.DeleteBucket(ctx, tenantID)
		if errors.Is(err, bucket.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeBucketNotConfigured, BucketNotConfiguredMessage)
			return
		}
		if err != nil {
			WriteInternalError(c, err, "delete bucket")
			return
		}
		invalidateBucket(deps, tenantID)
		recordBucketAudit(c, deps, tenantID, audit.ActionBucketDelete, map[string]any{
			"bucket":    current.Name,
			"region":    current.Region,
			"auth_mode": string(current.AuthMode),
		})
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// invalidateBucket makes this replica's request path use a changed bucket
// config on its next request instead of after its cache expires.
func invalidateBucket(deps Deps, tenantID string) {
	if deps.BucketCache != nil {
		deps.BucketCache.Invalidate(tenantID)
	}
}

// bucketTestConnectionResponse reports a bucket connectivity check as a
// discriminated success/failure rather than an HTTP error status — a
// failed connection to the tenant's own storage is an expected outcome to
// report, not a server error.
type bucketTestConnectionResponse struct {
	// OK and Reason are the endpoint check: kurra reached the bucket through
	// its endpoint, read it, and the bucket's ownership marker is this
	// tenant's.
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
	// CanPresign reports whether this storage can mint presigned URLs.
	CanPresign bool `json:"can_presign"`
	// PublicEndpoint is the public-endpoint check.
	PublicEndpoint publicEndpointCheckResponse `json:"public_endpoint"`
} //@name BucketConnectionTestResult

// publicEndpointCheckResponse is the public-endpoint check: a URL presigned
// for the address clients use, never fetched by kurra, plus that URL and a
// curl command an admin can run from a client network.
type publicEndpointCheckResponse struct {
	// Status is signed, error (signing failed), not_checked (the endpoint
	// check failed first) or cannot_presign.
	Status bucket.PublicStatus `json:"status"`
	// Host is the host presigned URLs are signed for.
	Host string `json:"host,omitempty"`
	// Message explains Status in a sentence.
	Message string `json:"message"`
	// ProbeURL is a presigned GET of a small object in the bucket, valid
	// until ProbeExpiresAt; it answers 200 from any network that can reach
	// storage. A bearer URL: share it only with whoever runs the check.
	ProbeURL       string     `json:"probe_url,omitempty"`
	ProbeExpiresAt *time.Time `json:"probe_expires_at,omitempty"`
	// CurlCommand fetches ProbeURL and prints the HTTP status; 200 means
	// storage is reachable from where it runs.
	CurlCommand string `json:"curl_command,omitempty"`
} //@name BucketPublicEndpointCheck

// bucketTestConnectionHandler tests the tenant's already-saved bucket
// config — never a client-supplied one: for assume_role, kurra can only
// correctly assume a role whose trust policy already references kurra's
// identity and the bucket's persisted ExternalID.
//
// @Summary		Test the tenant's configured S3-compatible bucket
// @Description	Requires the `bucket:test` permission on `tenant_id`. Checks the saved config, never client-supplied values.
// @Description	The endpoint check (ok, reason) reaches the bucket through its endpoint (assuming the role first for
// @Description	assume_role), reads it, and checks the bucket's ownership marker, writing it on the first success. The
// @Description	public-endpoint check presigns a GET of that marker for the public endpoint (status signed) but never fetches
// @Description	it: the network between clients and storage is not kurra's to judge. Run the returned curl command from a
// @Description	client network to check it. Failures are reported in the body, not as an HTTP error status.
// @Tags			storage
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	bucketTestConnectionResponse
// @Failure		404	{object}	ErrorEnvelope	"bucket_not_configured: this tenant has no storage configured"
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
			WriteError(c, http.StatusNotFound, CodeBucketNotConfigured, BucketNotConfiguredMessage)
			return
		}
		if err != nil {
			WriteInternalError(c, err, "get bucket")
			return
		}

		res := deps.BucketTester.Test(ctx, tenantID, b)
		resp := bucketTestConnectionResponse{OK: res.EndpointErr == nil, CanPresign: res.CanPresign, PublicEndpoint: toPublicCheckResponse(res.Public)}
		if res.EndpointErr != nil {
			slog.WarnContext(ctx, "bucket test connection failed", "tenant_id", tenantID, "error", res.EndpointErr)
			resp.Reason = describeMarkerError(res.EndpointErr)
		}
		// Which host presigned the probe is logged; the URL itself is a
		// bearer credential and never is.
		slog.InfoContext(ctx, "bucket public endpoint checked", "tenant_id", tenantID, "presign_host", res.Public.Host, "status", res.Public.Status)
		c.JSON(http.StatusOK, resp)
	}
}

func toPublicCheckResponse(p bucket.PublicCheck) publicEndpointCheckResponse {
	out := publicEndpointCheckResponse{Status: p.Status, Host: p.Host, Message: publicCheckMessage(p)}
	if p.ProbeURL != "" {
		expires := p.ProbeExpiresAt
		out.ProbeURL = p.ProbeURL
		out.ProbeExpiresAt = &expires
		out.CurlCommand = "curl -sS -o /dev/null -w '%{http_code}\\n' '" + strings.ReplaceAll(p.ProbeURL, "'", "'\\''") + "'"
	}
	return out
}

func publicCheckMessage(p bucket.PublicCheck) string {
	switch p.Status {
	case bucket.PublicSigned:
		return "Kurra signed a test URL for " + p.Host + " but did not fetch it: the network between clients and storage is not something Kurra can judge. Run the curl command from a client network; 200 means clients can download directly from the storage medium. SignatureDoesNotMatch means the proxy in front of " + p.Host + " must pass the Host header and the path through unchanged, and the region and path-style setting must match the store."
	case bucket.PublicNotChecked:
		return "Not checked: the endpoint check failed first."
	case bucket.PublicCannotPresign:
		return "This bucket has no public endpoint, so registries stream downloads through kurra. Set public_endpoint to the address clients reach storage at to let them download from storage directly."
	default:
		if p.Detail != "" {
			return "The check failed: " + p.Detail + "."
		}
		return "The check failed."
	}
}

var errUnclassifiedProbe = errors.New("unclassified")

// describeBucketTestError maps a bucket test error to a fixed sentence: the
// S3 error codes a misconfigured bucket produces, the network classes
// describeProbeError knows, else a generic bucket failure. The raw error can
// carry endpoints, resolved addresses and provider detail, so it is never
// returned.
func describeBucketTestError(err error) string {
	if errors.Is(err, bucket.ErrNoExternalID) {
		return "This bucket has no external ID to assume the role with. Save the bucket once to generate one, then update the role's trust policy."
	}
	if msg, ok := describeGCSError(err); ok {
		return msg
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "AccessDenied", "Forbidden":
			return "Access denied. The credentials or role need s3:ListBucket on the bucket and s3:GetObject, s3:PutObject and s3:DeleteObject on its objects."
		case "NoSuchBucket", "NotFound":
			return "The bucket doesn't exist at this endpoint and region."
		case "InvalidAccessKeyId", "SignatureDoesNotMatch":
			return "The access key or secret was rejected."
		case "AuthorizationHeaderMalformed", "PermanentRedirect":
			return "The region doesn't match the bucket's region."
		}
	}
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
// bucket, granting roleARN (the role their trust policy lets kurra assume)
// access to it. s3:ListBucket on the bucket itself is what makes S3 answer
// a missing key with 404 rather than 403, which every cache miss relies on.
// The multipart actions let kurra find and abort the uploads a crashed write
// left open.
func bucketPolicyJSON(roleARN, bucketName string) string {
	doc := map[string]any{
		"Version": "2012-10-17",
		"Statement": []map[string]any{
			{
				"Sid":       "KurraListBucket",
				"Effect":    "Allow",
				"Principal": map[string]string{"AWS": roleARN},
				"Action":    []string{"s3:ListBucket", "s3:ListBucketMultipartUploads"},
				"Resource":  "arn:aws:s3:::" + bucketName,
			},
			{
				"Sid":       "KurraObjects",
				"Effect":    "Allow",
				"Principal": map[string]string{"AWS": roleARN},
				"Action":    []string{"s3:GetObject", "s3:PutObject", "s3:DeleteObject", "s3:AbortMultipartUpload"},
				"Resource":  "arn:aws:s3:::" + bucketName + "/*",
			},
		},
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
