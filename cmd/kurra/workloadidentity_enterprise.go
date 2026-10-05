//go:build enterprise

package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/workloadidentity"
	workloadidentitypg "github.com/kurra-dev/kurra/enterprise/workloadidentity/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// workloadIdentityDiscoveryTimeout bounds NewGitHubActionsProvider's
// one-time startup OIDC discovery fetch — see newWorkloadIdentityExtension's doc.
const workloadIdentityDiscoveryTimeout = 10 * time.Second

// newWorkloadIdentityExtension wires up CI workload-identity token
// exchange — see the OSS-tagged twin of this file and
// the workload identity design.
//
// baseURL (resolveBaseURL's result, same value newSSOExtension/
// newGitHubAuthExtension share) doubles as the audience every workflow
// must request its id_token with, regardless of provider — see
// workloadidentity.NewGitHubActionsProvider's doc for why that has to
// be a fixed, deployment-specific string. gitlabIssuer is
// cfg.GitLabCIIssuer (GitLab.com by default, or a self-managed
// instance's own base URL).
//
// GitHub Actions/GitLab CI/Buildkite each discover one fixed-or-
// deployment-configured issuer once, here, at startup — a real outbound
// fetch an airgapped or otherwise offline deployment can't complete.
// Rather than fail the whole server, or disable the entire feature,
// over one provider's discovery failing, each is registered
// independently: a provider that fails to initialize is logged and
// simply absent from the Providers map (its own exchange requests 400
// as "unrecognized provider," everything else — every other provider,
// trust-policy CRUD — keeps working). CircleCI/Bitbucket Pipelines
// don't have a startup-time discovery step at all (their issuer is
// per-customer, embedded in the token itself — see their own docs), so
// their construction here can't fail on connectivity, only on a caller
// error. The extension itself only goes fully nil (matching the OSS
// build) if every provider fails. Each discovery is wrapped in a short
// timeout so a network that will never succeed doesn't hang startup
// indefinitely.
func newWorkloadIdentityExtension(ctx context.Context, database *bun.DB, tokenStore auth.TokenStore, orgStore org.Store, tenancyStore tenancy.Store, entitlementChecker entitlement.Checker, auditLogger *audit.Logger, baseURL, gitlabIssuer string) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	providers := map[string]workloadidentity.Provider{}

	if githubProvider, err := newGitHubActionsProviderWithTimeout(ctx, baseURL); err != nil {
		slog.Error("workload identity: github actions oidc discovery failed — provider disabled", "err", err)
	} else {
		providers[githubProvider.Name()] = githubProvider
	}

	if gitlabProvider, err := newGitLabProviderWithTimeout(ctx, gitlabIssuer, baseURL); err != nil {
		slog.Error("workload identity: gitlab ci oidc discovery failed — provider disabled", "issuer", gitlabIssuer, "err", err)
	} else {
		providers[gitlabProvider.Name()] = gitlabProvider
	}

	if buildkiteProvider, err := newBuildkiteProviderWithTimeout(ctx, baseURL); err != nil {
		slog.Error("workload identity: buildkite oidc discovery failed — provider disabled", "err", err)
	} else {
		providers[buildkiteProvider.Name()] = buildkiteProvider
	}

	// CircleCI and Bitbucket Pipelines both have a dynamic, per-customer
	// issuer embedded in the token itself rather than one fixed issuer
	// to discover ahead of time — their constructors never touch the
	// network and so can't fail here the way the three above can;
	// discovery happens lazily, per distinct issuer, on first Verify.
	// See workloadidentity.CircleCIProvider/BitbucketProvider's own docs.
	circleCIProvider, err := workloadidentity.NewCircleCIProvider(baseURL)
	if err != nil {
		slog.Error("workload identity: circleci provider construction failed — provider disabled", "err", err)
	} else {
		providers[circleCIProvider.Name()] = circleCIProvider
	}

	bitbucketProvider, err := workloadidentity.NewBitbucketProvider(baseURL)
	if err != nil {
		slog.Error("workload identity: bitbucket provider construction failed — provider disabled", "err", err)
	} else {
		providers[bitbucketProvider.Name()] = bitbucketProvider
	}

	if len(providers) == 0 {
		slog.Error("workload identity: every provider failed oidc discovery — feature disabled")
		return nil
	}

	h := &workloadidentity.Handler{
		Store:       workloadidentitypg.New(database),
		Providers:   providers,
		Tokens:      tokenStore,
		Org:         orgStore,
		Tenancy:     tenancyStore,
		Entitlement: entitlementChecker,
		Audit:       auditLogger,
	}
	return func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		h.OrgAccess = deps.OrgAccess
		h.RBAC = deps.RBAC
		workloadidentity.RegisterRoutes(engine, admin, h)
	}
}

func newGitHubActionsProviderWithTimeout(ctx context.Context, audience string) (*workloadidentity.GitHubActionsProvider, error) {
	discoverCtx, cancel := context.WithTimeout(ctx, workloadIdentityDiscoveryTimeout)
	defer cancel()
	return workloadidentity.NewGitHubActionsProvider(discoverCtx, audience)
}

func newGitLabProviderWithTimeout(ctx context.Context, issuer, audience string) (*workloadidentity.GitLabProvider, error) {
	discoverCtx, cancel := context.WithTimeout(ctx, workloadIdentityDiscoveryTimeout)
	defer cancel()
	return workloadidentity.NewGitLabProvider(discoverCtx, issuer, audience)
}

func newBuildkiteProviderWithTimeout(ctx context.Context, audience string) (*workloadidentity.BuildkiteProvider, error) {
	discoverCtx, cancel := context.WithTimeout(ctx, workloadIdentityDiscoveryTimeout)
	defer cancel()
	return workloadidentity.NewBuildkiteProvider(discoverCtx, audience)
}
