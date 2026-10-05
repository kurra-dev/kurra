//go:build enterprise

package main

import (
	"context"

	"github.com/uptrace/bun"

	enterprisedb "github.com/kurra-dev/kurra/enterprise/db"
	orgrbacpg "github.com/kurra-dev/kurra/enterprise/orgrbac/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// registerEnterpriseMigrations adds the org_memberships table's migration, as cmd/kurra does, so this
// works against a database the enterprise server hasn't started on yet.
func registerEnterpriseMigrations() {
	db.RegisterMigrations(enterprisedb.Migrations())
}

func orgMemberWriter(database *bun.DB) func(ctx context.Context, userID, organizationID string, role tenancy.OrgRole) error {
	store := orgrbacpg.New(database)
	return func(ctx context.Context, userID, organizationID string, role tenancy.OrgRole) error {
		_, err := store.AddMembership(ctx, userID, organizationID, role)
		return err
	}
}
