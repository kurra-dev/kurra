// Package upstreamcred is a tenant's named, encrypted upstream credential:
// one object that many mirror registries can reference, instead of a
// credential per ecosystem. Secrets are sealed with internal/credential's
// key and never leave the store except through Resolve, which the gateway
// path uses when attaching the credential to an upstream fetch.
package upstreamcred

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Schemes mirror internal/credential: how the secret is attached to a
// request.
const (
	SchemeBasic  = "basic"  // HTTP Basic, username + secret
	SchemeBearer = "bearer" // Authorization: Bearer <secret>
	SchemeRaw    = "raw"    // Authorization: <secret>, unprefixed
)

// Field length limits.
const (
	MaxNameLen        = 100
	MaxDescriptionLen = 500
	MaxUsernameLen    = 255
	MaxSecretLen      = 8192
)

var (
	// ErrNotFound is returned when no live credential matches in the tenant.
	ErrNotFound = errors.New("upstreamcred: not found")
	// ErrNameTaken is returned when the tenant already has a live
	// credential with that name.
	ErrNameTaken = errors.New("upstreamcred: name already in use")
	// ErrInvalid is returned for input that breaks a validation rule.
	ErrInvalid = errors.New("upstreamcred: invalid credential")
)

// InUseError is returned by Delete while registries still reference the
// credential. It carries registry ids only, never secrets.
type InUseError struct {
	RegistryIDs []string
}

func (e *InUseError) Error() string {
	return fmt.Sprintf("upstreamcred: referenced by %d registries", len(e.RegistryIDs))
}

