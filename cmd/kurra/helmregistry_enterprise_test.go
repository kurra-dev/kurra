//go:build enterprise

package main

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
)

// VT-HELM-00: hosted Helm's auth middleware resolves permissions through
// Deps.PermissionResolver; left nil, every push 403s.
func TestHelmVirtualDeps_WiresPermissionResolver(t *testing.T) {
	resolver := api.NewPermissionResolver(rbactest.NewStore(), nil)
	deps := helmVirtualDeps(nil, nil, nil, nil, nil, nil, rateLimitBackends{}, config.Config{}, nil, resolver)
	if deps.PermissionResolver != resolver {
		t.Fatal("hosted Helm deps must carry the PermissionResolver")
	}
}
