// Package credential is a tenant's own credential for an upstream package
// registry — what kurra attaches to an outbound fetch instead of
// always fetching anonymously, so a tenant can use their own upstream
// account (higher rate limits, access to restricted content). See
// the architecture doc.
//
// Deliberately generalized across ecosystems from the start, unlike
// internal/upstream's OCI-only shape: an outbound credential is useful
// even against an ecosystem's one fixed public upstream (a paid npm
// account, a private PyPI token), not just a tenant-configured host.
package credential

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by Store lookups when no credential is
// configured for the requested scope.
var ErrNotFound = errors.New("credential: not found")

// Credential is one tenant's configured outbound auth for an upstream —
// metadata only, safe to list/return over the admin API. The secret
// itself is never on this type; see Resolved.
type Credential struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id"`
	// Ecosystem is the package ecosystem this credential applies to
	// (e.g. "npm", "docker").
	Ecosystem string `json:"ecosystem"`
	// UpstreamID is empty for ecosystems with one fixed upstream per
	// tenant (one credential per tenant+ecosystem); for docker/helm it
	// identifies the specific upstream mirror this credential belongs
	// to, since a tenant can configure more than one.
	UpstreamID string `json:"upstream_id,omitempty"`
	// Scheme is how Secret gets attached: "bearer" (Authorization: Bearer
	// <secret>), "basic" (HTTP Basic, Username/secret), or "raw"
	// (Authorization: <secret>, unprefixed, Cargo's own convention).
	Scheme    string    `json:"scheme"`
	Username  string    `json:"username,omitempty"` // basic only; not secret
	CreatedAt time.Time `json:"created_at"`
} //@name Credential

// Resolved is a Credential plus its decrypted secret. Returned only by
// GetCredential, for cache.Gateway's internal use when attaching a
// credential to an upstream fetch — never serialize this over the admin
// API. json:"-" is belt-and-suspenders on top of that rule, not a
// substitute for it.
type Resolved struct {
	Credential
	Secret string `json:"-"` // bearer/raw token, or basic password
}

// ListFilter narrows ListCredentials's results. Limit <= 0 means the
// default page size (internal/pagination.DefaultLimit).
type ListFilter struct {
	Cursor string
	Limit  int
}

// CredentialPage is one page of ListCredentials's results.
type CredentialPage struct {
	Records    []Credential
	NextCursor string
	HasMore    bool
}

// Store persists tenant-configured upstream credentials. Secrets are
// encrypted at rest (see Seal/Open) — kurra's first *reversible*
// secret; auth.Token, by contrast, is one-way hashed, since verifying a
// token never needs to recover its plaintext. An outbound credential does:
// kurra has to be able to present it to the upstream again.
type Store interface {
	// SetCredential upserts the credential for (tenantID, ecosystem,
	// upstreamID) — upstreamID empty for the 8 fixed-upstream ecosystems.
	SetCredential(ctx context.Context, tenantID, ecosystem, upstreamID, scheme, username, secret string) (Credential, error)

	// GetCredential resolves the credential, including its decrypted
	// secret, for (tenantID, ecosystem, upstreamID). Returns ErrNotFound
	// if none is configured.
	GetCredential(ctx context.Context, tenantID, ecosystem, upstreamID string) (Resolved, error)

	// ListCredentials returns tenantID's configured credentials, without
	// secrets, keyset-paginated per filter.
	ListCredentials(ctx context.Context, tenantID string, filter ListFilter) (CredentialPage, error)

	// DeleteCredential removes credential id, scoped to tenantID so one
	// tenant's credential can't be deleted by another guessing its ID.
	DeleteCredential(ctx context.Context, tenantID, id string) error
}
