// Command devseed populates a fresh kurra database with a fixed,
// known set of local-dev fixtures — a default org/tenant, a randomly
// minted admin token (see tokenFilePath's doc — never a fixed,
// committed plaintext; every credential is minted through the same
// auth.TokenStore.CreateToken path a real deployment uses), the
// tenant's own bucket pointed at the local rustfs instance
// deploy/docker-compose.dev.yml already runs (see seedTenantBucket's
// doc), the default mirror registries every tenant gets, a Docker mirror
// registry of the anonymous registry `make dev-up`'s docker-compose stack
// runs alongside kurra, a handful of Docker mirror registries of well-known
// real OCI registries (GHCR, Quay, registry.k8s.io, and a Helm OCI mirror of
// Quay — see wellKnownOCIMirrors) for exercising the real outbound
// challenge-response fetch (internal/registry/oci) against actual upstream
// traffic rather than the throwaway local one, the
// fixed user a `-tags devlogin` server binary signs in as, who owns the
// organization (see internal/devlogin's package doc), and a standing
// admin invite for a real GitHub login (see githubInviteLogin's doc), so
// signing in via real GitHub OAuth also lands as an admin on this tenant
// immediately, with no manual admin-API invite call first. Exists so
// `terraform login <registry hostname>` and `docker login <registry
// hostname>` work immediately after `make dev-up`, with no manual
// admin-API call. See the architecture doc and
// tests/docker/README.md / tests/terraform/README.md's "Local dev stack"
// sections.
//
// Idempotent the same way cmd/kurra's own bootstrap is: a no-op
// against a database that already has a tenant, so re-running `make
// dev-up` against a preserved volume (dev-down without a fresh reset)
// never fails or duplicates fixtures.
package main

