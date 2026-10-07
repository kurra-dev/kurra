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
	"github.com/kurra-dev/kurra/internal/entitlement"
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
// @Description	endpoint (RustFS, AWS) with a long-lived access key. `allow_private_endpoint` also needs the private-network
// @Description	allowlist feature and the `network_allowlist:write` permission, held by the owner organization role.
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

		details := validatePutBucketRequest(c.Request.Context(), PrincipalFrom(c).OrganizationID, deps, req, ownHosts(c, deps))
		if len(details) > 0 {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError,
				"bucket config is invalid for the given auth_mode", details...)
			return
		}

		ctx := c.Request.Context()
		changes, ok := checkBucketChange(c, deps, tenantID, req)
		if !ok {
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
		})
		if err != nil {
			WriteInternalError(c, err, "set bucket")
			return
		}
		invalidateBucket(deps, tenantID)

		// Detail omits AccessKeyID/SecretAccessKey/RoleARN: bucket, region,
		// auth_mode and the changed field names identify what changed
		// without echoing anything credential-shaped into the audit trail.
		recordBucketAudit(c, deps, tenantID, audit.ActionBucketSet,
			fmt.Sprintf("bucket=%s region=%s auth_mode=%s changed=%s", req.Bucket, req.Region, req.AuthMode, strings.Join(changes, ",")))
		c.JSON(http.StatusOK, toBucketResponse(ctx, deps, b))
	}
}

