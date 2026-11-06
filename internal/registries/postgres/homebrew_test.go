package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

func TestHomebrew_MirrorOfGHCROnly(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	brew := mirror(tenantID, ecosystem.Homebrew, uniq("brew"))
	brew.UpstreamURL = "https://ghcr.io/"
	r, err := e.store.Create(ctx, brew)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if r.UpstreamURL != "https://ghcr.io" {
		t.Errorf("upstream = %q, want https://ghcr.io", r.UpstreamURL)
	}

	other := mirror(tenantID, ecosystem.Homebrew, uniq("brew"))
	if _, err := e.store.Create(ctx, other); !errors.Is(err, registries.ErrInvalid) {
		t.Errorf("create with another upstream = %v, want ErrInvalid", err)
	}
	hosted := registries.Registry{TenantID: tenantID, Ecosystem: ecosystem.Homebrew, Kind: registries.KindHosted, Slug: uniq("brew"), DisplayName: "b"}
	if _, err := e.store.Create(ctx, hosted); !errors.Is(err, registries.ErrInvalid) {
		t.Errorf("create hosted = %v, want ErrInvalid", err)
	}
	reserved := mirror(tenantID, ecosystem.Homebrew, "api")
	reserved.UpstreamURL = "https://ghcr.io"
	if _, err := e.store.Create(ctx, reserved); !errors.Is(err, registries.ErrInvalidSlug) {
		t.Errorf("create with slug api = %v, want ErrInvalidSlug", err)
	}

	moved := "https://upstream.example.com"
	if _, err := e.store.Update(ctx, tenantID, r.ID, registries.Update{UpstreamURL: &moved}); !errors.Is(err, registries.ErrInvalid) {
		t.Errorf("update to another upstream = %v, want ErrInvalid", err)
	}
	slashed := "https://ghcr.io/"
	got, err := e.store.Update(ctx, tenantID, r.ID, registries.Update{UpstreamURL: &slashed})
	if err != nil {
		t.Fatalf("update to ghcr.io/: %v", err)
	}
	if got.UpstreamURL != "https://ghcr.io" {
		t.Errorf("updated upstream = %q, want https://ghcr.io", got.UpstreamURL)
	}
}
