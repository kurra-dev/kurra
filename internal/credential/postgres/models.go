package postgres

import (
	"time"

	"github.com/uptrace/bun"

	"github.com/therealgambo/cachegate/internal/credential"
)

type dbCredential struct {
	bun.BaseModel `bun:"table:upstream_credentials,alias:c"`

	ID               string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID         string    `bun:"tenant_id,notnull"`
	Ecosystem        string    `bun:"ecosystem,notnull"`
	UpstreamID       *string   `bun:"upstream_id"`
	Scheme           string    `bun:"scheme,notnull"`
	Username         string    `bun:"username,notnull"`
	SecretCiphertext []byte    `bun:"secret_ciphertext,notnull"`
	CreatedAt        time.Time `bun:"created_at,notnull,default:now()"`
}

func (c dbCredential) toDomain() credential.Credential {
	return credential.Credential{
		ID:         c.ID,
		TenantID:   c.TenantID,
		Ecosystem:  c.Ecosystem,
		UpstreamID: strVal(c.UpstreamID),
		Scheme:     c.Scheme,
		Username:   c.Username,
		CreatedAt:  c.CreatedAt,
	}
}

func (c dbCredential) toResolved() (credential.Resolved, error) {
	secret, err := credential.Open(c.SecretCiphertext)
	if err != nil {
		return credential.Resolved{}, err
	}
	return credential.Resolved{Credential: c.toDomain(), Secret: secret}, nil
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func strVal(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
