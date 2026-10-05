//go:build !enterprise

package main

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Org-level roles are enterprise-only; see orgroles_enterprise.go.

func registerEnterpriseMigrations() {}

func orgMemberWriter(*bun.DB) func(ctx context.Context, userID, organizationID string, role tenancy.OrgRole) error {
	return nil
}
