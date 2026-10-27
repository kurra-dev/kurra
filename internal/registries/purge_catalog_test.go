package registries

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

type fakeCatalogForgetter struct{ tenant, prefix string }

func (f *fakeCatalogForgetter) ForgetPrefix(_ context.Context, tenantID, prefix string) (int, error) {
	f.tenant, f.prefix = tenantID, prefix
	return 1, nil
}

// The catalog hook drops the rows under the purged registry's storage prefix.
func TestNewCatalogPurgeHook_ForgetsTheRegistryPrefix(t *testing.T) {
	forgetter := &fakeCatalogForgetter{}
	hook := NewCatalogPurgeHook(ecosystem.NPM, forgetter)
	if hook.Ecosystem() != ecosystem.NPM {
		t.Fatalf("ecosystem = %q", hook.Ecosystem())
	}
	if err := hook.PurgeRegistry(context.Background(), Registry{ID: "r1", TenantID: "t1", Ecosystem: ecosystem.NPM}); err != nil {
		t.Fatal(err)
	}
	if forgetter.tenant != "t1" || forgetter.prefix != StoragePrefix("r1") {
		t.Fatalf("forgot %q %q, want t1 %q", forgetter.tenant, forgetter.prefix, StoragePrefix("r1"))
	}
}
