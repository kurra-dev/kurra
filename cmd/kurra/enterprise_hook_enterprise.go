//go:build enterprise

package main

import (
	"log/slog"

	enterprisedb "github.com/kurra-dev/kurra/enterprise/db"
	"github.com/kurra-dev/kurra/enterprise/licensehook"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/registry"
)

// registerEnterpriseMigrations merges enterprise/db's migration set into
// db.Migrations. Must run before db.Migrate — see that function's doc.
// Paired with a no-op in enterprise_hook_oss.go.
func registerEnterpriseMigrations() {
	db.RegisterMigrations(enterprisedb.Migrations())
}

// registerEnterpriseFeatures wires enterprise-only registry adapters and
// other startup hooks, the same explicit, hand-written way OSS ecosystem
// adapters are registered above. Paired with a no-op in
// enterprise_hook_oss.go. See the architecture doc's "Extending kurra"
// section.
func registerEnterpriseFeatures(reg *registry.Manager) {
	slog.Info("enterprise build active", "licensehook", licensehook.Describe())
}
