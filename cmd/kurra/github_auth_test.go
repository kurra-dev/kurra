package main

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// stubTenancy embeds the (nil) tenancy.Store interface and overrides only
// what resolveDefaultTenant calls — any other method panics on use,
// deliberately, so a future resolveDefaultTenant change that starts
// calling something else gets caught here too.
type stubTenancy struct {
	tenancy.Store
	tenantCount int
	countErr    error
	bySlug      map[string]tenancy.Tenant
}

func (s stubTenancy) CountTenants(ctx context.Context) (int, error) {
	return s.tenantCount, s.countErr
}

func (s stubTenancy) GetTenantBySlug(ctx context.Context, slug string) (tenancy.Tenant, error) {
	t, ok := s.bySlug[slug]
	if !ok {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	return t, nil
}

func TestResolveDefaultTenant(t *testing.T) {
	ctx := context.Background()

	t.Run("single seeded tenant auto-resolves", func(t *testing.T) {
		store := stubTenancy{
			tenantCount: 1,
			bySlug:      map[string]tenancy.Tenant{seededTenantSlug: {ID: "t1", Slug: seededTenantSlug}},
		}
		if got := resolveDefaultTenant(ctx, store); got != "t1" {
			t.Fatalf("got %q, want t1", got)
		}
	})

	t.Run("empty database — bootstrap hasn't run yet", func(t *testing.T) {
		store := stubTenancy{tenantCount: 0}
		if got := resolveDefaultTenant(ctx, store); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
	})

	t.Run("more than one tenant — enterprise multi-tenant, ambiguous", func(t *testing.T) {
		store := stubTenancy{
			tenantCount: 2,
			bySlug:      map[string]tenancy.Tenant{seededTenantSlug: {ID: "t1", Slug: seededTenantSlug}},
		}
		if got := resolveDefaultTenant(ctx, store); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
	})

	t.Run("CountTenants errors", func(t *testing.T) {
		store := stubTenancy{countErr: errors.New("boom")}
		if got := resolveDefaultTenant(ctx, store); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
	})

	t.Run("sole tenant isn't the bootstrap-seeded slug", func(t *testing.T) {
		store := stubTenancy{tenantCount: 1, bySlug: map[string]tenancy.Tenant{}}
		if got := resolveDefaultTenant(ctx, store); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
	})
}
