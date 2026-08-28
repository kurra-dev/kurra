// Command cachegate runs the cachegate API server. See the architecture doc.
package main

import (
	"context"
	"crypto/sha256"
	"log"
	"log/slog"
	"net/http"
	"os"

	"github.com/therealgambo/cachegate/internal/api"
	"github.com/therealgambo/cachegate/internal/auth"
	authpg "github.com/therealgambo/cachegate/internal/auth/postgres"
	"github.com/therealgambo/cachegate/internal/cache"
	"github.com/therealgambo/cachegate/internal/config"
	"github.com/therealgambo/cachegate/internal/credential"
	credentialpg "github.com/therealgambo/cachegate/internal/credential/postgres"
	"github.com/therealgambo/cachegate/internal/db"
	"github.com/therealgambo/cachegate/internal/org"
	orgpg "github.com/therealgambo/cachegate/internal/org/postgres"
	"github.com/therealgambo/cachegate/internal/registry"
	"github.com/therealgambo/cachegate/internal/registry/cargo"
	"github.com/therealgambo/cachegate/internal/registry/gomod"
	"github.com/therealgambo/cachegate/internal/registry/maven"
	"github.com/therealgambo/cachegate/internal/registry/npm"
	"github.com/therealgambo/cachegate/internal/registry/nuget"
	"github.com/therealgambo/cachegate/internal/registry/pypi"
	"github.com/therealgambo/cachegate/internal/registry/terraform"
	"github.com/therealgambo/cachegate/internal/storage/localfs"
	"github.com/therealgambo/cachegate/internal/tenancy"
	tenancypg "github.com/therealgambo/cachegate/internal/tenancy/postgres"
	upstreampg "github.com/therealgambo/cachegate/internal/upstream/postgres"
	usagepg "github.com/therealgambo/cachegate/internal/usage/postgres"
)

func main() {
	cfg := config.Load()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	ctx := context.Background()

	database, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect database: %v", err)
	}
	defer database.Close()

	if err := db.Migrate(ctx, database); err != nil {
		log.Fatalf("migrate database: %v", err)
	}

	store, err := localfs.New(cfg.StorageRoot)
	if err != nil {
		log.Fatalf("init storage: %v", err)
	}

	reg := registry.NewManager()
	reg.Register(npm.New())
	reg.Register(pypi.New())
	reg.Register(nuget.New())
	reg.Register(gomod.New())
	reg.Register(cargo.New())
	reg.Register(maven.New())
	reg.Register(terraform.New())
	// Docker/OCI + Helm are NOT registered here — each tenant defines its
	// own upstream via the admin API, dispatched by hostname at request
	// time (internal/api's NewHostRouter), not a fixed set an operator
	// configures at startup. See internal/upstream and the architecture doc.

	if cfg.URLSigningKey != "" {
		// Normalize to a fixed-length key regardless of what the operator
		// configured; also lets multiple instances share one value.
		key := sha256.Sum256([]byte(cfg.URLSigningKey))
		terraform.SetSigningKey(key[:])

		// Domain-separated from the archive-URL key above (different
		// sha256 input) so `terraform login`'s authorization codes and
		// archive URLs never share key material, even though both trace
		// back to the same operator-configured secret. See
		// api.SetTerraformOAuthSigningKey's doc.
		oauthKey := sha256.Sum256([]byte(cfg.URLSigningKey + ":terraform-oauth"))
		api.SetTerraformOAuthSigningKey(oauthKey[:])
	} else {
		slog.Warn("CACHEGATE_URL_SIGNING_KEY not set — using a random per-process key; " +
			"fine for a single instance, but multiple instances behind a load balancer " +
			"won't be able to verify URLs issued by each other")
	}

	if cfg.CredentialEncryptionKey != "" {
		key := sha256.Sum256([]byte(cfg.CredentialEncryptionKey))
		credential.SetEncryptionKey(key[:])
	} else {
		slog.Warn("CACHEGATE_CREDENTIAL_ENCRYPTION_KEY not set — using a random per-process key; " +
			"fine for a single instance, but multiple instances behind a load balancer " +
			"won't be able to decrypt each other's stored upstream credentials")
	}

	orgStore := orgpg.New(database)
	tenancyStore := tenancypg.New(database)
	tokenStore := authpg.New(database)
	usageStore := usagepg.New(database)
	upstreamStore := upstreampg.New(database)
	credentialStore := credentialpg.New(database)
	gateway := cache.New(reg, store, cache.WithUpstreamRateLimit(cfg.UpstreamRateLimit, cfg.UpstreamRateBurst))
	gateway.Credentials = credentialStore
	// FetchMode (cache_first vs. direct) is resolved per tenant/ecosystem
	// from EffectiveSettings — see cache.ResolveFetchMode and
	// the architecture doc. Gateway.Scanner/Gateway.Policy are left unset:
	// no real scan.Scanner ships yet (Phase 2, see the product scope doc), so
	// this is the seam only — the gate is a no-op until one is wired in.
	gateway.Settings = tenancy.NewCachedEffectiveSettings(tenancyStore, orgStore)

	if err := bootstrap(ctx, orgStore, tenancyStore, tokenStore); err != nil {
		log.Fatalf("bootstrap: %v", err)
	}

	deps := api.Deps{
		Registry:    reg,
		Gateway:     gateway,
		Tokens:      tokenStore,
		Tenancy:     tenancyStore,
		Org:         orgStore,
		Upstreams:   upstreamStore,
		Credentials: credentialStore,
		Usage:       usageStore,
	}

	// NewHostRouter dispatches by Host header ahead of the main mux: a
	// request whose Host matches a tenant-configured OCI upstream is
	// served the distribution-spec API directly; everything else falls
	// through to api.NewRouter. One listener, one TLS cert.
	router := api.NewHostRouter(deps, api.NewRouter(deps))

	if cfg.TLSCertFile != "" && cfg.TLSKeyFile != "" {
		slog.Info("starting cachegate", "addr", cfg.Addr, "env", cfg.Environment, "tls", true)
		if err := http.ListenAndServeTLS(cfg.Addr, cfg.TLSCertFile, cfg.TLSKeyFile, router); err != nil {
			log.Fatal(err)
		}
		return
	}

	slog.Info("starting cachegate", "addr", cfg.Addr, "env", cfg.Environment, "tls", false)
	if err := http.ListenAndServe(cfg.Addr, router); err != nil {
		log.Fatal(err)
	}
}

// bootstrap creates a default organization/tenant/project/admin token on
// first run against an empty database. See the architecture doc.
func bootstrap(ctx context.Context, orgStore org.Store, tenancyStore tenancy.Store, tokenStore auth.TokenStore) error {
	count, err := tenancyStore.CountTenants(ctx)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	organization, err := orgStore.CreateOrganization(ctx, "Default", "default")
	if err != nil {
		return err
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Default", "default")
	if err != nil {
		return err
	}
	project, err := tenancyStore.CreateProject(ctx, tenant.ID, "Default", "default")
	if err != nil {
		return err
	}
	token, err := tokenStore.CreateToken(ctx, tenant.ID, project.ID, "bootstrap-admin", tenancy.RoleAdmin, "")
	if err != nil {
		return err
	}

	slog.Info("bootstrapped default organization/tenant — save this token, it will not be shown again",
		"organization_id", organization.ID,
		"tenant_id", tenant.ID,
		"project_id", project.ID,
		"admin_token", token.Plaintext,
	)
	return nil
}
