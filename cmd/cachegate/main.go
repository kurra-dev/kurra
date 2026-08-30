// Command cachegate runs the cachegate API server. See the architecture doc.
//
// @title						cachegate API
// @version					1.0
// @description				Caching gateway for package registries. This spec covers cachegate's own
// @description				admin API (/api/v1/...) plus the ecosystem pull-through routes it exposes
// @description				for npm/PyPI/NuGet/Go/Cargo/Maven/Terraform — see the architecture doc for
// @description				what's deliberately left out (OCI/Docker and Helm registry protocol
// @description				traffic, dispatched by Host header to a per-tenant-hostname engine rather
// @description				than a route on this one).
// @BasePath					/
// @securityDefinitions.apikey	BearerAuth
// @in							header
// @name						Authorization
// @description				`Bearer <token>` — cachegate's own API token, minted via the admin API.
// @securityDefinitions.basic	BasicAuth
// @description				HTTP Basic; the token goes in the password field, no username required.
// @description				What pip/Maven send — see internal/api/auth_middleware.go.
package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	_ "github.com/therealgambo/cachegate/docs/openapi" // registers the spec /docs serves — see make openapi-gen
	"github.com/therealgambo/cachegate/internal/api"
	"github.com/therealgambo/cachegate/internal/auth"
	authpg "github.com/therealgambo/cachegate/internal/auth/postgres"
	"github.com/therealgambo/cachegate/internal/bucket"
	bucketpg "github.com/therealgambo/cachegate/internal/bucket/postgres"
	"github.com/therealgambo/cachegate/internal/cache"
	"github.com/therealgambo/cachegate/internal/config"
	"github.com/therealgambo/cachegate/internal/credential"
	credentialpg "github.com/therealgambo/cachegate/internal/credential/postgres"
	"github.com/therealgambo/cachegate/internal/db"
	helmchartpg "github.com/therealgambo/cachegate/internal/helmchart/postgres"
	helmregistrypg "github.com/therealgambo/cachegate/internal/helmregistry/postgres"
	manifesttagpg "github.com/therealgambo/cachegate/internal/manifesttag/postgres"
	npmpackagepg "github.com/therealgambo/cachegate/internal/npmpackage/postgres"
	"github.com/therealgambo/cachegate/internal/org"
	orgpg "github.com/therealgambo/cachegate/internal/org/postgres"
	"github.com/therealgambo/cachegate/internal/quota"
	"github.com/therealgambo/cachegate/internal/ratelimit"
	valkeyrl "github.com/therealgambo/cachegate/internal/ratelimit/valkey"
	"github.com/therealgambo/cachegate/internal/registry"
	"github.com/therealgambo/cachegate/internal/registry/cargo"
	"github.com/therealgambo/cachegate/internal/registry/gomod"
	"github.com/therealgambo/cachegate/internal/registry/maven"
	"github.com/therealgambo/cachegate/internal/registry/npm"
	"github.com/therealgambo/cachegate/internal/registry/nuget"
	"github.com/therealgambo/cachegate/internal/registry/pypi"
	"github.com/therealgambo/cachegate/internal/registry/terraform"
	"github.com/therealgambo/cachegate/internal/storage"
	"github.com/therealgambo/cachegate/internal/storage/localfs"
	storages3 "github.com/therealgambo/cachegate/internal/storage/s3"
	"github.com/therealgambo/cachegate/internal/tenancy"
	tenancypg "github.com/therealgambo/cachegate/internal/tenancy/postgres"
	upstreampg "github.com/therealgambo/cachegate/internal/upstream/postgres"
	usagepg "github.com/therealgambo/cachegate/internal/usage/postgres"
)

