package cache

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

func TestOrgPinsFetchMode(t *testing.T) {
	tests := []struct {
		name string
		org  map[string]any
		eco  string
		want bool
	}{
		{"nil map", nil, "docker", false},
		{"empty map", map[string]any{}, "docker", false},
		{"default mode set", map[string]any{"fetch_mode": "cache_first"}, "docker", true},
		{"default mode set to direct", map[string]any{"fetch_mode": "direct"}, "docker", true},
		{"default key with an invalid value", map[string]any{"fetch_mode": "bogus"}, "docker", true},
		{"override for the ecosystem", map[string]any{"fetch_mode_overrides": map[string]any{"docker": "cache_first"}}, "docker", true},
		{"override for another ecosystem", map[string]any{"fetch_mode_overrides": map[string]any{"npm": "cache_first"}}, "docker", false},
		{"overrides of the wrong type", map[string]any{"fetch_mode_overrides": "docker"}, "docker", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := OrgPinsFetchMode(tt.org, tt.eco); got != tt.want {
				t.Fatalf("OrgPinsFetchMode = %v, want %v", got, tt.want)
			}
		})
	}
}

// orgAwareSettings is a SettingsResolver that also reports the organization's
// own settings.
type orgAwareSettings struct {
	fakeSettingsResolver
	org    map[string]any
	orgErr error
}

func (o orgAwareSettings) OrgSettings(context.Context, string) (map[string]any, error) {
	return o.org, o.orgErr
}

// A mode a registry asks for beats the tenant's, but never an organization's
// pin: direct would stream a layer to the client before its digest is checked.
// The layer here does not match its digest, so direct mode is in force exactly
// when the read fails at the end of the stream, and cache-first mode when
// Deliver itself refuses.
func TestDeliver_RegistryModeYieldsToAnOrganizationPin(t *testing.T) {
	direct := FetchModeDirect
	pinned := map[string]any{"fetch_mode_overrides": map[string]any{"docker": "cache_first"}}
	tests := []struct {
		name       string
		settings   SettingsResolver
		wantServed bool // direct mode is in force
	}{
		{"no resolver", nil, true},
		{"resolver without the organization view", fakeSettingsResolver{}, true},
		{"organization sets nothing", orgAwareSettings{org: map[string]any{}}, true},
		{"organization pins the ecosystem", orgAwareSettings{org: pinned}, false},
		{"organization pins another ecosystem", orgAwareSettings{org: map[string]any{"fetch_mode_overrides": map[string]any{"npm": "cache_first"}}}, true},
		{"organization lookup fails", orgAwareSettings{orgErr: errors.New("down")}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter := &fakeAdapter{name: "docker", body: "layer"}
			reg := registry.NewManager()
			reg.Register(adapter)
			gw := New(reg, storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
			gw.Settings = tt.settings
			art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:aa", ExpectedSHA256: strings.Repeat("0", 64)}

			d, err := gw.Deliver(context.Background(), auth.Principal{TenantID: "t1"}, art, adapter, DeliverOptions{Mode: &direct})
			if !tt.wantServed {
				if err == nil {
					_ = d.Body.Close()
					t.Fatal("a registry's direct mode got a layer past the organization's pin")
				}
				if !errors.Is(err, ErrIntegrity) {
					t.Fatalf("Deliver: %v, want the integrity refusal before any byte", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Deliver: %v", err)
			}
			_, readErr := io.ReadAll(d.Body)
			_ = d.Body.Close()
			if !errors.Is(readErr, ErrIntegrity) {
				t.Fatalf("read error = %v, want the integrity refusal at the end of the stream", readErr)
			}
		})
	}
}
