// Command devpersonas seeds the persona users the web UI's dev persona
// switcher signs in as (see internal/devlogin): one user per system
// role and per custom tenant role, spread over a second tenant and a
// second organization, so a developer can see the UI as each role.
//
// Unlike cmd/devseed it is safe to run against a database that already
// has data: every row is get-or-created, and re-running re-syncs the
// custom roles' permission bundles and the personas' roles to the
// definitions below. It needs the default tenant cmd/devseed creates.
// Enterprise org-level roles are granted too when the org_memberships
// table exists (see -wait-org-roles).
package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/devlogin"
	"github.com/kurra-dev/kurra/internal/org"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// slugs names the tenants the personas live in. defaultSlug must already
// exist; the other two are created, the second in the default tenant's
// organization and the third in a new organization.
type slugs struct {
	defaultSlug   string
	secondarySlug string
	acmeSlug      string
}

var defaultSlugs = slugs{defaultSlug: "default", secondarySlug: "secondary", acmeSlug: "acme-main"}

const acmeOrgName = "Acme"

type customRole struct {
	name        string
	description string
	permissions []rbac.Permission
}

// customRoles are created in the default tenant.
var customRoles = []customRole{
	{
		name:        "publisher",
		description: "Pulls and publishes packages; no configuration access",
		permissions: []rbac.Permission{
			rbac.PermissionArtifactsRead, rbac.PermissionUpstreamsRead, rbac.PermissionOCIPull,
			rbac.PermissionOCIPush, rbac.PermissionNPMPull, rbac.PermissionNPMPublish,
			rbac.PermissionPyPIPull, rbac.PermissionPyPIPublish,
		},
	},
	{
		name:        "registry-operator",
		description: "Runs registries and upstreams; no user or token management",
		permissions: []rbac.Permission{
			rbac.PermissionArtifactsRead, rbac.PermissionUsageRead, rbac.PermissionUpstreamsRead,
			rbac.PermissionUpstreamsWrite, rbac.PermissionRegistriesAdmin, rbac.PermissionCredentialsRead,
		},
	},
	{
		name:        "no-access",
		description: "Holds no permissions; for blank and forbidden states",
		permissions: nil,
	},
}

type tenantRef int

const (
	tenantDefault tenantRef = iota
	tenantSecondary
	tenantAcme
)

// persona is one membership. A user listed twice (multi) holds a
// different role in each tenant.
type persona struct {
	local  string // email local part; the domain is devlogin.PersonaEmailSuffix
	tenant tenantRef
	role   string
}

var personas = []persona{
	{"admin", tenantDefault, string(tenancy.RoleAdmin)},
	{"security-manager", tenantDefault, string(tenancy.RoleSecurityManager)},
	{"member", tenantDefault, string(tenancy.RoleMember)},
	{"read-only", tenantDefault, string(tenancy.RoleReadOnly)},
	{"auditor", tenantDefault, string(tenancy.RoleAuditor)},
	{"publisher", tenantDefault, "publisher"},
	{"registry-operator", tenantDefault, "registry-operator"},
	{"no-access", tenantDefault, "no-access"},
	{"multi", tenantDefault, string(tenancy.RoleAdmin)},
	{"multi", tenantSecondary, string(tenancy.RoleReadOnly)},
	{"acme-admin", tenantAcme, string(tenancy.RoleAdmin)},
	{"acme-member", tenantAcme, string(tenancy.RoleMember)},
	{"acme-viewer", tenantAcme, string(tenancy.RoleReadOnly)},
	// Minimal tenant access, so what they can do at org level comes from the org role alone.
	{"org-owner", tenantDefault, string(tenancy.RoleReadOnly)},
	{"org-auditor", tenantDefault, string(tenancy.RoleReadOnly)},
	{"org-viewer", tenantDefault, string(tenancy.RoleReadOnly)},
}

// orgGrant is an organization-level role (enterprise). A user with no grant in an organization that has
// any grants has no org-level access, so the personas without one (admin, member, ...) show that state.
// The dev login user gets owner so the fixed dev sign-in keeps working once the first grant exists.
type orgGrant struct {
	email  string
	tenant tenantRef // names the organization: the one this tenant belongs to
	role   tenancy.OrgRole
}