// Credential is the metadata of a credential, safe to return over the API.
// The secret is never on this type; see Resolved.
type Credential struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"tenant_id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Scheme      string    `json:"scheme"`
	Username    string    `json:"username,omitempty"` // basic only; not secret
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`

	// AllowedUpstreams are the upstream URL prefixes the credential may be
	// sent to: a registry's upstream_url must equal one or lie below it.
	// Never nil in a response.
	AllowedUpstreams []string `json:"allowed_upstreams"`

	// UpstreamRateLimit caps the calls made with the credential, from every
	// mirror that uses it; absent is no cap of its own.
	UpstreamRateLimit *RateLimit `json:"upstream_rate_limit,omitempty"`

	// SecretRotatedAt is when the secret was last set: creation, or the
	// last update that carried a secret. A rename or any other edit leaves
	// it alone. Credentials that predate the column carry their created_at.
	SecretRotatedAt time.Time `json:"secret_rotated_at"`
	// LastUsedAt is when a real upstream fetch last applied the credential,
	// to within a minute. Absent until the first use. Never set by Verify.
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	// Registries lists every registry referencing the credential, in any
	// state (removed and purged ones still block deletion). Never nil in a
	// response.
	Registries []RegistryRef `json:"registries"`
	// UsedByCount is how many of Registries are active.
	UsedByCount int `json:"used_by_count"`
} //@name UpstreamCredential

// RegistryRef is the compact reference to a registry that uses a credential:
// its id and lifecycle state (active, removed or purged) and nothing else.
type RegistryRef struct {
	ID    string `json:"id"`
	State string `json:"state"`
} //@name UpstreamCredentialRegistryRef

// StateActive is the registry state counted by Credential.UsedByCount.
const StateActive = "active"

// CountUsed returns the number of refs whose registry is still active.
func CountUsed(refs []RegistryRef) int {
	n := 0
	for _, r := range refs {
		if r.State == StateActive {
			n++
		}
	}
	return n
}

// Resolved is a Credential plus its decrypted secret, for the gateway path
// only. Never serialize it.
type Resolved struct {
	Credential
	Secret string `json:"-"`
}

// New is the input to Create.
type New struct {
	Name        string
	Description string
	Scheme      string
	Username    string
	Secret      string
	// AllowedUpstreams is required: 1..MaxAllowedUpstreams URL prefixes.
	AllowedUpstreams []string
	// UpstreamRateLimit is optional; nil is no cap.
	UpstreamRateLimit *RateLimit
}

// Update changes a credential; nil leaves a field as is. A non-nil Secret
// rotates it. A non-nil AllowedUpstreams that adds or widens a destination
// must come with a Secret, so a principal that never held the secret cannot
// aim it at a new host; one that only narrows needs none.
type Update struct {
	Name             *string
	Description      *string
	Scheme           *string
	Username         *string
	Secret           *string
	AllowedUpstreams *[]string
	// UpstreamRateLimit replaces the cap; a zero RateLimit removes it.
	UpstreamRateLimit *RateLimit
}

// AllCap bounds a List with All set: the unpaged compatibility mode returns
// at most this many credentials.
const AllCap = 1000

// ListFilter narrows List. Limit <= 0 means the default page size. Records
// are ordered by (name, id); the cursor keys on the same pair.
type ListFilter struct {
	Cursor string
	Limit  int
	// All returns up to AllCap credentials in one go, ignoring Limit: what a
	// caller that sent neither limit nor cursor gets.
	All bool
	// Q is a case-insensitive substring of the name or description; it is
	// matched literally (LIKE metacharacters carry no meaning).
	Q string
	// Schemes keeps only these schemes; empty keeps all.
	Schemes []string
}

// Page is one page of List results.
type Page struct {
	Records    []Credential
	NextCursor string
	HasMore    bool
	// Total counts every credential matching the filters, ignoring the
	// cursor and the page size.
	Total int
}

// ValidScheme reports whether s is a supported scheme.
func ValidScheme(s string) bool {
	return s == SchemeBasic || s == SchemeBearer || s == SchemeRaw
}

// InvalidError is the error Validate returns: it names the field at fault
// and matches ErrInvalid.
type InvalidError struct {
	Field   string
	Message string
}

func (e *InvalidError) Error() string {
	return fmt.Sprintf("%s: %s %s", ErrInvalid.Error(), e.Field, e.Message)
}

func (e *InvalidError) Unwrap() error { return ErrInvalid }

func invalid(field, message string) error { return &InvalidError{Field: field, Message: message} }

// Validate checks the fields shared by create and the merged result of an
// update.
func Validate(name, description, scheme, username string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return invalid("name", "is required")
	case len(name) > MaxNameLen:
		return invalid("name", fmt.Sprintf("must be at most %d characters", MaxNameLen))
	case len(description) > MaxDescriptionLen:
		return invalid("description", fmt.Sprintf("must be at most %d characters", MaxDescriptionLen))
	case !ValidScheme(scheme):
		return invalid("scheme", "must be basic, bearer, or raw")
	case len(username) > MaxUsernameLen:
		return invalid("username", fmt.Sprintf("must be at most %d characters", MaxUsernameLen))
	case scheme == SchemeBasic && username == "":
		return invalid("username", "is required for the basic scheme")
	}
	return nil
}

// ValidateSecret checks a secret value.
func ValidateSecret(secret string) error {
	switch {
	case secret == "":
		return invalid("secret", "is required")
	case len(secret) > MaxSecretLen:
		return invalid("secret", fmt.Sprintf("must be at most %d characters", MaxSecretLen))
	}
	return nil
}

// Store persists upstream credentials. Every method takes the tenant id and
// treats another tenant's credential as absent.
type Store interface {
	Create(ctx context.Context, tenantID string, in New) (Credential, error)
	Get(ctx context.Context, tenantID, id string) (Credential, error)
	List(ctx context.Context, tenantID string, filter ListFilter) (Page, error)
	Update(ctx context.Context, tenantID, id string, u Update) (Credential, error)

	// Delete soft-deletes the credential and discards its secret. It
	// returns *InUseError while any registry references it.
	Delete(ctx context.Context, tenantID, id string) error

	// Resolve returns the credential with its decrypted secret, for the
	// gateway path when attaching it to an upstream fetch.
	Resolve(ctx context.Context, tenantID, id string) (Resolved, error)
}

// UsageRecorder is optionally implemented by a Store: the gateway calls it
// when a real upstream fetch applies a credential. It never blocks on the
// database and never fails; the write is debounced in memory (one per
// credential per minute per instance) and best effort.
type UsageRecorder interface {
	MarkUsed(tenantID, id string)
}
