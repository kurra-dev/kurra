// Package mintpaths holds a guardrail test that lists every call that
// creates authority, so a new one cannot land without a deliberate review.
// It lives in its own package so it builds and runs independently of the
// packages it scans.
package mintpaths

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// mintCalls are the calls that create authority: a token, a membership, a
// role assignment, an invite or its acceptance, or a rule that mints
// tokens later (a trust policy). Matched by name on any call, qualified or
// not, so a new store implementation or wrapper cannot hide one.
var mintCalls = map[string]bool{
	// auth.TokenStore, auth.TokenExpirer, auth.ScopedTokenCreator.
	"CreateToken":           true,
	"CreateTokenWithExpiry": true,
	"CreateScopedToken":     true,
	// auth.ServicePrincipalStore: a principal's ceiling role, and its tokens.
	"CreateServicePrincipal":      true,
	"UpdateServicePrincipal":      true,
	"CreateServicePrincipalToken": true,
	// Token issuing helpers that wrap the store calls above.
	"issueUserTokenWithLifetime": true,
	"MintServicePrincipalToken":  true,
	// tenancy.Store and tenancy.MemberStore.
	"AddMembership":           true,
	"AddMember":               true,
	"AddMemberWithinLimit":    true,
	"ChangeMemberRole":        true,
	"CreateInvite":            true,
	"CreateInviteWithinLimit": true,
	// Organization roles (orgaccess.Store), and creating an organization
	// with its owner (tenancy.OrganizationProvisioner).
	"GrantOrgRole":          true,
	"GrantFirstOwner":       true,
	"ProvisionOrganization": true,
	// Accepting an invite turns it into a membership.
	"AcceptInvite":        true,
	"AcceptInviteForUser": true,
	// Rules that define or widen what a role or workload may do.
	"CreateRole":        true,
	"UpdateRole":        true,
	"CreateTrustPolicy": true,
}