var orgGrants = []orgGrant{
	{devlogin.Username, tenantDefault, tenancy.OrgRoleOwner},
	{"org-owner" + devlogin.PersonaEmailSuffix, tenantDefault, tenancy.OrgRoleOwner},
	{"org-auditor" + devlogin.PersonaEmailSuffix, tenantDefault, tenancy.OrgRoleAuditor},
	{"org-viewer" + devlogin.PersonaEmailSuffix, tenantDefault, tenancy.OrgRoleViewer},
	{"acme-admin" + devlogin.PersonaEmailSuffix, tenantAcme, tenancy.OrgRoleOwner},
	{"acme-viewer" + devlogin.PersonaEmailSuffix, tenantAcme, tenancy.OrgRoleViewer},
}

type stores struct {
	orgs    org.Store
	tenancy tenancy.Store
	rbac    rbac.Store
	// addOrgMember grants an org-level role; nil in a build without enterprise, where the grants are skipped.
	addOrgMember func(ctx context.Context, userID, organizationID string, role tenancy.OrgRole) error
}

func main() {
	waitOrgRoles := flag.Duration("wait-org-roles", 0,
		"how long to wait for the enterprise org_memberships table (the enterprise stack's server creates it at startup) before skipping the org-level roles")
	flag.Parse()

	ctx := context.Background()
	cfg := config.Load()

	// Same key derivation as cmd/kurra and cmd/devseed.
	if cfg.CredentialEncryptionKey != "" {
		key := sha256.Sum256([]byte(cfg.CredentialEncryptionKey))
		credential.SetEncryptionKey(key[:])
	}

	database, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect database: %v", err)
	}
	defer func() { _ = database.Close() }()
	if err := db.Migrate(ctx, database); err != nil {
		log.Fatalf("migrate database: %v", err)
	}

	rbacStore := rbacpg.New(database)
	s := stores{orgs: orgpg.New(database), tenancy: tenancypg.New(database, rbacStore), rbac: rbacStore}
	// Org-level roles live in a table only the enterprise server's migrations create.
	if waitForOrgMemberships(ctx, database, *waitOrgRoles) {
		s.addOrgMember = orgMemberWriter(database)
	}
	if err := seed(ctx, s, defaultSlugs); err != nil {
		log.Fatalf("devpersonas: %v", err)
	}
	slog.Info("devpersonas: personas ready", "count", len(personas), "email_suffix", devlogin.PersonaEmailSuffix)
}

func seed(ctx context.Context, s stores, sl slugs) error {
	base, err := s.tenancy.GetTenantBySlug(ctx, sl.defaultSlug)
	if errors.Is(err, tenancy.ErrNotFound) {
		return fmt.Errorf("tenant %q not found: run cmd/devseed first", sl.defaultSlug)
	}
	if err != nil {
		return err
	}

	secondary, err := ensureTenant(ctx, s.tenancy, base.OrganizationID, "Secondary", sl.secondarySlug)
	if err != nil {
		return err
	}

	acme, err := s.tenancy.GetTenantBySlug(ctx, sl.acmeSlug)
	switch {
	case errors.Is(err, tenancy.ErrNotFound):
		o, err := s.orgs.CreateOrganization(ctx, acmeOrgName)
		if err != nil {
			return fmt.Errorf("create organization %q: %w", acmeOrgName, err)
		}
		if acme, err = s.tenancy.CreateTenant(ctx, o.ID, "Acme main", sl.acmeSlug); err != nil {
			return fmt.Errorf("create tenant %q: %w", sl.acmeSlug, err)
		}
	case err != nil:
		return err
	}

	for _, r := range customRoles {
		if err := ensureCustomRole(ctx, s.rbac, base.ID, r); err != nil {
			return err
		}
	}

	tenants := map[tenantRef]tenancy.Tenant{tenantDefault: base, tenantSecondary: secondary, tenantAcme: acme}
	for _, p := range personas {
		t := tenants[p.tenant]
		email := p.local + devlogin.PersonaEmailSuffix
		user, err := s.tenancy.GetUserByEmail(ctx, t.OrganizationID, email)
		if errors.Is(err, tenancy.ErrNotFound) {
			user, err = s.tenancy.CreateUser(ctx, t.OrganizationID, email)
		}
		if err != nil {
			return fmt.Errorf("user %s: %w", email, err)
		}
		if _, err := s.tenancy.AddMembership(ctx, user.ID, t.ID, tenancy.Role(p.role)); err != nil {
			return fmt.Errorf("membership %s in %s: %w", email, t.Slug, err)
		}
	}
	return seedOrgGrants(ctx, s, tenants)
}

