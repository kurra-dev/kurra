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
	"github.com/therealgambo/cachegate/internal/db"
	"github.com/therealgambo/cachegate/internal/registry"
	"github.com/therealgambo/cachegate/internal/registry/cargo"
	"github.com/therealgambo/cachegate/internal/registry/gomod"
	"github.com/therealgambo/cachegate/internal/registry/maven"
	"github.com/therealgambo/cachegate/internal/registry/npm"
	"github.com/therealgambo/cachegate/internal/registry/nuget"
	"github.com/therealgambo/cachegate/internal/registry/oci"
	"github.com/therealgambo/cachegate/internal/registry/pypi"
	"github.com/therealgambo/cachegate/internal/registry/terraform"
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

	ociMirrors, err := config.ParseOCIMirrors(cfg.OCIMirrors)
	if err != nil {
		log.Fatalf("parse CACHEGATE_OCI_MIRRORS: %v", err)
	}

	reg := registry.NewManager()
	reg.Register(npm.New())
	reg.Register(pypi.New())
	reg.Register(nuget.New())
	reg.Register(gomod.New())
	reg.Register(cargo.New())
	reg.Register(maven.New())
	reg.Register(terraform.New())
	for _, m := range ociMirrors {
		reg.Register(oci.New(m.Name, m.Upstream))
	}

	if cfg.URLSigningKey != "" {
		// Normalize to a fixed-length key regardless of what the operator
		// configured; also lets multiple instances share one value.
		key := sha256.Sum256([]byte(cfg.URLSigningKey))
		terraform.SetSigningKey(key[:])
	} else {
		slog.Warn("CACHEGATE_URL_SIGNING_KEY not set — using a random per-process key; " +
			"fine for a single instance, but multiple instances behind a load balancer " +
			"won't be able to verify URLs issued by each other")
	}

	tenancyStore := tenancypg.New(database)
	tokenStore := authpg.New(database)
	usageStore := usagepg.New(database)
	gateway := cache.New(reg, store)

	if err := bootstrap(ctx, tenancyStore, tokenStore); err != nil {
		log.Fatalf("bootstrap: %v", err)
	}

	deps := api.Deps{
		Registry: reg,
		Gateway:  gateway,
		Tokens:   tokenStore,
		Tenancy:  tenancyStore,
		Usage:    usageStore,
	}

	for _, m := range ociMirrors {
		go serveOCIMirror(m, cfg, deps)
	}

	router := api.NewRouter(deps)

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

// serveOCIMirror runs one configured OCI mirror's dedicated listener —
// see api.NewOCIMirrorRouter's doc comment for why each mirror needs its
// own address rather than a route on the shared router. Uses the same
// TLS config as the main listener, if any. Runs until the process exits;
// a bind failure here is as fatal as one on the main listener.
func serveOCIMirror(m config.OCIMirror, cfg config.Config, deps api.Deps) {
	router := api.NewOCIMirrorRouter(m.Name, m.Upstream, deps)

	if cfg.TLSCertFile != "" && cfg.TLSKeyFile != "" {
		slog.Info("starting oci mirror", "name", m.Name, "addr", m.Addr, "upstream", m.Upstream, "tls", true)
		log.Fatal(http.ListenAndServeTLS(m.Addr, cfg.TLSCertFile, cfg.TLSKeyFile, router))
	}

	slog.Info("starting oci mirror", "name", m.Name, "addr", m.Addr, "upstream", m.Upstream, "tls", false)
	log.Fatal(http.ListenAndServe(m.Addr, router))
}

// bootstrap creates a default tenant/project/admin token on first run
// against an empty database. See the architecture doc.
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
