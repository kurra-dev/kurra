// Command cachegate runs the cachegate API server: a caching pull-through
// proxy for package registries with integrated security scanning,
// compliance policy enforcement, and audit logging.
package main

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"os"

	"github.com/therealgambo/cachegate/internal/api"
	"github.com/therealgambo/cachegate/internal/auth"
	authpg "github.com/therealgambo/cachegate/internal/auth/postgres"
	"github.com/therealgambo/cachegate/internal/cache"
	"github.com/therealgambo/cachegate/internal/config"
	"github.com/therealgambo/cachegate/internal/db"
	"github.com/therealgambo/cachegate/internal/registry"
	"github.com/therealgambo/cachegate/internal/registry/npm"
	"github.com/therealgambo/cachegate/internal/registry/nuget"
	"github.com/therealgambo/cachegate/internal/registry/pypi"
	"github.com/therealgambo/cachegate/internal/storage/localfs"
	"github.com/therealgambo/cachegate/internal/tenancy"
	tenancypg "github.com/therealgambo/cachegate/internal/tenancy/postgres"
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

	tenancyStore := tenancypg.New(database)
	tokenStore := authpg.New(database)
	usageStore := usagepg.New(database)
	gateway := cache.New(reg, store)

	if err := bootstrap(ctx, tenancyStore, tokenStore); err != nil {
		log.Fatalf("bootstrap: %v", err)
	}

	router := api.NewRouter(api.Deps{
		Registry: reg,
		Gateway:  gateway,
		Tokens:   tokenStore,
		Tenancy:  tenancyStore,
		Usage:    usageStore,
	})

	slog.Info("starting cachegate", "addr", cfg.Addr, "env", cfg.Environment)
	if err := http.ListenAndServe(cfg.Addr, router); err != nil {
		log.Fatal(err)
	}
}

// bootstrap creates a default tenant, project, and admin API token on
// first run. Self-hosted deployments are effectively single-tenant, and
// early cloud tenants are created the same way until a proper ops/signup
// flow exists (see the product scope doc's Phase 1 plan). The token is printed
// once — it is never recoverable again after this.
func bootstrap(ctx context.Context, tenancyStore tenancy.Store, tokenStore auth.TokenStore) error {
	count, err := tenancyStore.CountTenants(ctx)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	tenant, err := tenancyStore.CreateTenant(ctx, "Default", "default")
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

	slog.Info("bootstrapped default tenant — save this token, it will not be shown again",
		"tenant_id", tenant.ID,
		"project_id", project.ID,
		"admin_token", token.Plaintext,
	)
	return nil
}
