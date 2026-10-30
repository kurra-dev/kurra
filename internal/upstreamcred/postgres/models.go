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
	RateLimit        *float64   `bun:"upstream_rate_limit"`
	RateBurst        *int       `bun:"upstream_rate_burst"`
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

		AllowedUpstreams:  allowed,
		UpstreamRateLimit: rateLimitOf(c.RateLimit, c.RateBurst),
		SecretRotatedAt:   c.SecretRotatedAt,
		LastUsedAt:        c.LastUsedAt,
		Registries:        []upstreamcred.RegistryRef{},
	}
}

func rateLimitOf(rate *float64, burst *int) *upstreamcred.RateLimit {
	if rate == nil || burst == nil {
		return nil
	}
	return &upstreamcred.RateLimit{RequestsPerSecond: *rate, Burst: *burst}
}

// rateLimitColumns is l as the row's two columns: both nil for no limit (nil,
// or a zero RateLimit).
func rateLimitColumns(l *upstreamcred.RateLimit) (*float64, *int) {
	if l == nil || l.RequestsPerSecond == 0 {
		return nil, nil
	}
	rate, burst := l.RequestsPerSecond, l.Burst
	return &rate, &burst
}

func (c dbCredential) toResolved() (upstreamcred.Resolved, error) {
	secret, err := credential.Open(c.SecretCiphertext)
	if err != nil {
		return upstreamcred.Resolved{}, err
	}
	return upstreamcred.Resolved{Credential: c.toDomain(), Secret: secret}, nil
}

// metaColumns is every column except the secret: list and get never load it.
var metaColumns = []string{"id", "tenant_id", "name", "description", "scheme", "username", "created_at", "updated_at", "secret_rotated_at", "last_used_at", "allowed_upstreams", "upstream_rate_limit", "upstream_rate_burst"}