// waitForOrgMemberships reports whether the enterprise org_memberships table exists, polling for up to
// wait (once when it is zero).
func waitForOrgMemberships(ctx context.Context, database *bun.DB, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		var exists bool
		err := database.NewRaw(`SELECT to_regclass('org_memberships') IS NOT NULL`).Scan(ctx, &exists)
		if err == nil && exists {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
}

// orgMemberWriter upserts into the enterprise org_memberships table. The SQL mirrors the enterprise
// store's; going through the table directly keeps this command free of the enterprise build tag.
func orgMemberWriter(database *bun.DB) func(ctx context.Context, userID, organizationID string, role tenancy.OrgRole) error {
	return func(ctx context.Context, userID, organizationID string, role tenancy.OrgRole) error {
		_, err := database.ExecContext(ctx,
			`INSERT INTO org_memberships (user_id, organization_id, role) VALUES (?, ?, ?)
			 ON CONFLICT (user_id, organization_id) DO UPDATE SET role = EXCLUDED.role`,
			userID, organizationID, string(role))
		return err
	}
}

// seedOrgGrants grants the org-level roles, or says why it skips them.
func seedOrgGrants(ctx context.Context, s stores, tenants map[tenantRef]tenancy.Tenant) error {
	if s.addOrgMember == nil {
		slog.Info("devpersonas: org-level roles skipped, no org_memberships table (the enterprise server creates it)")
		return nil
	}
	for _, g := range orgGrants {
		orgID := tenants[g.tenant].OrganizationID
		user, err := s.tenancy.GetUserByEmail(ctx, orgID, g.email)
		if errors.Is(err, tenancy.ErrNotFound) {
			slog.Info("devpersonas: no such user for an org role, skipping", "email", g.email)
			continue
		}
		if err != nil {
			return fmt.Errorf("user %s: %w", g.email, err)
		}
		if err := s.addOrgMember(ctx, user.ID, orgID, g.role); err != nil {
			return fmt.Errorf("org role %s for %s: %w", g.role, g.email, err)
		}
	}
	return nil
}

func ensureTenant(ctx context.Context, ts tenancy.Store, orgID, name, slug string) (tenancy.Tenant, error) {
	t, err := ts.GetTenantBySlug(ctx, slug)
	if errors.Is(err, tenancy.ErrNotFound) {
		t, err = ts.CreateTenant(ctx, orgID, name, slug)
	}
	if err != nil {
		return tenancy.Tenant{}, fmt.Errorf("tenant %q: %w", slug, err)
	}
	return t, nil
}

// ensureCustomRole creates the role, or re-syncs an existing one's
// bundle to the definition.
func ensureCustomRole(ctx context.Context, rs rbac.Store, tenantID string, r customRole) error {
	keys := make([]string, len(r.permissions))
	for i, p := range r.permissions {
		keys[i] = string(p)
	}

	roles, err := rs.ListRoles(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("list roles: %w", err)
	}
	for _, existing := range roles {
		if !existing.IsSystem && existing.Name == r.name {
			if _, err := rs.UpdateRole(ctx, existing.ID, r.name, r.description, keys); err != nil {
				return fmt.Errorf("update role %q: %w", r.name, err)
			}
			return nil
		}
	}
	if _, err := rs.CreateRole(ctx, tenantID, r.name, r.description, keys); err != nil {
		return fmt.Errorf("create role %q: %w", r.name, err)
	}
	return nil
}
