package tenancy

import (
	"testing"
	"time"
)

func TestSetSettingsCacheTTL(t *testing.T) {
	t.Cleanup(func() { SetSettingsCacheTTL(0) })

	if got := currentSettingsCacheTTL(); got != DefaultSettingsCacheTTL {
		t.Fatalf("default TTL = %s, want %s", got, DefaultSettingsCacheTTL)
	}
	SetSettingsCacheTTL(2 * time.Second)
	if got := currentSettingsCacheTTL(); got != 2*time.Second {
		t.Fatalf("TTL = %s, want 2s", got)
	}
	SetSettingsCacheTTL(-time.Second)
	if got := currentSettingsCacheTTL(); got != DefaultSettingsCacheTTL {
		t.Fatalf("non-positive TTL = %s, want the default", got)
	}
}
