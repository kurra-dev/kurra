// Package bucket is a tenant's own S3 bucket — cross-account, reached via
// STS AssumeRole + a kurra-generated External ID, so kurra never
// stores a long-lived secret for it and never pays the egress cost of a
// customer's blob traffic. One bucket per tenant, matching "customers own
// THE s3 bucket" — not a collection like internal/upstream. See
// the architecture doc.
package bucket

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// ErrNotFound is returned by Store lookups when tenantID has no bucket
// configured.
var ErrNotFound = errors.New("bucket: not found")

// Bucket is one tenant's configured cross-account S3 bucket. No Endpoint
// field: STS AssumeRole is AWS's own mechanism, tightly coupled to real
// AWS STS semantics — a generic "S3-compatible endpoint override" doesn't
// combine meaningfully with "assume an AWS IAM role", and it's not what
// was asked for (customers own buckets "within their AWS account"). A
// non-AWS cloud's equivalent cross-account mechanism, if ever needed,
// would need its own auth model on its own type, not a bolt-on field
// here.
type Bucket struct {
	TenantID   string    `json:"tenant_id"`
	Bucket     string    `json:"bucket"`
	Region     string    `json:"region"`
	RoleARN    string    `json:"role_arn"`
	ExternalID string    `json:"external_id"` // kurra-generated; never customer-supplied — see GenerateExternalID
	CreatedAt  time.Time `json:"created_at"`
}

// Store persists each tenant's bucket config — one row per tenant.
type Store interface {
	// SetBucket upserts tenantID's bucket. ExternalID is generated fresh
	// only on first creation — an update (bucket/region/role_arn
	// changing) never rotates it, since the tenant's own IAM trust
	// policy is already pinned to it.
	SetBucket(ctx context.Context, tenantID, bucketName, region, roleARN string) (Bucket, error)

	// GetBucket returns ErrNotFound if tenantID has no bucket configured.
	GetBucket(ctx context.Context, tenantID string) (Bucket, error)

	// DeleteBucket returns ErrNotFound if tenantID had no bucket
	// configured.
	DeleteBucket(ctx context.Context, tenantID string) error
}

// GenerateExternalID returns a fresh random External ID. Never
// customer-supplied: AWS's own guidance on the confused-deputy problem an
// External ID exists to solve is that it must be a value only the SaaS
// provider (kurra) and AWS know ahead of time — a customer-chosen
// value could be guessed, reused across a customer's other AWS
// integrations, or set to something predictable, all of which weaken the
// exact protection ExternalID exists to provide.
func GenerateExternalID() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("bucket: generate external id: %w", err)
	}
	return "cg_ext_" + hex.EncodeToString(raw), nil
}
