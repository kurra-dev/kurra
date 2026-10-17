package stack

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/kurra-dev/kurra/tests/conformance/internal/redact"
)

// conformanceBucket is the storage every tenant of the suite caches into.
var conformanceBucket = bucketRequest{
	Bucket:         "kurra-conformance",
	Region:         "us-east-1",
	AuthMode:       "static",
	Endpoint:       "http://rustfs:9000",
	PublicEndpoint: "https://" + StorageHost,
	ForcePathStyle: true,
	AccessKeyID:    "kurra",
	SecretKey:      "kurra123",
}

// otherBucket is the storage of a second tenant: each tenant needs a bucket of
// its own.
var otherBucket = func() bucketRequest {
	b := conformanceBucket
	b.Bucket = "kurra-conformance-other"
	return b
}()

// OrgID is the organization the suite's tenant belongs to.
func (s *Stack) OrgID(ctx context.Context) (string, error) {
	var me struct {
		Organization struct {
			ID string `json:"id"`
		} `json:"organization"`
	}
	if err := s.api.do(ctx, http.MethodGet, "/api/v1/me", nil, &me); err != nil {
		return "", err
	}
	if me.Organization.ID == "" {
		return "", fmt.Errorf("kurra /me returned no organization")
	}
	return me.Organization.ID, nil
}

// orgOwner is an API client acting as an organization owner, which the
// bootstrap token is not: it holds no organization permission. The owner is a
// user made by the bootstrap token, and their token is stored directly, because
// a user's tokens are otherwise made after signing in.
func (s *Stack) orgOwner(ctx context.Context) (*api, error) {
	s.ownerMu.Lock()
	defer s.ownerMu.Unlock()
	if s.owner != nil {
		return s.owner, nil
	}
	org, err := s.OrgID(ctx)
	if err != nil {
		return nil, err
	}
	var user struct {
		ID string `json:"id"`
	}
	if err := s.api.do(ctx, http.MethodPost, s.tenantPath("/users"),
		map[string]any{"email": "owner@conformance.test", "role": "admin"}, &user); err != nil {
		return nil, fmt.Errorf("create the organization owner: %w", err)
	}
	if err := s.api.do(ctx, http.MethodPost, "/api/v1/organizations/"+org+"/memberships",
		map[string]any{"user_id": user.ID, "role": "owner"}, nil); err != nil {
		return nil, fmt.Errorf("make them the organization's owner: %w", err)
	}
	a, err := s.userAPI(ctx, s.TenantID, user.ID)
	if err != nil {
		return nil, err
	}
	s.owner, s.ownerUser = a, user.ID
	return a, nil
}

// userAPI is an API client acting as user in tenant, with a token stored
// directly.
func (s *Stack) userAPI(ctx context.Context, tenant, user string) (*api, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	plaintext := "kurra_" + hex.EncodeToString(raw)
	redact.Register(plaintext)
	if err := s.sql(ctx, fmt.Sprintf(
		`WITH t AS (
INSERT INTO api_tokens (tenant_id, name, token_hash, role_id, created_by)
SELECT %s, 'conformance-owner', sha256(%s::bytea), r.id, %s FROM roles r WHERE r.name = 'admin' AND r.tenant_id IS NULL
RETURNING id)
INSERT INTO api_token_permissions (token_id, permission_key) SELECT t.id, p.key FROM t, permissions p`,
		sqlString(tenant), sqlString(plaintext), sqlString(user))); err != nil {
		return nil, fmt.Errorf("store the owner's token: %w", err)
	}
	a := newAPI(s.KurraURL, s.CA.Pool())
	a.token = plaintext
	return a, nil
}

// PatchOrgSettings sets keys of the organization's settings (a null value
// removes one) and puts them back when the scope ends. It waits for kurra's
// settings cache to expire, so the next request sees them.
func (s *Stack) PatchOrgSettings(ctx context.Context, set map[string]any) error {
	owner, err := s.orgOwner(ctx)
	if err != nil {
		return err
	}
	org, err := s.OrgID(ctx)
	if err != nil {
		return err
	}
	path := "/api/v1/organizations/" + org + "/settings"
	var cur map[string]any
	if err := owner.do(ctx, http.MethodGet, path, nil, &cur); err != nil {
		return err
	}
	undo := map[string]any{}
	for k := range set {
		if v, ok := cur[k]; ok {
			undo[k] = v
		} else {
			undo[k] = nil
		}
	}
	if err := owner.do(ctx, http.MethodPatch, path, map[string]any{"settings": set}, nil); err != nil {
		return err
	}
	s.OnScopeEnd(func(ctx context.Context) error {
		return owner.do(ctx, http.MethodPatch, path, map[string]any{"settings": undo}, nil)
	})
	return s.waitSettingsCache(ctx)
}

