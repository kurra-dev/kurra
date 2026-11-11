package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/invalidation"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/mavenhosted"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/ocihosted"
	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/osvingest"
	"github.com/kurra-dev/kurra/internal/pypihosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/telemetry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Edition is one build of kurra: what it is entitled to do and which
// optional features it wires in. Run asks it at fixed points of startup;
// BaseEdition holds the open-source behaviour of every stage, so an edition
// embeds it and overrides only what it changes.
type Edition interface {
	// Name is the edition reported on the entitlements response: one of
	// api.EditionOSS, api.EditionEnterprise, api.EditionSaaS.
	Name() string

	// Entitlement resolves what this deployment may do. It runs before
	// observability and the database, and may exit the process: a licence the
	// operator configured but that does not verify must not degrade quietly.
	Entitlement(ctx context.Context, cfg config.Config, auditLogger *audit.Logger) entitlement.Checker

	// Ceilings are the limits an organization runs under until its license
	// offers its own.
	Ceilings() entitlement.Ceilings

	// RequireDockerHubCredential reports whether a Docker Hub mirror must
	// reference an upstream credential to be created or have its upstream or
	// credential changed, and whether the default Docker Hub mirror, which has
	// none, is left out of a tenant's defaults, so no new one draws on the
	// anonymous pull limit every tenant of the deployment shares.
	RequireDockerHubCredential() bool

	// RegisterMigrations adds the edition's own migrations to the shared set.
	// It runs before db.Migrate.
	RegisterMigrations()

	// AfterMigrate runs the checks that need the schema. It runs right after
	// db.Migrate, with auditLogger already writing to the database, and may
	// exit the process.
	AfterMigrate(ctx context.Context, database *bun.DB, checker entitlement.Checker, auditLogger *audit.Logger)

	// RateLimit builds the rate-limit, quota, health, session and
	// invalidation backends the gateway and router share.
	RateLimit(cfg config.Config, database *bun.DB) RateLimitBackends

	// Telemetry returns the licence source and revocation handler of the
	// product-usage reporter; nil, nil when the edition has no licence.
	Telemetry(checker entitlement.Checker, database *bun.DB, auditLogger *audit.Logger, logger *slog.Logger) (telemetry.LicenseSource, telemetry.RevocationHandler)

	// Wire builds the edition's optional features from the components Run has
	// already constructed. It is called once, after the gateway has its
	// settings and before any job runs or any hosted handler is built.
	Wire(ctx context.Context, core *Core) (*Extensions, error)
}

// RouteFunc registers admin routes, in the shape api.Deps.ExtendRoutes takes.
type RouteFunc = func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)

// AdvisoryOnChange is called when a package version's advisories change; Run
// hands it to the advisory resolver, detached from the request that
// triggered it.
type AdvisoryOnChange func(ctx context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage)

// Core is what an edition's Wire may build on: the components Run has
// constructed by the time optional features are wired.
type Core struct {
	Config config.Config
	// SoleOrganizationID is the one organization a self-hosted edition runs;
	// empty in SaaS.
	SoleOrganizationID string
	Logger             *slog.Logger
	Database           *bun.DB
	Audit              *audit.Logger
	Entitlement        entitlement.Checker
	TracerProvider     trace.TracerProvider

	// Jobs is the registry every job extension registers on; the one shared
	// client is built and started after Wire returns.
	Jobs *jobqueue.Registry

	// Gateway has its settings, signature verifier and storage set; the
	// checkers, blocklist and SBOM trigger are assigned from Extensions.
	Gateway    *cache.Gateway
	NPMAdapter *npm.Adapter

	// UpstreamHTTPClient is the one shared client whose transport applies the
	// private-network dial/redirect guard (see run.go and
	// registry.NewUpstreamHTTPClient). Edition extensions that make their own
	// upstream fetches — the SBOM worker, for one — must use it rather than
	// http.DefaultClient, or they fetch outside the SSRF guard.
	UpstreamHTTPClient *http.Client

	Catalog      catalog.Reader
	Tenancy      tenancy.Store
	Orgs         org.Store
	RBAC         rbac.Store
	Sessions     session.Store
	Settings     tenancy.EffectiveSettingsResolver
	Floors       tenancy.FloorResolver // what a tenant's organization requires of it
	Advisory     *advisory.Resolver
	OSV          osv.Store
	Invalidation *invalidation.Hub
	OCIImages    ociimage.Store
	Registries   registries.Store

	// OSVIngest is an osv.Store on a bounded connection pool, for background
	// bulk writes that must not starve request handling.
	OSVIngest     osv.Store
	MeterProvider metric.MeterProvider

	// BaseURL is the externally reachable address login redirects and token
	// audiences are built on.
	BaseURL string

	// GitHubProfile is the open-source profile resolver; an edition's own
	// resolvers are returned in Extensions.ProfileResolvers and chained after
	// it.
	GitHubProfile api.ProfileResolver
}

