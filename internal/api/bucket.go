package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/therealgambo/cachegate/internal/bucket"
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

// putBucketHandler upserts the tenant's own cross-account S3 bucket — see
// internal/bucket and the architecture doc. Idempotent-upsert (PUT), not a
// POST-collection like upstreams/credentials, since it's "the" bucket, not
// one of many.
func putBucketHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		var req putBucketRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.String(http.StatusBadRequest, "invalid request body")
			return
		}
		if req.Bucket == "" || req.Region == "" || !isValidRoleARN(req.RoleARN) {
			c.String(http.StatusBadRequest, "bucket, region, and a valid role_arn (arn:aws:iam::<account>:role/<name>) are required")
			return
		}

		b, err := deps.Buckets.SetBucket(c.Request.Context(), tenantID, req.Bucket, req.Region, req.RoleARN)
		if err != nil {
			c.String(http.StatusInternalServerError, "set bucket failed")
			return
		}
		c.JSON(http.StatusOK, bucketResponse{
			Bucket:       b,
			TrustPolicy:  trustPolicyJSON(deps.AWSAssumerRoleARN, b.ExternalID),
			BucketPolicy: bucketPolicyJSON(req.RoleARN, req.Bucket),
		})
	}
}

func getBucketHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		b, err := deps.Buckets.GetBucket(c.Request.Context(), tenantID)
		if errors.Is(err, bucket.ErrNotFound) {
			c.String(http.StatusNotFound, "bucket not configured")
			return
		}
		if err != nil {
			c.String(http.StatusInternalServerError, "bucket lookup failed")
			return
		}
		c.JSON(http.StatusOK, bucketResponse{
			Bucket:       b,
			TrustPolicy:  trustPolicyJSON(deps.AWSAssumerRoleARN, b.ExternalID),
			BucketPolicy: bucketPolicyJSON(b.RoleARN, b.Bucket),
		})
	}
}

func deleteBucketHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		err := deps.Buckets.DeleteBucket(c.Request.Context(), tenantID)
		if errors.Is(err, bucket.ErrNotFound) {
			c.String(http.StatusNotFound, "bucket not configured")
			return
		}
		if err != nil {
			c.String(http.StatusInternalServerError, "delete bucket failed")
			return
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// isValidRoleARN checks the coarse shape of an IAM role ARN
// (arn:aws:iam::<account>:role/<name>) — not a full validation, just
// enough to catch an obviously wrong value early.
func isValidRoleARN(arn string) bool {
	return strings.HasPrefix(arn, "arn:aws:iam::") && strings.Contains(arn, ":role/")
}

// trustPolicyJSON is the IAM trust policy the tenant pastes onto their own
// RoleARN, allowing cachegate's AWS identity (assumerRoleARN) to assume it
// — and only when the request carries the sts:ExternalId cachegate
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
// cachegate assume) access to objects in it.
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
