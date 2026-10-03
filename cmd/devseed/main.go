// Command devseed populates a fresh kurra database with a fixed,
// known set of local-dev fixtures — a default org/tenant, a randomly
// minted admin token (see tokenFilePath's doc — never a fixed,
// committed plaintext; every credential is minted through the same
// auth.TokenStore.CreateToken path a real deployment uses), the
// tenant's own bucket pointed at the local rustfs instance
// deploy/docker-compose.dev.yml already runs (see seedTenantBucket's
// doc), a "docker" OCI upstream pointing at the anonymous registry
// `make dev-up`'s docker-compose stack runs alongside kurra, a handful of
// well-known real OCI registries (Docker Hub, GHCR, Quay,
// registry.k8s.io — see wellKnownOCIUpstreams) for exercising the real
// outbound challenge-response fetch (internal/registry/oci) against
// actual upstream traffic rather than the throwaway local one, an apt
// upstream pointed at the real deb.debian.org mirror, a composer
// upstream pointed at the real repo.packagist.org, and an rpm upstream
// pointed at the real download.fedoraproject.org EPEL mirror (none of
// the three has a local throwaway registry to seed the way docker does
// — a real public mirror is the only anonymous option — see
// docs/apt/README.md), the
// fixed user a `-tags devlogin` server binary signs in as (see
// seedDevLoginUser and internal/devlogin's package doc), and a standing
// admin invite for a real GitHub login (see githubInviteLogin's doc), so
// signing in via real GitHub OAuth also lands as an admin on this tenant
// immediately, with no manual admin-API invite call first. Exists so
// `terraform login <registry hostname>` and `docker login localhost:8081`
// (see kurra-oci in deploy/docker-compose.dev.yml and
// Config.OCIAddr's doc comment) work immediately after `make dev-up`,
// with no manual admin-API call. See the architecture doc and
// tests/docker/README.md / tests/terraform/README.md /
// tests/apt/README.md's "Local dev stack" sections.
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

	aptupstreampg "github.com/kurra-dev/kurra/internal/aptupstream/postgres"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/bucket"
	bucketpg "github.com/kurra-dev/kurra/internal/bucket/postgres"
	"github.com/kurra-dev/kurra/internal/composerupstream"
	composerupstreampg "github.com/kurra-dev/kurra/internal/composerupstream/postgres"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/devlogin"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rpmupstream"
	rpmupstreampg "github.com/kurra-dev/kurra/internal/rpmupstream/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	upstreampg "github.com/kurra-dev/kurra/internal/upstream/postgres"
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

// devUpstreamHost is where the seeded "docker" upstream points —
// host.docker.internal, not the compose service name "registry": kurra
// runs as a container itself (see Config.OCIAddr's doc comment), and
// ociUpstreamScheme (internal/api/oci.go) only knows to use plain HTTP
// for this specific hostname, matching tests/docker/example/run.sh's
// already-verified pattern. deploy/docker-compose.dev.yml publishes the
// registry service on this same host port.
const devUpstreamHost = "host.docker.internal:5001"

// wellKnownOCIUpstream is one row seeded alongside the local-dev-registry
// upstream above, pointed at a real public OCI registry instead of the
// throwaway local one — so exercising kurra's real outbound
// challenge-response fetch (internal/registry/oci.Adapter.fetch,
// docs/docker/auth.md) against actual upstream traffic doesn't need a
// manual admin-API call first. Each needs a Hostname a real client can be
// pointed at — docker/helm have no flag to send a Host header different
// from the address they dial, so each uses a "*.local.kurra.dev"
// subdomain: real, publicly-resolvable DNS we own, wildcarded to
// 127.0.0.1, rather than a local /etc/hosts entry — /etc/hosts on the
// macOS host isn't visible to dockerd, which (Docker Desktop) actually
// runs inside its own Linux VM with a separate resolver; see
// tests/docker/README.md.
type wellKnownOCIUpstream struct {
	name         string
	hostname     string
	upstreamHost string
}

