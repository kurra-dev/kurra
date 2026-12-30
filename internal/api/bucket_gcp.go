package api

import (
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	gcstorage "cloud.google.com/go/storage"
	"github.com/gin-gonic/gin"
	"google.golang.org/api/googleapi"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/bucket"
)

// Both patterns also keep the values safe to quote into the shell commands
// gcpSetup returns.
var (
	gcsBucketNamePattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,220}[a-z0-9]$`)
	gcpServiceAccountPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*@([a-z0-9][a-z0-9.-]*)\.gserviceaccount\.com$`)
	gcpProjectServiceAccount  = regexp.MustCompile(`^[a-z0-9-]+@([a-z][a-z0-9-]+)\.iam\.gserviceaccount\.com$`)
	errGCPNoDeploymentAccount = "this deployment has no Google service account configured (gcp.service_account)"
)

// validateGCPBucketRequest checks a gcp_service_account bucket's fields.
func validateGCPBucketRequest(deps Deps, req putBucketRequest) []FieldError {
	var details []FieldError
	if deps.GCPServiceAccount == "" {
		details = append(details, FieldError{Field: "auth_mode", Message: errGCPNoDeploymentAccount})
	}
	if req.Bucket != "" && !gcsBucketNamePattern.MatchString(req.Bucket) {
		details = append(details, FieldError{Field: "bucket", Message: "must be a Google Cloud Storage bucket name: lowercase letters, digits, dots, dashes and underscores"})
	}
	if msg := serviceAccountProblem(deps, req.ServiceAccount); msg != "" {
		details = append(details, FieldError{Field: "service_account", Message: msg})
	}
	for _, f := range []struct {
		name string
		set  bool
	}{
		{"region", req.Region != ""},
		{"endpoint", req.Endpoint != ""},
		{"public_endpoint", req.PublicEndpoint != ""},
		{"force_path_style", req.ForcePathStyle},
		{"allow_private_endpoint", req.AllowPrivateEndpoint},
		{"role_arn", req.RoleARN != ""},
		{"access_key_id", req.AccessKeyID != ""},
		{"secret_access_key", req.SecretAccessKey != ""},
	} {
		if f.set {
			details = append(details, FieldError{Field: f.name, Message: "doesn't apply to auth_mode \"gcp_service_account\""})
		}
	}
	return details
}

// checkGCPClaim refuses a gcp_service_account bucket, new or with a changed
// bucket or service account, whose claim object doesn't name tenantID. It
// returns false after writing (and auditing) a refusal.
func checkGCPClaim(c *gin.Context, deps Deps, tenantID string, existing *bucket.ResolvedBucket, req putBucketRequest) bool {
	if req.AuthMode != bucket.AuthModeGCPServiceAccount {
		return true
	}
	if existing != nil && existing.AuthMode == req.AuthMode && existing.Name == req.Bucket && existing.ServiceAccount == req.ServiceAccount {
		return true
	}
	meta := map[string]any{"bucket": req.Bucket, "service_account": req.ServiceAccount, "reason": "claim"}
	if deps.BucketTester == nil {
		meta["reason"] = "no_tester"
		refuseBucket(c, deps, tenantID, "this deployment can't verify that the bucket is this tenant's", meta)
		return false
	}
	ctx := c.Request.Context()
	err := deps.BucketTester.VerifyClaim(ctx, tenantID, bucket.ResolvedBucket{Bucket: bucket.Bucket{
		TenantID: tenantID, Name: req.Bucket, AuthMode: req.AuthMode, ServiceAccount: req.ServiceAccount,
	}})
	if err == nil {
		return true
	}
	slog.WarnContext(ctx, "bucket refused: claim check failed", "tenant_id", tenantID, "error", err)
	recordBucketAudit(c, deps, tenantID, audit.ActionBucketRefused, meta)
	WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "kurra can't confirm this bucket is this tenant's",
		FieldError{Field: "bucket", Message: describeMarkerError(err)})
	return false
}

type gcpSetupRequest struct {
	// Bucket is the Google Cloud Storage bucket's name.
	Bucket string `json:"bucket"`
	// ServiceAccount is the tenant's service account email.
	ServiceAccount string `json:"service_account"`
} //@name GCPBucketSetupRequest

// gcpSetupResponse is what a gcp_service_account bucket needs before kurra
// will use it.
type gcpSetupResponse struct {
	// KurraServiceAccount is this deployment's own service account, which
	// needs Token Creator on service_account.
	KurraServiceAccount string `json:"kurra_service_account"`
	// ClaimObject is the object the tenant uploads, holding ClaimValue.
	ClaimObject string `json:"claim_object"`
	// ClaimValue is this tenant's ID.
	ClaimValue string `json:"claim_value"`
	// Commands are gcloud commands that make both grants and upload the
	// claim object, run as someone who administers the bucket and the
	// service account.
	Commands []string `json:"commands"`
} //@name GCPBucketSetup