// mintAllowlist maps "path/file.go:Func" (Type.Method for methods) to the
// guard that applies to the authority minted there. A guard that is not yet
// adequate starts with "TODO:" and says what is missing. Every entry must
// match a real call site, and every call site must have an entry.
var mintAllowlist = map[string]string{
	// Admin API: tokens.
	"internal/api/me_self_service.go:createMyTokenHandler":      "RequireAdminPermission(tokens:self), refuseUnattributedTokens, refuseTokenMinting (tokens:self; tokens:write for a bearer caller), tokenScopeFromRequest (grantablePermissions)",                                                                                               // rbac:literal guard prose
	"internal/api/terraform_oauth.go:terraformTokenHandler":     "approval (terraformAuthorize) refuses unattributed principals and applies refuseTokenMinting (tokens:self; tokens:write for a bearer caller) and grantablePermissions; the exchange refuses an unattributed code, caps the lifetime to the tenant ceiling and audits the mint", // rbac:literal guard prose
	"internal/api/token_lifetime.go:issueUserTokenWithLifetime": "mint primitive: callers apply the guards; lifetime ceiling in resolveTokenLifetime",

	// Admin API: service principals.
	"internal/api/service_principals.go:createServicePrincipalHandler":      "RequireAdminPermission(service_principals:write), resolveCeilingRole (publisher, reader or a registry-only custom role; refuseEscalation on the role's registry permissions); audited",                                                                                                                                                                                                                                  // rbac:literal guard prose
	"internal/api/service_principals.go:updateServicePrincipalHandler":      "RequireAdminPermission(service_principals:write), resolveCeilingRole on a new role (same rules as create); existing tokens are bounded by the live role at each request; audited",                                                                                                                                                                                                                                       // rbac:literal guard prose
	"internal/api/service_principals.go:createServicePrincipalTokenHandler": "requireServicePrincipalMint (service_principals:write), live and enabled principal, ServicePrincipalScope (registry permissions only, tokenScopeFromRequest with grantablePermissions and the caller's registries, explicit registry scope, every permission within the principal's live role), lifetime ceiling in resolveTokenLifetime, minted through MintServicePrincipalToken; every refusal and the mint audited", // rbac:literal guard prose
	"internal/api/service_principal_mint.go:MintServicePrincipalToken":      "mint primitive for principal-owned tokens: live and enabled principal, non-empty subset of registry permissions all within the principal's live role, a selected scope needs a registry; the store re-checks the principal under a share lock; callers judge the requester",

	// Admin API: members, roles, invites.
	"internal/api/admin.go:createTenantUserHandler":           "RequireAdminPermission(users:write); MemberStore path uses refuseEscalation; the plain-store fallback only grants the reader baseline role", // rbac:literal guard prose
	"internal/api/admin.go:putTenantUserRoleHandler":          "TODO: MemberStore path (putTenantUserRoleWithMembers) uses refuseEscalation, but the plain-store fallback (memberStoreOf nil) assigns the role with no refuseEscalation and no last-admin check",
	"internal/api/invites.go:createInviteHandler":             "TODO: MemberStore path (createInviteWithMembers) uses refuseEscalation, but the plain-store fallback (memberStoreOf nil) creates the invite with no refuseEscalation on the role",
	"internal/api/members.go:createInviteWithMembers":         "refuseEscalation on the invited role, seat limit via CreateInviteWithinLimit",
	"internal/api/members.go:createTenantUserWithMembers":     "refuseEscalation on the granted role, seat limit via AddMember",
	"internal/api/members.go:grantOrgTenantMemberWithMembers": "refuseEscalation on the granted and the current role, last-admin guard in ChangeMemberRole",
	"internal/api/members.go:putTenantUserRoleWithMembers":    "refuseEscalation on the new and the current role, last-admin guard and token revocation in ChangeMemberRole",
	"internal/api/tenants.go:grantTenantAccess":               "TODO: callers hold RequireOrgPermission(org_tenants:write, owner only); a grant_creator role is checked with refuseEscalation before anything is written and the MemberStore path uses refuseEscalation, but the plain-store fallback (memberStoreOf nil) grants a member's role with no refuseEscalation", // rbac:literal guard prose

	// Organization roles.
	"internal/api/org_memberships.go:createOrgMembershipHandler": "RequireOrgPermission(org_memberships:write, owner only), auditor/viewer need the advanced RBAC entitlement, user must belong to the organization, last-owner guard in GrantOrgRole; the bootstrap token may only add the first owner (GrantFirstOwner, refused once any owner exists); audited", // rbac:literal guard prose

	// Invite acceptance and GitHub sign-in.
	"internal/api/github_onboarding.go:githubAcceptInviteHandler":  "invite must be live and match the verified GitHub login; the role was fixed when the invite was created (see Handler.joinTenant for the acceptance-time gap)",
	"internal/api/me_invites.go:acceptMyInviteHandler":             "invite must be live and addressed to the signed-in user's linked GitHub login; the role was fixed when the invite was created (see Handler.joinTenant for the acceptance-time gap)",
	"internal/githubauth/githubauth.go:Handler.joinTenant":         "TODO: the role comes from Config.DefaultRole or the invite and is not re-checked at join time (inviter may have lost the permissions since); the seat limit is skipped for invites",
	"internal/githubauth/onboarding.go:Handler.CompleteOnboarding": "TODO: makes the signing-up user admin of a tenant and owner of an organization both created in the same transaction (ProvisionOrganization); the only gate is the AllowSignup config, with no check on how many organizations one identity may create",
	"internal/tenancy/members.go:AddMemberWithinLimit":             "seat limit (EffectiveMaxMembers); callers choose the role and must guard it",

	// Decorators: pass-through, no policy of their own.
	"internal/auth/instrumented.go:instrumentedTokenStore.CreateScopedToken":     "decorator: forwards to the wrapped store",
	"internal/auth/instrumented.go:instrumentedTokenStore.CreateToken":           "decorator: forwards to the wrapped store",
	"internal/auth/instrumented.go:instrumentedTokenStore.CreateTokenWithExpiry": "decorator: forwards to the wrapped store",
	"internal/rbac/instrumented.go:instrumentedStore.CreateRole":                 "decorator: forwards to the wrapped store",
	"internal/rbac/instrumented.go:instrumentedStore.UpdateRole":                 "decorator: forwards to the wrapped store",

	// Operator tooling, run with database access.
	"internal/app/run.go:bootstrap":   "bootstrap: first start only (no tenants yet), admin token expires after the bootstrap TTL; the organization starts with no owner",
	"cmd/bootstrapreset/main.go:main": "bootstrap: operator CLI with database access; refuses when a real admin exists unless --force, revokes the old bootstrap token",
	"cmd/devseed/main.go:main":        "bootstrap: local development seeding, never part of the server; the dev login user owns the seeded organization",

	// Dev tooling: a separate binary, never linked into kurra, run by hand or
	// by the dev compose against a throwaway database.
	"cmd/devpersonas/main.go:seed":             "dev-only command (not part of the kurra binary): grants fixed persona users fixed roles in the local dev stack's seeded tenants",
	"cmd/devpersonas/main.go:ensureCustomRole": "dev-only command (not part of the kurra binary): creates the fixed persona roles and re-syncs their permission bundles in the local dev stack",

	// Enterprise.
	"enterprise/internal/customroles/routes.go:createRoleHandler":                     "RequireAdminPermission, licence check, escalatedKeys (no permission the caller lacks)",
	"enterprise/internal/customroles/routes.go:updateRoleHandler":                     "licence check, escalatedKeys on the permissions being added",
	"enterprise/internal/sso/handler.go:Handler.provision":                            "TODO: provisions with the connection's DefaultRole without checking it against the permissions of the admin who configured the connection; seat limit applies",
	"enterprise/internal/sso/handler.go:Handler.reconcileMemberships":                 "TODO: grants come from the connection's rules and default mapping, each checked with refuseEscalation against the configuring admin when written (routes.go), but not again at login, so an admin who has since lost those permissions leaves their rules in force; seat limit applies (AddMemberWithinLimit)",
	"enterprise/internal/sso/handler.go:Handler.changeRole":                           "TODO: moves a member to the role a rule now grants, with the same write-time-only escalation check as reconcileMemberships; only a membership SSO granted and the member's role still matches the record is touched",
	"enterprise/internal/workloadidentity/routes.go:Handler.createTrustPolicyHandler": "RequireAdminPermission, licence check, RequireOrgPermission(workload_identity:write, owner only), tenant must be the caller's own, service_principals:write there, live principal of that tenant, api.ServicePrincipalScope (registry permissions held by the caller and within the principal's role, registries of the tenant the caller may use); every refusal audited", // rbac:literal guard prose
	"enterprise/internal/workloadidentity/routes.go:Handler.exchangeHandler":          "licence check, verified provider token, most-specific live policy (deleted principals never match); mints through api.MintServicePrincipalToken a token owned by the policy's service principal holding exactly the policy's subset and registry scope, bounded by the principal's live role, refused when disabled, deleted or narrowed; lifetime is the organization's workload-identity TTL; refusals and the mint audited naming the principal",
}

