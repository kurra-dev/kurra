// Command bootstrapreset mints a fresh bootstrap-admin token for a
// tenant that has lost, expired, or revoked its original one — the
// recovery path for cmd/kurra's bootstrap step (see that function's own
// doc for the token's normal lifecycle: a TTL, auto-revoked sooner once
// a real admin token exists). Ops-triggered (manual), not part of server
// startup. Modeled on cmd/auditverify: a standalone flag-based binary,
// no tracing/audit wiring of its own.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/pagination"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

func main() {
	tenantSlug := flag.String("tenant-slug", "default", "slug of the tenant to reset a bootstrap-admin token for (\"default\" is the one cmd/kurra's own bootstrap step seeds)")
	force := flag.Bool("force", false, "mint a new token even though the tenant already has a real, attributed admin — normally refused, since a working admin credential should be used to create another one via the API instead of reaching for this recovery path")
	out := flag.String("out", "", "path to write the new token's plaintext to (mode 0600); defaults to KURRA_BOOTSTRAP_TOKEN_FILE / its own default")
	flag.Parse()

	ctx := context.Background()
	cfg := config.Load()
	if err := cfg.FileError(); err != nil {
		log.Fatal(err)
	}
	tokenFile := *out
	if tokenFile == "" {
		tokenFile = cfg.BootstrapTokenFile
	}

	database, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect database: %v%s", err, cfg.NoConfigFileHint())
	}
	defer func() { _ = database.Close() }()
	if err := db.Migrate(ctx, database); err != nil {
		log.Fatalf("migrate database: %v", err)
	}

	rbacStore := rbacpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	tokenStore := authpg.New(database, rbacStore)

	tenant, err := tenancyStore.GetTenantBySlug(ctx, *tenantSlug)
	if err != nil {
		log.Fatalf("look up tenant %q: %v (has the server ever bootstrapped against this database?)", *tenantSlug, err)
	}

	if !*force {
		hasAdmin, err := tenantHasRealAdmin(ctx, tokenStore, tenancyStore, tenant.ID)
		if err != nil {
			log.Fatalf("check for an existing admin: %v", err)
		}
		if hasAdmin {
			fmt.Fprintf(os.Stderr, "bootstrapreset: tenant %q already has a real, attributed admin — use it (or the console/API) to create a new token instead. Pass --force to mint one anyway.\n", *tenantSlug)
			os.Exit(1)
		}
	}

	// Prove the new token has somewhere to go before the live one is revoked.
	if err := auth.PrepareTokenFile(tokenFile); err != nil {
		log.Fatalf("%v", err)
	}

	revoked, found, err := revokeLiveBootstrapToken(ctx, tokenStore, tenant.ID)
	if err != nil {
		log.Fatalf("revoke stale bootstrap token: %v", err)
	}
	if found {
		fmt.Println(revokedNotice(revoked))
	}

	// authpg.Store always implements auth.TokenExpirer directly — unlike
	// cmd/kurra's bootstrap(), which type-asserts because it's handed the
	// auth.TokenStore interface (an instrumentedTokenStore wrapping the
	// real store), this CLI holds the concrete *postgres.Store itself.
	expiresAt := time.Now().Add(cfg.BootstrapTokenTTL)
	token, err := tokenStore.CreateTokenWithExpiry(ctx, tenant.ID, auth.BootstrapTokenName, tenancy.RoleAdmin, "", expiresAt)
	if err != nil {
		log.Fatalf("mint bootstrap-admin token: %v", err)
	}

	if err := os.WriteFile(tokenFile, []byte(token.Plaintext), 0o600); err != nil {
		log.Fatalf("write %s: %v", tokenFile, err)
	}

	fmt.Printf("bootstrapreset: wrote a new bootstrap-admin token for tenant %q (%s) to %s, expires %s\n",
		*tenantSlug, tenant.ID, tokenFile, expiresAt.Format(time.RFC3339))
}

// tenantHasRealAdmin reports whether tenantID already has an admin who
// isn't the bootstrap token itself — either a live, attributed
// admin-role API token, or a user with an admin membership. Two signals
// because an admin can arrive either way (see auth.instrumentedTokenStore's
// maybeGraduateBootstrapToken doc on the same distinction).
func tenantHasRealAdmin(ctx context.Context, tokenStore auth.TokenStore, tenancyStore tenancy.Store, tenantID string) (bool, error) {
	cursor := ""
	for {
		page, err := tokenStore.ListTokens(ctx, tenantID, auth.TokenListFilter{Limit: pagination.MaxLimit, Cursor: cursor})
		if err != nil {
			return false, err
		}
		for _, t := range page.Records {
			if t.Role == tenancy.RoleAdmin && t.CreatedBy != "" {
				return true, nil
			}
		}
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
	}

	cursor = ""
	for {
		page, err := tenancyStore.ListUsers(ctx, tenantID, tenancy.UserListFilter{Limit: pagination.MaxLimit, Cursor: cursor})
		if err != nil {
			return false, err
		}
		for _, role := range page.Roles {
			if role == tenancy.RoleAdmin {
				return true, nil
			}
		}
		if !page.HasMore {
			return false, nil
		}
		cursor = page.NextCursor
	}
}

// revokeLiveBootstrapToken clears out any still-live bootstrap-admin
// token before minting a new one, so a tenant never ends up with two
// live bootstrap tokens at once (e.g. re-running this tool after the
// first reset was never actually used). ListTokens lists only live
// tokens. It returns the token it revoked.
func revokeLiveBootstrapToken(ctx context.Context, tokenStore auth.TokenStore, tenantID string) (auth.Token, bool, error) {
	cursor := ""
	for {
		page, err := tokenStore.ListTokens(ctx, tenantID, auth.TokenListFilter{Limit: pagination.MaxLimit, Cursor: cursor})
		if err != nil {
			return auth.Token{}, false, err
		}
		for _, t := range page.Records {
			if t.Name == auth.BootstrapTokenName && t.CreatedBy == "" && t.ServicePrincipalID == "" {
				if err := tokenStore.RevokeToken(ctx, tenantID, t.ID); err != nil {
					return auth.Token{}, false, err
				}
				return t, true, nil
			}
		}
		if !page.HasMore {
			return auth.Token{}, false, nil
		}
		cursor = page.NextCursor
	}
}

// revokedNotice tells the operator the old token stopped working, so a
// client still configured with it isn't left with an unexplained 401.
func revokedNotice(t auth.Token) string {
	used := "never used"
	if t.LastUsedAt != nil {
		used = "last used " + t.LastUsedAt.UTC().Format(time.RFC3339)
	}
	return fmt.Sprintf("bootstrapreset: revoked the previous bootstrap-admin token (id %s, created %s, %s): anything still using it now gets 401 and needs the new token",
		t.ID, t.CreatedAt.UTC().Format(time.RFC3339), used)
}