import (
	"context"
	"crypto/sha256"
	"log"
	"log/slog"
	"os"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/bucket"
	bucketpg "github.com/kurra-dev/kurra/internal/bucket/postgres"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/devlogin"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/githubauth"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// tokenFilePath is where devseed writes the plaintext of the admin token
// it mints, gitignored: `make dev-up` (Makefile.dev.mk) reads it back to
// print login instructions, and tests/scripts/lib.sh reads it as
// KURRA_TOKEN's default. Written relative to the working directory,
// which docker-compose.dev.yml's devseed service sets to /src — the same
// repo checkout bind-mounted in, so the host sees the same file.
const tokenFilePath = ".dev-admin-token" //nolint:gosec // a file path, not a credential — gosec's pattern match is on the "token" substring alone

// githubInviteLogin is a real GitHub login given a standing admin invite
// on the seeded tenant, so a local dev signing in via real GitHub OAuth
// (internal/githubauth, not the -tags devlogin fixed user above) lands as
// an admin on this tenant immediately — provisionFromInvite matches
// purely on GitHub login (internal/githubauth.go's provision, on a
// first-ever sign-in), never email or a numeric GitHub user id.
const githubInviteLogin = "therealgambo"

// devUpstreamURL is where the seeded local Docker mirror points —
// host.docker.internal, not the compose service name "registry": kurra
// runs as a container itself, and ociUpstreamScheme (internal/api/oci.go)
// only knows to use plain HTTP for this specific hostname.
// deploy/docker-compose.dev.yml publishes the registry service on this same
// host port.
const devUpstreamURL = "http://host.docker.internal:5001"

// wellKnownOCIMirror is a Docker mirror registry seeded alongside the local
// one above, pointed at a real public OCI registry instead of the
// throwaway local one — so exercising kurra's real outbound
// challenge-response fetch (internal/registry/oci.Adapter.fetch,
// docs/docker/auth.md) against actual upstream traffic doesn't need a
// manual admin-API call first. A Docker registry is reached on its own
// hostname, <slug>.<registry base domain>, so the slug is the name a client
// is pointed at; see tests/docker/README.md. The ecosystem is Docker unless
// set, and a Helm OCI mirror sets it with its "oci" setting.
type wellKnownOCIMirror struct {
	slug        string
	displayName string
	upstreamURL string
	ecosystem   ecosystem.Ecosystem
	settings    map[string]any
}

// wellKnownOCIMirrors are Docker registries, even though registry.k8s.io and
// ghcr.io also serve Helm OCI charts; nothing about the seeded row limits
// which OCI content actually flows through it. quay-charts is a Helm OCI
// mirror of the same Quay.io, for pulling charts such as
// oci://quay.io/jetstack/charts/cert-manager (tests/helm/README.md). Its
// hostname is its own, so its slug differs from the Docker mirror's.
var wellKnownOCIMirrors = []wellKnownOCIMirror{
	{slug: "ghcr", displayName: "GitHub Container Registry", upstreamURL: "https://ghcr.io"},
	{slug: "quay", displayName: "Quay.io", upstreamURL: "https://quay.io"},
	{slug: "registry-k8s-io", displayName: "registry.k8s.io", upstreamURL: "https://registry.k8s.io"},
	{
		slug: "quay-charts", displayName: "Quay.io charts", upstreamURL: "https://quay.io",
		ecosystem: ecosystem.Helm, settings: map[string]any{registries.SettingHelmOCI: true},
	},
}

func main() {
	ctx := context.Background()
	cfg := config.Load()

	// Must match cmd/kurra's own wiring exactly (same env var, same
	// sha256-of-passphrase derivation) — devseed's seedTenantBucket seals
	// a real secret (an AuthModeStatic bucket's SecretAccessKey) that the
	// long-running kurra server later has to open. Skipping this and
	// leaving both processes to fall back to their own random per-process
	// key (credential.SetEncryptionKey's doc) means kurra can never
	// decrypt what devseed just sealed — confirmed live: "cipher: message
	// authentication failed" the moment a request needed it.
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
	tenancyStore := tenancypg.New(database, rbacStore)
	tokenStore := authpg.New(database, rbacStore)
	count, err := tenancyStore.CountTenants(ctx)
	if err != nil {
		log.Fatalf("count tenants: %v", err)
	}
	if count > 0 {
		slog.Info("devseed: database already has a tenant, nothing to do", "token_file", tokenFilePath)
		return
	}

	if err := auth.PrepareTokenFile(tokenFilePath); err != nil {
		log.Fatalf("%v", err)
	}

	// The fixed user a `-tags devlogin` server binary signs in as (see
	// internal/devlogin's package doc) is the tenant's admin and the
	// organization's owner, created with them. Harmless for a developer
	// never using that build: the devlogin build tag on the server is what
	// makes the user usable.
	created, err := tenancyStore.ProvisionOrganization(ctx, tenancy.NewOrganization{
		Name:       "Default",
		TenantName: "Default",
		TenantSlug: "default",
		OwnerEmail: devlogin.Username,
	})
	if err != nil {
		log.Fatalf("create organization: %v", err)
	}
	organization, tenant := created.Organization, created.Tenant

	// Owned by the dev login user: only the bootstrap token verifies
	// without an owner.
	token, err := tokenStore.CreateToken(ctx, tenant.ID, "devseed-admin", tenancy.RoleAdmin, created.Owner.ID)
	if err != nil {
		log.Fatalf("mint admin token: %v", err)
	}
	if err := os.WriteFile(tokenFilePath, []byte(token.Plaintext), 0o600); err != nil {
		log.Fatalf("write %s: %v", tokenFilePath, err)
	}
	if err := matchOwner(tokenFilePath, "."); err != nil {
		log.Printf("%s keeps this process's owner: %v", tokenFilePath, err)
	}

	// An invite belongs to the GitHub account that has the login now, so the
	// login is resolved to its id; offline, there is no one to invite.
	if githubID, err := (&githubauth.Handler{}).ResolveUserID(ctx, githubInviteLogin); err != nil {
		log.Printf("skipping the GitHub invite for %s: %v", githubInviteLogin, err)
	} else if _, err := tenancyStore.CreateInvite(ctx, tenant.ID, githubInviteLogin, tenancy.RoleAdmin, "", tenancy.WithGitHubUserID(githubID)); err != nil {
		log.Fatalf("create github invite for %s: %v", githubInviteLogin, err)
	}

	if err := seedTenantBucket(ctx, database, tenant.ID); err != nil {
		log.Fatalf("seed tenant bucket: %v", err)
	}

	baseDomain, err := registries.ParseBaseDomain(cfg.RegistryBaseDomain)
	if err != nil {
		log.Fatalf("registry base domain: %v", err)
	}
	registryStore := registriespg.New(database, baseDomain)
	if _, err := registries.EnsureSeedMirrors(ctx, registryStore, tenant.ID); err != nil {
		log.Fatalf("seed default registries: %v", err)
	}
	if !baseDomain.Configured() {
		slog.Info("devseed: KURRA_REGISTRY_BASE_DOMAIN unset, skipping the Docker mirror registries")
	} else {
		mirrors := append([]wellKnownOCIMirror{{slug: "local-dev", displayName: "Local dev registry", upstreamURL: devUpstreamURL}}, wellKnownOCIMirrors...)
		for _, m := range mirrors {
			eco := m.ecosystem
			if eco == "" {
				eco = ecosystem.Docker
			}
			if _, err := registryStore.Create(ctx, registries.Registry{
				TenantID: tenant.ID, Ecosystem: eco, Kind: registries.KindMirror,
				Slug: m.slug, DisplayName: m.displayName, UpstreamURL: m.upstreamURL,
				Settings: m.settings,
			}); err != nil {
				log.Fatalf("create %s registry: %v", m.slug, err)
			}
		}
	}

	slog.Info("devseed: seeded default organization/tenant, admin token, tenant bucket, mirror registries, dev login user, and a github invite",
		"organization_id", organization.ID,
		"tenant_id", tenant.ID,
		"admin_token", token.Plaintext,
		"token_file", tokenFilePath,
		"dev_login_username", devlogin.Username,
		"github_invite_login", githubInviteLogin,
	)
}

// devseedBucket is the dev-only bucket devseed configures for the seeded
// tenant, read from DEVSEED_BUCKET_* (set by deploy/docker-compose.dev.yml
// to its own RustFS). These are devseed's settings, not the server's: kurra
// itself has no storage of its own, and every tenant configures a bucket
// through the bucket API, which is the store devseed writes through too.
type devseedBucket struct {
	Bucket, Region, Endpoint, PublicEndpoint, AccessKeyID, SecretAccessKey string
	ForcePathStyle                                                         bool
}

func devseedBucketFromEnv() devseedBucket {
	region := os.Getenv("DEVSEED_BUCKET_REGION")
	if region == "" {
		region = "us-east-1"
	}
	return devseedBucket{
		Bucket:          os.Getenv("DEVSEED_BUCKET_NAME"),
		Region:          region,
		Endpoint:        os.Getenv("DEVSEED_BUCKET_ENDPOINT"),
		PublicEndpoint:  os.Getenv("DEVSEED_BUCKET_PUBLIC_ENDPOINT"),
		AccessKeyID:     os.Getenv("DEVSEED_BUCKET_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("DEVSEED_BUCKET_SECRET_ACCESS_KEY"),
		ForcePathStyle:  os.Getenv("DEVSEED_BUCKET_FORCE_PATH_STYLE") == "true",
	}
}

// seedTenantBucket gives the seeded tenant its own bucket, auth_mode
// "static", on the dev stack's RustFS, so `make dev-up` produces a tenant
// that can fetch and publish straight away. Skipped, not fatal, when
// DEVSEED_BUCKET_NAME is unset — e.g. `go run ./cmd/devseed` against a bare
// Postgres; that tenant then has no storage until an admin configures it.
func seedTenantBucket(ctx context.Context, database *bun.DB, tenantID string) error {
	b := devseedBucketFromEnv()
	if b.Bucket == "" {
		slog.Info("devseed: DEVSEED_BUCKET_NAME unset, skipping tenant bucket seed")
		return nil
	}
	bucketStore := bucketpg.New(database)
	_, err := bucketStore.SetBucket(ctx, tenantID, bucket.SetBucketParams{
		Bucket:         b.Bucket,
		Region:         b.Region,
		AuthMode:       bucket.AuthModeStatic,
		Endpoint:       b.Endpoint,
		PublicEndpoint: b.PublicEndpoint,
		// Dev rustfs is a private compose address; seeded directly, so
		// this stands in for the org-owner approval the API requires.
		AllowPrivateEndpoint: true,
		ForcePathStyle:       b.ForcePathStyle,
		AccessKeyID:          b.AccessKeyID,
		SecretAccessKey:      b.SecretAccessKey,
	})
	return err
}
