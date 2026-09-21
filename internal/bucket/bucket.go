// Package bucket is a tenant's own S3-compatible bucket — either
// cross-account AWS, reached via STS AssumeRole + a kurra-generated
// External ID (so kurra never stores a long-lived secret for it), or a
// self-hosted S3-compatible endpoint (MinIO/RustFS/etc.) with no AWS
// account at all, reached with a static access key kurra stores
// encrypted at rest — see AuthMode. One bucket per tenant, matching
// "customers own THE s3 bucket" — not a collection like internal/upstream.
// See the architecture doc.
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

// AuthMode is how kurra authenticates to a tenant's bucket.
type AuthMode string

const (
	// AuthModeAssumeRole reaches a real AWS bucket via STS AssumeRole +
	// ExternalID — no long-lived secret stored, but requires the
	// deployment to have its own AWS assumer-role identity configured
	// (KURRA_AWS_ASSUMER_ROLE_ARN) and the tenant to have a real AWS
	// account. RoleARN/ExternalID apply; Endpoint/AccessKeyID/
	// SecretAccessKey don't.
	AuthModeAssumeRole AuthMode = "assume_role"
	// AuthModeStatic reaches any S3-compatible endpoint (a self-hosted
	// MinIO/RustFS, or real AWS) with a long-lived static access key —
	// the only option for an operator with no AWS account to assume a
	// role from. Endpoint/ForcePathStyle/AccessKeyID/SecretAccessKey
	// apply; RoleARN/ExternalID don't. The secret is kurra's first
	// reversible bucket credential — encrypted at rest the same way
	// internal/credential's outbound upstream credentials are (see
	// postgres.Store).
	AuthModeStatic AuthMode = "static"
)

// Bucket is one tenant's configured S3-compatible bucket — metadata only,
// safe to return over the admin API as-is. See ResolvedBucket for the
// version internal/bucket's own resolver/client-cache/tester use, which
// carries the decrypted secret.
type Bucket struct {
	TenantID string `json:"tenant_id"`
	// Name is the bucket's own name — called Name, not Bucket, purely so
	// ResolvedBucket can embed this type without its own field name
	// colliding with the embedded type's name (Go's promoted-field rules
	// would otherwise make `resolved.Bucket` ambiguous between "the
	// embedded Bucket struct" and "its Bucket field"). Still serializes
	// as "bucket" over the wire — see the json tag.
	Name     string   `json:"bucket"`
	Region   string   `json:"region"`
	AuthMode AuthMode `json:"auth_mode"`

	// Endpoint/ForcePathStyle apply to both auth modes (a self-hosted
	// endpoint doesn't strictly require static credentials — an operator
	// running their own STS-compatible IAM could still assume a role
	// against it), though AuthModeAssumeRole against real AWS leaves
	// Endpoint empty.
	Endpoint       string `json:"endpoint,omitempty"`
	ForcePathStyle bool   `json:"force_path_style,omitempty"`

	// RoleARN/ExternalID apply only to AuthModeAssumeRole. ExternalID is
	// kurra-generated; never customer-supplied — see GenerateExternalID.
	RoleARN    string `json:"role_arn,omitempty"`
	ExternalID string `json:"external_id,omitempty"`

	// AccessKeyID applies only to AuthModeStatic — not secret (an access
	// key id is an identifier, not a credential), safe to return over the
	// admin API. Its paired secret never is; see ResolvedBucket.
	AccessKeyID string `json:"access_key_id,omitempty"`

	CreatedAt time.Time `json:"created_at"`
}

// ResolvedBucket is a Bucket plus its decrypted static-auth secret (empty
// for AuthModeAssumeRole). Returned only by Store.ResolveBucket, for
// internal/bucket's own ClientCache/Tester — never serialize this over
// the admin API. json:"-" is belt-and-suspenders on top of that rule, not
// a substitute for it — same posture as credential.Resolved.
type ResolvedBucket struct {
	Bucket
	SecretAccessKey string `json:"-"`
}

// SetBucketParams is Store.SetBucket's upsert input — a struct rather
// than a long positional-argument list, since AuthMode branches which of
// the rest actually apply.
type SetBucketParams struct {
	Bucket         string
	Region         string
	AuthMode       AuthMode
	Endpoint       string
	ForcePathStyle bool
	// RoleARN — AuthModeAssumeRole only.
	RoleARN string
	// AccessKeyID/SecretAccessKey — AuthModeStatic only. SecretAccessKey
	// is encrypted at rest by the postgres implementation before it ever
	// reaches disk.
	AccessKeyID     string
	SecretAccessKey string
}

// Store persists each tenant's bucket config — one row per tenant.
type Store interface {
	// SetBucket upserts tenantID's bucket. ExternalID (AuthModeAssumeRole
	// only) is generated fresh only on first creation — an update never
	// rotates it, since the tenant's own IAM trust policy is already
	// pinned to it.
	SetBucket(ctx context.Context, tenantID string, params SetBucketParams) (Bucket, error)

	// GetBucket returns tenantID's bucket metadata (no secret). Returns
	// ErrNotFound if tenantID has no bucket configured.
	GetBucket(ctx context.Context, tenantID string) (Bucket, error)

	// ResolveBucket is GetBucket plus the decrypted AuthModeStatic secret
	// — for internal/bucket's own ClientCache/Tester, which need it to
	// actually build an S3 client. Never call this to serve an admin-API
	// response.
	ResolveBucket(ctx context.Context, tenantID string) (ResolvedBucket, error)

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