// checkBucketChange enforces that a tenant keeps one bucket: the bucket isn't
// another tenant's, and once the tenant has content, the change still points
// at the same bucket. It returns the names of the fields that change, and
// false after writing (and auditing) a refusal.
func checkBucketChange(c *gin.Context, deps Deps, tenantID string, req putBucketRequest) ([]string, bool) {
	ctx := c.Request.Context()
	others, err := deps.Buckets.BucketsNamed(ctx, req.Bucket)
	if err != nil {
		WriteInternalError(c, err, "bucket lookup")
		return nil, false
	}
	if err := bucket.CheckNotShared(tenantID, req.AuthMode, req.Endpoint, req.Bucket, others); err != nil {
		refuseBucket(c, deps, tenantID, "another tenant already uses this bucket; each tenant needs a bucket of its own", "bucket="+req.Bucket+" reason=in_use")
		return nil, false
	}

	existing, err := deps.Buckets.ResolveBucket(ctx, tenantID)
	if errors.Is(err, bucket.ErrNotFound) {
		return []string{"created"}, true
	}
	if err != nil {
		WriteInternalError(c, err, "bucket lookup")
		return nil, false
	}
	changes := bucketChanges(existing, req)
	connection := connectionChanges(changes)
	if len(changes) == 0 || (existing.Name == req.Bucket && len(connection) == 0) {
		return changes, true
	}
	hasContent, err := tenantHasContent(ctx, deps, tenantID)
	if err != nil {
		WriteInternalError(c, err, "tenant content lookup")
		return nil, false
	}
	if !hasContent {
		return changes, true
	}
	if existing.Name != req.Bucket {
		refuseBucket(c, deps, tenantID,
			"the bucket name can't change once this tenant has stored content; switching a tenant to a different bucket isn't supported",
			"bucket="+existing.Name+" requested="+req.Bucket+" reason=name_change")
		return nil, false
	}
	candidate := bucket.ResolvedBucket{
		Bucket: bucket.Bucket{
			TenantID: tenantID, Name: req.Bucket, Region: req.Region, AuthMode: req.AuthMode,
			Endpoint: req.Endpoint, PublicEndpoint: req.PublicEndpoint, ForcePathStyle: req.ForcePathStyle,
			AllowPrivateEndpoint: req.AllowPrivateEndpoint, RoleARN: req.RoleARN, ExternalID: existing.ExternalID,
			AccessKeyID: req.AccessKeyID,
		},
		SecretAccessKey: req.SecretAccessKey,
	}
	if deps.BucketTester == nil {
		refuseBucket(c, deps, tenantID, "this deployment can't verify that the new settings reach the same bucket", "reason=no_tester")
		return nil, false
	}
	if err := deps.BucketTester.VerifyMarker(ctx, tenantID, candidate); err != nil {
		slog.WarnContext(ctx, "bucket change refused: marker check failed", "tenant_id", tenantID, "error", err)
		refuseBucket(c, deps, tenantID,
			fmt.Sprintf("the new %s don't reach this tenant's bucket: %s", strings.Join(connection, ", "), describeMarkerError(err)),
			"bucket="+req.Bucket+" changed="+strings.Join(connection, ",")+" reason=marker")
		return nil, false
	}
	return changes, true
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
	add(existing.RoleARN != req.RoleARN || existing.AccessKeyID != req.AccessKeyID || existing.SecretAccessKey != req.SecretAccessKey, "credentials")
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
func refuseBucket(c *gin.Context, deps Deps, tenantID, message, detail string) {
	recordBucketAudit(c, deps, tenantID, audit.ActionBucketRefused, detail)
	WriteError(c, http.StatusConflict, CodeConflict, message)
}

func recordBucketAudit(c *gin.Context, deps Deps, tenantID, action, detail string) {
	if deps.Audit == nil {
		return
	}
	ctx := c.Request.Context()
	event := newAuditEvent(c, action)
	event.Detail = detail
	event.TenantID = tenantID
	if err := deps.Audit.Record(ctx, event); err != nil {
		slog.WarnContext(ctx, "audit record failed", "err", err)
	}
}

// validatePutBucketRequest checks req's fields against its own auth_mode,
// plus (for assume_role) that this deployment even has an assumer role
// identity configured to assume from.
func validatePutBucketRequest(ctx context.Context, orgID string, deps Deps, req putBucketRequest, own []string) []FieldError {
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
		details = append(details, FieldError{Field: "auth_mode", Message: "must be \"assume_role\" or \"static\""})
	}
	if req.PublicEndpoint != "" {
		if msg := validatePublicEndpoint(req.PublicEndpoint, deps.AllowHTTPPublicEndpoint, own); msg != "" {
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
//     SignatureDoesNotMatch;
//   - not one of kurra's own hosts or a subdomain of one: Go clients forward
//     their kurra Authorization header to those, and S3 refuses a request
//     with two authentication mechanisms.
func validatePublicEndpoint(raw string, allowHTTP bool, own []string) string {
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
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	for _, h := range own {
		if h != "" && (host == h || strings.HasSuffix(host, "."+h)) {
			return "must not be kurra's own host or a subdomain of it: clients would send their kurra credentials to storage, which refuses them"
		}
	}
	return ""
}

// ownHosts are the host names kurra itself answers on: the request's host,
// KURRA_BASE_URL's host, and the hostname-addressed registry domain.
func ownHosts(c *gin.Context, deps Deps) []string {
	var hosts []string
	addHost := func(h string) {
		h = strings.TrimSuffix(strings.ToLower(h), ".")
		if h != "" {
			hosts = append(hosts, h)
		}
	}
	if u, err := url.Parse("//" + c.Request.Host); err == nil {
		addHost(u.Hostname())
	}
	if deps.BaseURL != "" {
		if u, err := url.Parse(deps.BaseURL); err == nil {
			addHost(u.Hostname())
		}
	}
	addHost(deps.RegistryBaseDomain)
	return hosts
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
		if _, err := deps.Buckets.GetBucket(ctx, tenantID); errors.Is(err, bucket.ErrNotFound) {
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
				"reason=delete_with_content")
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
		recordBucketAudit(c, deps, tenantID, audit.ActionBucketDelete, "")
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
// for the address clients use, fetched from kurra, plus that URL and a curl
// command an admin can run from a client network, where it matters.
type publicEndpointCheckResponse struct {
	// Status is ok, signature_mismatch, access_denied, tls_error, dns_error,
	// timeout, unreachable, error, not_checked (the endpoint check failed
	// first) or cannot_presign.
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
// @Description	public-endpoint check presigns a GET of that marker for the public endpoint and fetches it from kurra,
// @Description	reporting the S3 error (signature_mismatch, access_denied) or network failure (tls_error, dns_error, timeout,
// @Description	unreachable). unreachable is normal when the public address is only reachable from client networks: run the
// @Description	returned curl command from one. Failures are reported in the body, not as an HTTP error status.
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
	case bucket.PublicOK:
		return "A URL signed for " + p.Host + " downloads from storage. Run the curl command from a client network to confirm clients can reach it too."
	case bucket.PublicSignatureMismatch:
		return "Storage rejected the signature (SignatureDoesNotMatch). The proxy in front of " + p.Host + " must pass the Host header and the path through unchanged, and the region and path-style setting must match the store."
	case bucket.PublicAccessDenied:
		return "Storage answered AccessDenied. A bucket policy (for example an IP or VPC endpoint condition) may refuse requests from kurra's network; run the curl command from a client network."
	case bucket.PublicTLSError:
		return "The TLS handshake with " + p.Host + " failed: its certificate isn't trusted or doesn't cover the host name."
	case bucket.PublicDNSError:
		return p.Host + " doesn't resolve from kurra. That is normal when the public address only resolves on client networks; run the curl command from one."
	case bucket.PublicTimeout:
		return p.Host + " didn't answer in time from kurra. Run the curl command from a client network."
	case bucket.PublicUnreachable:
		return "kurra can't connect to " + p.Host + ". That is normal when the public address is only reachable from client networks; run the curl command from one."
	case bucket.PublicNotChecked:
		return "Not checked: the endpoint check failed first."
	case bucket.PublicCannotPresign:
		return "This storage can't mint presigned URLs, so registries can only proxy downloads through kurra."
	default:
		if p.Detail != "" {
			return "The check failed: " + p.Detail + "."
		}
		return "The check failed."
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
// S3 error codes a misconfigured bucket produces, the network classes
// describeProbeError knows, else a generic bucket failure. The raw error can
// carry endpoints, resolved addresses and provider detail, so it is never
// returned.
func describeBucketTestError(err error) string {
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
func bucketPolicyJSON(roleARN, bucketName string) string {
	doc := map[string]any{
		"Version": "2012-10-17",
		"Statement": []map[string]any{
			{
				"Sid":       "KurraListBucket",
				"Effect":    "Allow",
				"Principal": map[string]string{"AWS": roleARN},
				"Action":    []string{"s3:ListBucket"},
				"Resource":  "arn:aws:s3:::" + bucketName,
			},
			{
				"Sid":       "KurraObjects",
				"Effect":    "Allow",
				"Principal": map[string]string{"AWS": roleARN},
				"Action":    []string{"s3:GetObject", "s3:PutObject", "s3:DeleteObject"},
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