// waitSettingsCache waits for kurra's settings cache to expire.
func (s *Stack) waitSettingsCache(ctx context.Context) error {
	select {
	case <-time.After(settingsCacheTTL + 500*time.Millisecond):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// OtherTenant is a second tenant of the suite's organization, administered
// by the suite's organization owner and caching into the suite's storage. It
// is deleted when the scope ends.
type OtherTenant struct {
	ID  string
	api *api
}

// CreateTenant creates the other tenant.
func (s *Stack) CreateTenant(ctx context.Context, name string) (*OtherTenant, error) {
	owner, err := s.orgOwner(ctx)
	if err != nil {
		return nil, err
	}
	org, err := s.OrgID(ctx)
	if err != nil {
		return nil, err
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := owner.do(ctx, http.MethodPost, "/api/v1/organizations/"+org+"/tenants",
		map[string]any{"name": name, "grant_creator": "admin"}, &out); err != nil {
		return nil, fmt.Errorf("create the tenant: %w", err)
	}
	// Purged, so the next scenario's tenant can use its bucket.
	s.OnScopeEnd(func(ctx context.Context) error {
		base := "/api/v1/organizations/" + org + "/tenants/" + out.ID
		if err := owner.do(ctx, http.MethodDelete, base, nil, nil); err != nil && StatusOf(err) != http.StatusNotFound {
			return err
		}
		err := owner.do(ctx, http.MethodPost, base+"/purge", nil, nil)
		if StatusOf(err) == http.StatusNotFound {
			return nil
		}
		return err
	})
	if err := s.sql(ctx, "UPDATE tenants SET max_upstreams = 0 WHERE id = "+sqlString(out.ID)); err != nil {
		return nil, fmt.Errorf("lift the new tenant's mirror limit: %w", err)
	}
	admin, err := s.userAPI(ctx, out.ID, s.ownerUser)
	if err != nil {
		return nil, err
	}
	if err := s.emptyBucket(ctx, otherBucket.Bucket); err != nil {
		return nil, err
	}
	if err := admin.configureBucket(ctx, out.ID, otherBucket); err != nil {
		return nil, fmt.Errorf("configure the new tenant's bucket: %w", err)
	}
	return &OtherTenant{ID: out.ID, api: admin}, nil
}

// emptyBucket removes everything from a bucket, the ownership marker of its last
// tenant included, so another tenant can claim it.
func (s *Stack) emptyBucket(ctx context.Context, bucket string) error {
	_, err := s.run(ctx, fmt.Sprintf("rmbucket-%d", time.Now().UnixNano()), testcontainers.ContainerRequest{
		Image:      awsCLIImage,
		Entrypoint: []string{"aws"},
		Cmd:        []string{"--endpoint-url", "http://rustfs:9000", "--region", "us-east-1", "s3", "rm", "s3://" + bucket, "--recursive"},
		Env:        map[string]string{"AWS_ACCESS_KEY_ID": "kurra", "AWS_SECRET_ACCESS_KEY": "kurra123"},
		Networks:   []string{s.backendNet},
		WaitingFor: wait.ForExit().WithExitTimeout(60 * time.Second),
	})
	if err != nil {
		return fmt.Errorf("empty the bucket: %w", err)
	}
	return nil
}

// CreateMirror creates a mirror in the other tenant (default upstream: the
// scope's fixture). It goes with the tenant.
func (t *OtherTenant) CreateMirror(ctx context.Context, s *Stack, ecosystem, slug, upstream string, settings map[string]any) (Registry, error) {
	if upstream == "" {
		upstream = s.scope.FixtureURL()
	}
	return t.api.createMirror(ctx, t.ID, ecosystem, slug, upstream, settings)
}

// CreateToken mints a token in the other tenant. It goes with the tenant.
func (t *OtherTenant) CreateToken(ctx context.Context, name string) (Token, error) {
	id, principalID, pt, err := t.api.createToken(ctx, t.ID, name, nil, nil)
	if err != nil {
		return Token{}, err
	}
	redact.Register(pt)
	return Token{ID: id, PrincipalID: principalID, Plaintext: pt}, nil
}