func gcpSetup(kurraAccount, tenantID, bucketName, serviceAccount string) gcpSetupResponse {
	project := ""
	if m := gcpProjectServiceAccount.FindStringSubmatch(serviceAccount); m != nil {
		project = " --project=" + m[1]
	}
	claim := "gs://" + bucketName + "/" + bucket.ClaimKey
	return gcpSetupResponse{
		KurraServiceAccount: kurraAccount,
		ClaimObject:         claim,
		ClaimValue:          tenantID,
		Commands: []string{
			"gcloud iam service-accounts add-iam-policy-binding " + serviceAccount + project +
				" --member=serviceAccount:" + kurraAccount + " --role=roles/iam.serviceAccountTokenCreator",
			"gcloud storage buckets add-iam-policy-binding gs://" + bucketName +
				" --member=serviceAccount:" + serviceAccount + " --role=roles/storage.objectUser",
			"printf '%s' '" + tenantID + "' | gcloud storage cp - " + claim,
		},
	}
}

// gcpSetupHandler returns the grants and claim object a Google Cloud Storage
// bucket needs, without changing anything.
//
// @Summary		Get the setup steps for a Google Cloud Storage bucket
// @Description	Requires the `bucket:write` permission on `tenant_id`. Returns the gcloud commands that let this
// @Description	deployment's service account act as service_account, grant service_account access to the bucket, and
// @Description	upload the claim object that proves the bucket is this tenant's. Run them, then PUT the bucket with
// @Description	auth_mode "gcp_service_account". Changes nothing. Needs this deployment to have a Google service account.
// @Tags			storage
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string			true	"Tenant ID"
// @Param			body		body	gcpSetupRequest	true	"Bucket and service account"
// @Success		200	{object}	gcpSetupResponse
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bucket or service_account is invalid, or this deployment has no Google service account"
// @Router			/api/v1/tenants/{tenant_id}/bucket/gcp-setup [post]
func gcpSetupHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		var req gcpSetupRequest
		if !BindJSON(c, &req) {
			return
		}
		var details []FieldError
		if deps.GCPServiceAccount == "" {
			details = append(details, FieldError{Field: "auth_mode", Message: errGCPNoDeploymentAccount})
		}
		if !gcsBucketNamePattern.MatchString(req.Bucket) {
			details = append(details, FieldError{Field: "bucket", Message: "must be a Google Cloud Storage bucket name: lowercase letters, digits, dots, dashes and underscores"})
		}
		if msg := serviceAccountProblem(deps, req.ServiceAccount); msg != "" {
			details = append(details, FieldError{Field: "service_account", Message: msg})
		}
		if len(details) > 0 {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "these settings can't reach a Google Cloud Storage bucket", details...)
			return
		}
		c.JSON(http.StatusOK, gcpSetup(deps.GCPServiceAccount, tenantID, req.Bucket, req.ServiceAccount))
	}
}

// serviceAccountProblem says why sa can't be a tenant's service account, or "".
// Kurra's own account is refused: the tenant's grants belong on an account of
// their own, and kurra can't impersonate itself without a grant on itself.
func serviceAccountProblem(deps Deps, sa string) string {
	if !gcpServiceAccountPattern.MatchString(sa) {
		return "must be a service account email, such as kurra-storage@my-project.iam.gserviceaccount.com"
	}
	if deps.GCPServiceAccount != "" && strings.EqualFold(sa, deps.GCPServiceAccount) {
		return "is kurra's own service account; name the service account that has access to the bucket"
	}
	return ""
}

// describeGCSError maps a Google Cloud Storage or impersonation error to a
// fixed sentence, and false when err is neither.
func describeGCSError(err error) (string, bool) {
	if errors.Is(err, gcstorage.ErrBucketNotExist) {
		return "The bucket doesn't exist.", true
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "could not find default credentials"):
		return "This deployment has no Google credentials to sign in with.", true
	case strings.Contains(msg, "impersonate"):
		return "Kurra's service account can't act as the bucket's service account. Grant it roles/iam.serviceAccountTokenCreator on that service account.", true
	}
	var gerr *googleapi.Error
	if errors.As(err, &gerr) {
		switch gerr.Code {
		case http.StatusUnauthorized, http.StatusForbidden:
			return "Access denied. The service account needs roles/storage.objectUser on the bucket.", true
		case http.StatusNotFound:
			return "The bucket doesn't exist.", true
		}
		return "The bucket check failed. Verify the bucket name and service account.", true
	}
	return "", false
}