// wellKnownOCIUpstreams are seeded with Ecosystem "docker" — a label,
// not a routing key (see internal/registry.Artifact.UpstreamID's doc
// comment) — even though registry.k8s.io and ghcr.io also serve Helm OCI
// charts; nothing about the seeded row limits which OCI content actually
// flows through it.
var wellKnownOCIUpstreams = []wellKnownOCIUpstream{
	{name: "docker-hub", hostname: "dockerhub.local.kurra.dev", upstreamHost: "registry-1.docker.io"},
	{name: "ghcr", hostname: "ghcr.local.kurra.dev", upstreamHost: "ghcr.io"},
	{name: "quay", hostname: "quay.local.kurra.dev", upstreamHost: "quay.io"},
	{name: "registry-k8s-io", hostname: "registryk8s.local.kurra.dev", upstreamHost: "registry.k8s.io"},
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

	orgStore := orgpg.New(database)
	organization, err := orgStore.CreateOrganization(ctx, "Default")
	if err != nil {
		log.Fatalf("create organization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Default", "default")
	if err != nil {
		log.Fatalf("create tenant: %v", err)
	}

	token, err := tokenStore.CreateToken(ctx, tenant.ID, "devseed-admin", tenancy.RoleAdmin, "")
	if err != nil {
		log.Fatalf("mint admin token: %v", err)
	}
	if err := os.WriteFile(tokenFilePath, []byte(token.Plaintext), 0o600); err != nil {
		log.Fatalf("write %s: %v", tokenFilePath, err)
	}

	if err := seedDevLoginUser(ctx, tenancyStore, organization.ID, tenant.ID); err != nil {
		log.Fatalf("seed dev login user: %v", err)
	}

	if _, err := tenancyStore.CreateInvite(ctx, tenant.ID, githubInviteLogin, tenancy.RoleAdmin, ""); err != nil {
		log.Fatalf("create github invite for %s: %v", githubInviteLogin, err)
	}

	if err := seedTenantBucket(ctx, database, cfg, tenant.ID); err != nil {
		log.Fatalf("seed tenant bucket: %v", err)
	}

	upstreamStore := upstreampg.New(database)
	if _, err := upstreamStore.CreateUpstream(ctx, tenant.ID, "local-dev-registry", "localhost", devUpstreamHost, "docker"); err != nil {
		log.Fatalf("create docker upstream: %v", err)
	}
	for _, u := range wellKnownOCIUpstreams {
		if _, err := upstreamStore.CreateUpstream(ctx, tenant.ID, u.name, u.hostname, u.upstreamHost, "docker"); err != nil {
			log.Fatalf("create %s upstream: %v", u.name, err)
		}
	}

	aptUpstreamStore := aptupstreampg.New(database)
	if _, err := aptUpstreamStore.CreateUpstream(ctx, tenant.ID, "Debian bookworm", "debian", "https://deb.debian.org/debian"); err != nil {
		log.Fatalf("create apt upstream: %v", err)
	}

	composerUpstreamStore := composerupstreampg.New(database)
	if _, err := composerUpstreamStore.CreateUpstream(ctx, tenant.ID, "Packagist", "packagist", "https://repo.packagist.org", composerupstream.KindMirror); err != nil {
		log.Fatalf("create composer upstream: %v", err)
	}

	rpmUpstreamStore := rpmupstreampg.New(database)
	if _, err := rpmUpstreamStore.CreateUpstream(ctx, tenant.ID, "EPEL 9", "epel", "https://download.fedoraproject.org/pub/epel/9/Everything/x86_64", rpmupstream.KindMirror); err != nil {
		log.Fatalf("create rpm upstream: %v", err)
	}

	slog.Info("devseed: seeded default organization/tenant, admin token, tenant bucket, docker upstreams, apt upstream, composer upstream, rpm upstream, dev login user, and a github invite",
		"organization_id", organization.ID,
		"tenant_id", tenant.ID,
		"admin_token", token.Plaintext,
		"token_file", tokenFilePath,
		"dev_login_username", devlogin.Username,
		"github_invite_login", githubInviteLogin,
	)
}

// seedTenantBucket gives the seeded tenant its own bucket, auth_mode
// "static", pointing at the same local rustfs instance
// deploy/docker-compose.dev.yml already runs as kurra's deployment-wide
// default store (KURRA_S3_* — see x-kurra-common-env, which devseed's
// own service now shares). Reusing the exact bucket/endpoint/
// credentials the shared default already uses is deliberate, not an
// oversight: rustfs-init only ever creates the one "kurra-dev" bucket,
// and every write is tenant-ID-prefixed anyway (cache.storageKey), so
// there's no isolation to lose by pointing both at the same physical
// bucket. The point isn't a different destination — it's giving the
// Bucket screen/admin API (internal/api/bucket.go) a real, working
// tenant bucket to exercise locally (a real "Configured" badge, a real
// "Test connection" round trip against real infra) without needing an
// actual AWS account for auth_mode "assume_role". Skipped, not fatal, if
// KURRA_S3_BUCKET isn't set — e.g. `go run ./cmd/devseed` invoked
// directly against a bare Postgres, outside docker-compose.dev.yml.
func seedTenantBucket(ctx context.Context, database *bun.DB, cfg config.Config, tenantID string) error {
	if cfg.S3Bucket == "" {
		slog.Info("devseed: KURRA_S3_BUCKET unset, skipping tenant bucket seed")
		return nil
	}
	bucketStore := bucketpg.New(database)
	_, err := bucketStore.SetBucket(ctx, tenantID, bucket.SetBucketParams{
		Bucket:         cfg.S3Bucket,
		Region:         cfg.S3Region,
		AuthMode:       bucket.AuthModeStatic,
		Endpoint:       cfg.S3Endpoint,
		PublicEndpoint: cfg.S3PublicEndpoint,
		// Dev rustfs is a private compose address; seeded directly, so
		// this stands in for the org-owner approval the API requires.
		AllowPrivateEndpoint: true,
		ForcePathStyle:       cfg.S3ForcePathStyle,
		AccessKeyID:          cfg.S3AccessKeyID,
		SecretAccessKey:      cfg.S3SecretAccessKey,
	})
	return err
}

// seedDevLoginUser creates the fixed tenancy.User a `-tags devlogin`
// server binary signs in as (see internal/devlogin's package doc).
// Harmless to seed unconditionally, even for a developer never using
// the devlogin build: it's just an ordinary admin-role user+membership
// row, gated from ever being usable by the devlogin build tag on the
// server side, not by anything here. Reuses devlogin.Username/Password
// as the single source of truth rather than duplicating the fixture
// elsewhere — devseed already isn't shipped in any deployed artifact
// (a separate binary from cmd/kurra), so importing internal/devlogin
// here doesn't need a build tag of its own.
func seedDevLoginUser(ctx context.Context, tenancyStore tenancy.Store, organizationID, tenantID string) error {
	user, err := tenancyStore.CreateUser(ctx, organizationID, devlogin.Username)
	if err != nil {
		return err
	}
	_, err = tenancyStore.AddMembership(ctx, user.ID, tenantID, tenancy.RoleAdmin)
	return err
}
