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
} //@name UpstreamCredential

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
}

// Update changes a credential; nil leaves a field as is. A non-nil Secret
// rotates it.
type Update struct {
	Name        *string
	Description *string
	Scheme      *string
	Username    *string
	Secret      *string
}

// ListFilter narrows List. Limit <= 0 means the default page size.
type ListFilter struct {
	Cursor string
	Limit  int
}

// Page is one page of List results.
type Page struct {
	Records    []Credential
	NextCursor string
	HasMore    bool
}

// ValidScheme reports whether s is a supported scheme.
func ValidScheme(s string) bool {
	return s == SchemeBasic || s == SchemeBearer || s == SchemeRaw
}

// Validate checks the fields shared by create and the merged result of an
// update. The error wraps ErrInvalid and names the offending field first.
func Validate(name, description, scheme, username string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return fmt.Errorf("%w: name is required", ErrInvalid)
	case len(name) > MaxNameLen:
		return fmt.Errorf("%w: name must be at most %d characters", ErrInvalid, MaxNameLen)
	case len(description) > MaxDescriptionLen:
		return fmt.Errorf("%w: description must be at most %d characters", ErrInvalid, MaxDescriptionLen)
	case !ValidScheme(scheme):
		return fmt.Errorf("%w: scheme must be basic, bearer, or raw", ErrInvalid)
	case len(username) > MaxUsernameLen:
		return fmt.Errorf("%w: username must be at most %d characters", ErrInvalid, MaxUsernameLen)
	case scheme == SchemeBasic && username == "":
		return fmt.Errorf("%w: username is required for the basic scheme", ErrInvalid)
	}
	return nil
}

// ValidateSecret checks a secret value.
func ValidateSecret(secret string) error {
	switch {
	case secret == "":
		return fmt.Errorf("%w: secret is required", ErrInvalid)
	case len(secret) > MaxSecretLen:
		return fmt.Errorf("%w: secret must be at most %d characters", ErrInvalid, MaxSecretLen)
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