const todoPrefix = "TODO:"

// mintScanDirs are the repo-relative trees scanned for call sites.
// enterprise/ is a submodule and is empty on a plain clone.
var mintScanDirs = []string{"internal", "cmd", "enterprise"}

// mintSite is one call to a mint method, keyed by file and enclosing func.
type mintSite struct {
	key   string
	calls map[string]bool
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the test file")
	}
	// internal/mintpaths/<file> -> repo root.
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

// enclosingName names the function declaration d: Func, or Type.Method.
func enclosingName(d *ast.FuncDecl) string {
	if d.Recv == nil || len(d.Recv.List) == 0 {
		return d.Name.Name
	}
	typ := d.Recv.List[0].Type
	for {
		switch x := typ.(type) {
		case *ast.StarExpr:
			typ = x.X
			continue
		case *ast.IndexExpr:
			typ = x.X
			continue
		case *ast.IndexListExpr:
			typ = x.X
			continue
		case *ast.Ident:
			return x.Name + "." + d.Name.Name
		}
		return "?." + d.Name.Name
	}
}

// calleeName is the called function's name for f(...) and x.f(...).
func calleeName(call *ast.CallExpr) string {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return fn.Name
	case *ast.SelectorExpr:
		return fn.Sel.Name
	}
	return ""
}

// scanMintSites parses the non-test Go files under the scan dirs and returns
// the mint call sites by key, plus the number of Go files seen per top-level dir.
func scanMintSites(t *testing.T, root string) (map[string]*mintSite, map[string]int) {
	t.Helper()
	sites := map[string]*mintSite{}
	files := map[string]int{}
	fset := token.NewFileSet()

	record := func(path, fn, call string) {
		key := path + ":" + fn
		s := sites[key]
		if s == nil {
			s = &mintSite{key: key, calls: map[string]bool{}}
			sites[key] = s
		}
		s.calls[call] = true
	}

	for _, dir := range mintScanDirs {
		base := filepath.Join(root, dir)
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				switch d.Name() {
				case "vendor", "node_modules", "testdata", ".git":
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			files[dir]++
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			for _, decl := range f.Decls {
				name := "<package-level>"
				if fd, ok := decl.(*ast.FuncDecl); ok {
					name = enclosingName(fd)
				}
				ast.Inspect(decl, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok {
						if c := calleeName(call); mintCalls[c] {
							record(rel, name, c)
						}
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatalf("scan %s: %v", dir, err)
		}
	}
	return sites, files
}

// TestMintPaths inventories every call that creates authority and fails on
// one that is not listed in mintAllowlist, or a listed one that has gone.
func TestMintPaths(t *testing.T) {
	root := repoRoot(t)
	sites, files := scanMintSites(t, root)
	if files["internal"] == 0 {
		t.Fatalf("no Go files found under %s/internal: the scan is broken", root)
	}
	enterprisePresent := files["enterprise"] > 0

	var added []string
	for key, s := range sites {
		if _, ok := mintAllowlist[key]; !ok {
			added = append(added, key+"  ("+joinSorted(s.calls)+")")
		}
	}
	sort.Strings(added)
	if len(added) > 0 {
		t.Errorf("new authority-minting path: add a guard and list it in mintAllowlist (internal/mintpaths/mint_paths_test.go):\n  %s",
			strings.Join(added, "\n  "))
	}

	var stale []string
	var todos []string
	for key, guard := range mintAllowlist {
		if strings.TrimSpace(guard) == "" {
			t.Errorf("allowlist entry %s has no guard note", key)
		}
		if strings.HasPrefix(guard, todoPrefix) {
			todos = append(todos, key+" "+guard)
		}
		if _, ok := sites[key]; ok {
			continue
		}
		// enterprise/ is not checked out on a plain clone.
		if strings.HasPrefix(key, "enterprise/") && !enterprisePresent {
			continue
		}
		stale = append(stale, key)
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("allowlist entries with no matching call site (remove or rename them):\n  %s",
			strings.Join(stale, "\n  "))
	}

	sort.Strings(todos)
	for _, s := range todos {
		t.Logf("unguarded mint path: %s", s)
	}
}

func joinSorted(set map[string]bool) string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}