// shutdownTimeout bounds how long a SIGINT/SIGTERM waits for in-flight
// requests to drain before the listener is forced closed. Comfortably
// above any single upstream fetch cachegate itself is likely to be
// mid-way through (see internal/cache's rate limiter/timeouts), short
// enough that an orchestrator's own termination grace period (Kubernetes'
// default is 30s) doesn't get eaten entirely by cachegate waiting on its
// own drain.
const shutdownTimeout = 20 * time.Second

// readHeaderTimeout bounds how long a connection can take sending request
// headers before the server drops it — the standard Slowloris mitigation
// for a bare http.Server.
const readHeaderTimeout = 10 * time.Second

func main() {
	cfg := config.Load()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	// ctx is canceled on SIGINT/SIGTERM — covers startup (a slow migration
	// can be interrupted too, not just the server loop below) through to
	// the graceful-shutdown trigger.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect database: %v", err)
	}
	defer database.Close()

	if err := db.Migrate(ctx, database); err != nil {
		log.Fatalf("migrate database: %v", err)
	}

	// The deployment-default blob store: S3-compatible (local minio, or a
	// single self-hosted bucket) if CACHEGATE_S3_BUCKET is set, localfs
	// otherwise — unchanged from before storage/s3 existed. A tenant with
	// their own bucket configured (see internal/bucket) uses that
	// instead, resolved per request; this is only what's used when a
	// tenant hasn't configured one, or as the whole deployment's blob
	// store when no tenant buckets exist at all (the self-hosted/VPC
	// case — see the product scope doc's portability commitment).
	var store storage.Store
	if cfg.S3Bucket != "" {
		s3Store, err := storages3.New(ctx, storages3.Config{
			Bucket:          cfg.S3Bucket,
			Region:          cfg.S3Region,
			Endpoint:        cfg.S3Endpoint,
			ForcePathStyle:  cfg.S3ForcePathStyle,
			AccessKeyID:     cfg.S3AccessKeyID,
			SecretAccessKey: cfg.S3SecretAccessKey,
			PresignTTL:      cfg.S3PresignTTL,
		})
		if err != nil {
			log.Fatalf("init S3 storage: %v", err)
		}
		store = s3Store
		slog.Info("blob storage is S3-compatible", "bucket", cfg.S3Bucket, "endpoint", cfg.S3Endpoint)
	} else {
		localStore, err := localfs.New(cfg.StorageRoot)
		if err != nil {
			log.Fatalf("init storage: %v", err)
		}
		store = localStore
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
	bucketStore := bucketpg.New(database)
	helmRegistryStore := helmregistrypg.New(database)
	manifestTagStore := manifesttagpg.New(database)
	helmChartStore := helmchartpg.New(database)
	npmPackageStore := npmpackagepg.New(database)

	// Rate limiting: in-process by default, or Valkey-shared across every
	// HA replica if CACHEGATE_VALKEY_ADDR is set — see
	// the Docker Hub rate-limit design. One Valkey Limiter instance
	// (one connection pool) backs both the upstream and tenant token
	// buckets, kept out of each other's way by ratelimit.Prefixed rather
	// than needing two separate connections.
	tenantTokens := ratelimit.Limiter(ratelimit.NewTokenBucket())
	tenantConcurrency := ratelimit.Concurrency(ratelimit.NewConcurrencyLimiter())
	upstreamOpt := cache.WithUpstreamRateLimit(cfg.UpstreamRateLimit, cfg.UpstreamRateBurst)
	var quotaStore quota.Store // nil unless Valkey is configured — see Gateway.Quota's doc comment
	if cfg.ValkeyAddr != "" {
		vcfg := valkeyrl.Config{
			Addr:        cfg.ValkeyAddr,
			Password:    cfg.ValkeyPassword,
			DB:          cfg.ValkeyDB,
			DialTimeout: cfg.ValkeyDialTimeout,
		}
		tokenBackend := valkeyrl.New(vcfg)
		defer func() { _ = tokenBackend.Close() }()
		concurrencyBackend := valkeyrl.NewConcurrencyLimiter(vcfg)
		defer func() { _ = concurrencyBackend.Close() }()

		tenantTokens = ratelimit.Prefixed("tenant:", tokenBackend)
		tenantConcurrency = ratelimit.PrefixedConcurrency("tenant:", concurrencyBackend)
		upstreamOpt = cache.WithUpstreamRateLimitBackend(ratelimit.Prefixed("upstream:", tokenBackend), cfg.UpstreamRateLimit, cfg.UpstreamRateBurst)

		// Docker Hub quota tracking (internal/quota) rides the same Valkey
		// instance — see the Docker Hub rate-limit design's D1/D6. Not
		// offered as an in-process-only fallback the way the rate limiters
		// are: it's purely additive to them, so staying off entirely when
		// Valkey isn't configured is simpler than a single-replica-only
		// half measure nobody asked for.
		quotaBackend := quota.NewValkeyStore(quota.ValkeyConfig{
			Addr:        cfg.ValkeyAddr,
			Password:    cfg.ValkeyPassword,
			DB:          cfg.ValkeyDB,
			DialTimeout: cfg.ValkeyDialTimeout,
		})
		defer func() { _ = quotaBackend.Close() }()
		quotaStore = quotaBackend

		slog.Info("rate limiting backed by Valkey — shared across HA replicas", "addr", cfg.ValkeyAddr)
	} else {
		slog.Info("rate limiting is in-process only (CACHEGATE_VALKEY_ADDR not set) — each replica enforces its own view")
	}

	gateway := cache.New(reg, store, upstreamOpt)
	gateway.Credentials = credentialStore
	gateway.Quota = quotaStore
	// FetchMode (cache_first vs. direct) is resolved per tenant/ecosystem
	// from EffectiveSettings — see cache.ResolveFetchMode and
	// the architecture doc. Gateway.Scanner/Gateway.Policy are left unset:
	// no real scan.Scanner ships yet (Phase 2, see the product scope doc), so
	// this is the seam only — the gate is a no-op until one is wired in.
	gateway.Settings = tenancy.NewCachedEffectiveSettings(tenancyStore, orgStore)

	// A tenant's own S3 bucket (internal/bucket), reached via STS
	// AssumeRole, is only resolved when CACHEGATE_AWS_ASSUMER_ROLE_ARN is
	// set — this is cachegate's own AWS identity, needed before it can
	// assume anything into a tenant's account. Unset (the default) means
	// every tenant uses the shared store constructed above, unchanged
	// from before internal/bucket existed.
	if cfg.AWSAssumerRoleARN != "" {
		awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(cfg.AWSRegion))
		if err != nil {
			log.Fatalf("load default AWS config for STS: %v", err)
		}
		stsClient := sts.NewFromConfig(awsCfg)
		clients := bucket.NewClientCache(stsClient, cfg.TenantBucketPresignTTL)
		gateway.Buckets = bucket.NewResolver(bucketStore, clients)
		slog.Info("tenant-owned S3 buckets enabled", "assumer_role_arn", cfg.AWSAssumerRoleARN)
	}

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

		HelmRegistries: helmRegistryStore,
		ManifestTags:   manifestTagStore,
		HelmCharts:     helmChartStore,
		NpmPackages:    npmPackageStore,

		Buckets:           bucketStore,
		AWSAssumerRoleARN: cfg.AWSAssumerRoleARN,
		PresignTTL:        cfg.TenantBucketPresignTTL,

		// Per-tenant inbound limiting — see internal/api's tenantRateLimit
		// and the architecture doc. Per-tenant policy comes from
		// gateway.Settings (set above); these are only the fallback for a
		// tenant with no override.
		RateLimitTokens:             tenantTokens,
		RateLimitConcurrency:        tenantConcurrency,
		RateLimitDefaultRPS:         cfg.TenantRateLimit,
		RateLimitDefaultBurst:       cfg.TenantRateBurst,
		RateLimitDefaultConcurrency: cfg.TenantConcurrencyLimit,
	}

	// NewHostRouter dispatches by Host header ahead of the main mux: a
	// request whose Host matches a tenant-configured OCI upstream is
	// served the distribution-spec API directly; everything else falls
	// through to api.NewRouter. One listener, one TLS cert — except when
	// CACHEGATE_OCI_ADDR is set (see Config.OCIAddr's doc comment): then
	// OCI dispatch belongs solely to the dedicated ociServer built below,
	// and this listener must skip it entirely. NewHostRouter matches on
	// Host header alone, port stripped — if this listener kept applying
	// it too, a Host that happens to match a registered OCI upstream
	// (e.g. "localhost", exactly what local dev registers) would get
	// diverted away from the general API on *this* port as well,
	// defeating the whole reason for a second port.
	router := api.NewRouter(deps)
	if cfg.OCIAddr == "" {
		router = api.NewHostRouter(deps, api.NewRouter(deps))
	}

	tlsEnabled := cfg.TLSCertFile != "" && cfg.TLSKeyFile != ""
	server := &http.Server{Addr: cfg.Addr, Handler: router, ReadHeaderTimeout: readHeaderTimeout}
	serveErr := startServer(server, "cachegate", cfg.Environment, tlsEnabled, cfg.TLSCertFile, cfg.TLSKeyFile)

	// ociServer/ociServeErr stay nil unless CACHEGATE_OCI_ADDR is set — see
	// Config.OCIAddr's doc comment. No non-OCI fallback: this listener's
	// only job is the distribution-spec API, always plain HTTP.
	var ociServer *http.Server
	var ociServeErr chan error
	if cfg.OCIAddr != "" {
		ociRouter := api.NewHostRouter(deps, http.NotFoundHandler())
		ociServer = &http.Server{Addr: cfg.OCIAddr, Handler: ociRouter, ReadHeaderTimeout: readHeaderTimeout}
		ociServeErr = startServer(ociServer, "cachegate-oci", cfg.Environment, false, "", "")
	}

	select {
	case err := <-serveErr:
		if err != nil {
			log.Fatalf("serve: %v", err)
		}
	case err := <-ociServeErr: // nil channel when ociServer isn't running — this case never fires
		if err != nil {
			log.Fatalf("serve (oci): %v", err)
		}
	case <-ctx.Done():
		stop() // restore default signal handling — a second SIGINT/SIGTERM forces an immediate exit rather than waiting out the drain below.
		slog.Info("shutdown signal received, draining in-flight requests", "timeout", shutdownTimeout)

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			slog.Error("graceful shutdown timed out, forcing remaining connections closed", "err", err)
			server.Close()
		} else {
			slog.Info("cachegate stopped cleanly")
		}
		<-serveErr // wait for the ListenAndServe(TLS) goroutine to actually return

		if ociServer != nil {
			if err := ociServer.Shutdown(shutdownCtx); err != nil {
				slog.Error("oci listener shutdown timed out, forcing remaining connections closed", "err", err)
				ociServer.Close()
			}
			<-ociServeErr
		}
	}
}

// startServer runs server in a background goroutine — TLS if certFile/
// keyFile are both non-empty — and returns a channel that receives exactly
// once: nil after a clean Shutdown/Close, or the real listen error
// otherwise. name is only for the startup log line.
func startServer(server *http.Server, name, env string, tls bool, certFile, keyFile string) chan error {
	errCh := make(chan error, 1)
	go func() {
		slog.Info("starting "+name, "addr", server.Addr, "env", env, "tls", tls)
		var err error
		if tls {
			err = server.ListenAndServeTLS(certFile, keyFile)
		} else {
			err = server.ListenAndServe()
		}
		// ErrServerClosed is Shutdown's/Close's normal signal that the
		// listener is done, not a real failure.
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()
	return errCh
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