// Extensions is what an edition's Wire hands back. Every field is optional;
// the zero value is the open-source edition. A nil checker means that control
// is off, which Run's startup check then compares against the controls the
// edition declared it requires.
type Extensions struct {
	Reputation  cache.ReputationChecker
	Age         cache.AgeChecker
	Signature   cache.SignatureChecker
	Attestation cache.AttestationChecker

	// Blocklist is the composite governance checker. Run wraps it in the
	// block-decision cache, registers the cache with the invalidation hub and
	// then calls BlocklistRoutes with the hub, so a manual override takes
	// effect on every instance at once.
	Blocklist       cache.BlocklistChecker
	BlocklistRoutes func(invalidate cache.BlocklistInvalidator) RouteFunc

	AdvisoryOnChange AdvisoryOnChange
	SBOMTrigger      cache.SBOMTrigger

	// OSVExtraFamilies are OSV families with no kurra ecosystem that the OSV
	// sync imports all the same (see osvingest.Reconcile); OSVChanges hears
	// which packages each sync batch wrote.
	OSVExtraFamilies []string
	OSVChanges       osvingest.ChangeListener

	// HostedCheckers evaluate the policy checks hosted publishes opt into
	// (see hosted.ChecksFor); a check with no entry is skipped and logged.
	// Run copies the map. Nil, the open-source default, runs none.
	HostedCheckers map[hosted.Check]hosted.Checker

	// HostedOCIPublished hears of every image or chart pushed under a tag to a
	// hosted Docker or Helm registry.
	HostedOCIPublished func(ctx context.Context, p ocihosted.Publication)

	// Provenance ingesters are handed to the matching hosted handlers; the
	// reader backs the artifact lookup endpoint.
	NPMProvenance   npmhosted.ProvenanceIngester
	MavenProvenance mavenhosted.ProvenanceIngester
	PyPIProvenance  pypihosted.ProvenanceIngester
	Provenance      api.ProvenanceReader

	// ImageAdvisories lists images on the security advisories list.
	ImageAdvisories api.ImageAdvisorySource

	// SSOGrants marks SSO-granted members on the member list.
	SSOGrants api.SSOGrantSource
	// SSOAccess reports whether SSO rules decide an organization's tenant
	// access, so grants by hand are refused.
	SSOAccess api.SSOTenantAccess

	UpstreamAccess api.UpstreamAccessChecker

	// TenantRestoreHooks clean up grants an edition keeps outside the core
	// schema after a tenant is restored (trust policies, SSO mappings).
	TenantRestoreHooks []tenancy.TenantRestoreHook

	// MirrorUpstreamChanged is told, before the registry is updated, that a
	// mirror is being pointed at another upstream or given another
	// credential; see api.Deps.MirrorUpstreamChanged.
	MirrorUpstreamChanged func(ctx context.Context, r registries.Registry) error

	// ProfileResolvers are chained after the GitHub one.
	ProfileResolvers []api.ProfileResolver

	// SSOProfile resolves a user's SSO identity; see api.Deps.SSOProfile.
	SSOProfile api.ProfileResolver

	// SignInProviders are sign-in methods the sign-in page offers beside
	// GitHub, such as a self-hosted instance's configured SSO connection.
	SignInProviders []api.SignInProvider

	// Routes are mounted on the admin group after the open-source routes.
	Routes []RouteFunc

	// Billing and TelemetryIngest replace the open-source defaults (billing
	// answers "not available"; telemetry ingest is not mounted).
	Billing         RouteFunc
	TelemetryIngest RouteFunc

	// RequiredControls are the gateway controls this edition needs on top of
	// the ones every edition needs; Run refuses to serve without them.
	RequiredControls []cache.Control
}

// baseRequiredControls are the gateway controls every edition wires.
var baseRequiredControls = []cache.Control{
	cache.ControlSettings,
	cache.ControlCatalog,
	cache.ControlRefusalIndex,
	cache.ControlCredentials,
	cache.ControlSignatureRecords,
	cache.ControlUpstreamQuota,
	cache.ControlHealth,
}

// BaseEdition is the open-source edition: every stage does the open-source
// thing. Other editions embed it and override what they change.
type BaseEdition struct{}

// OSS returns the open-source edition.
func OSS() Edition { return BaseEdition{} }

// Name implements Edition.
func (BaseEdition) Name() string { return api.EditionOSS }

// Entitlement implements Edition: there is no licence to check and this never
// refuses to start.
func (BaseEdition) Entitlement(context.Context, config.Config, *audit.Logger) entitlement.Checker {
	return entitlement.Static{}
}

// Ceilings implements Edition: the unlicensed open-source limits.
func (BaseEdition) Ceilings() entitlement.Ceilings { return entitlement.DefaultCeilings }

// RequireDockerHubCredential implements Edition: an anonymous Docker Hub
// mirror is allowed, and shares the anonymous limit fairly.
func (BaseEdition) RequireDockerHubCredential() bool { return false }

// RegisterMigrations implements Edition.
func (BaseEdition) RegisterMigrations() {}

// AfterMigrate implements Edition.
func (BaseEdition) AfterMigrate(context.Context, *bun.DB, entitlement.Checker, *audit.Logger) {}

// RateLimit implements Edition: in-process and Postgres only.
func (BaseEdition) RateLimit(cfg config.Config, database *bun.DB) RateLimitBackends {
	return inProcessRateLimitBackends(cfg, database)
}

// Telemetry implements Edition.
func (BaseEdition) Telemetry(entitlement.Checker, *bun.DB, *audit.Logger, *slog.Logger) (telemetry.LicenseSource, telemetry.RevocationHandler) {
	return nil, nil
}

// Wire implements Edition: no optional features.
func (BaseEdition) Wire(context.Context, *Core) (*Extensions, error) {
	return &Extensions{}, nil
}
