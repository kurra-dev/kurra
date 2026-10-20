package postgres

import (
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

type dbCredential struct {
	bun.BaseModel `bun:"table:registry_credentials,alias:c"`

	ID               string     `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID         string     `bun:"tenant_id,notnull"`
	Name             string     `bun:"name,notnull"`
	Description      string     `bun:"description,notnull"`
	Scheme           string     `bun:"scheme,notnull"`
	Username         string     `bun:"username,notnull"`
	SecretCiphertext []byte     `bun:"secret_ciphertext,notnull"`
	CreatedAt        time.Time  `bun:"created_at,notnull,default:now()"`
	UpdatedAt        time.Time  `bun:"updated_at,notnull,default:now()"`
	DeletedAt        *time.Time `bun:"deleted_at"`
	SecretRotatedAt  time.Time  `bun:"secret_rotated_at,notnull,default:now()"`
	LastUsedAt       *time.Time `bun:"last_used_at"`
	AllowedUpstreams []string   `bun:"allowed_upstreams,array,notnull"`
}

func (c dbCredential) toDomain() upstreamcred.Credential {
	allowed := c.AllowedUpstreams
	if allowed == nil {
		allowed = []string{}
	}
	return upstreamcred.Credential{
		ID:          c.ID,
		TenantID:    c.TenantID,
		Name:        c.Name,
		Description: c.Description,
		Scheme:      c.Scheme,
		Username:    c.Username,
		CreatedAt:   c.CreatedAt,
		UpdatedAt:   c.UpdatedAt,

		AllowedUpstreams: allowed,
		SecretRotatedAt:  c.SecretRotatedAt,
		LastUsedAt:       c.LastUsedAt,
		Registries:       []upstreamcred.RegistryRef{},
	}
}

func (c dbCredential) toResolved() (upstreamcred.Resolved, error) {
	secret, err := credential.Open(c.SecretCiphertext)
	if err != nil {
		return upstreamcred.Resolved{}, err
	}
	return upstreamcred.Resolved{Credential: c.toDomain(), Secret: secret}, nil
}

// metaColumns is every column except the secret: list and get never load it.
var metaColumns = []string{"id", "tenant_id", "name", "description", "scheme", "username", "created_at", "updated_at", "secret_rotated_at", "last_used_at", "allowed_upstreams"}
