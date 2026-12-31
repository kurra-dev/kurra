package governance

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/minage"
	minagepg "github.com/kurra-dev/kurra/internal/minage/postgres"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// NewMinAge is the minimum release age policy. An ecosystem is covered when
// its adapter implements registry.ReleaseTimeAdapter.
//
// osvStore answers the security-fix bypass: a version OSV names as the fix for
// an advisory skips the age check when a tenant turns the bypass on. An
// unexpired exception in store covering min_age waives the policy.
//
// catalogReader backs the first-contact lookup: for an ecosystem whose
// publish times a publisher states, a version the catalog shows was cached
// earlier keeps that earlier first-seen time. Without it every such version
// already served would be held again when a policy is enabled, so a reader
// that cannot answer is logged.
func NewMinAge(database *bun.DB, settings cache.SettingsResolver, osvStore osv.Store, catalogReader catalog.Reader, store artifactgovernance.Store) *minage.Checker {
	if store == nil {
		panic("governance: the minimum age check needs the governance store")
	}
	c := minage.NewChecker(settings, minagepg.New(database))
	c.Fixes = &minage.OSVFixes{Store: osvStore}
	c.Exemptions = governanceExemptions{store: store}
	if r, ok := catalogReader.(catalog.FirstCachedReader); ok {
		c.FirstContact = catalogFirstContact{r: r}
	} else {
		slog.Error("minage: the catalog cannot say when a version was first cached; versions served before a policy was enabled will be held again")
	}
	return c
}

// catalogFirstContact answers minage.FirstContact from the cache catalog,
// matching a file at least as finely as minage keys its first-seen time.
type catalogFirstContact struct {
	r catalog.FirstCachedReader
}

func (f catalogFirstContact) FirstCached(ctx context.Context, tenantID string, art registry.Artifact) (time.Time, bool, error) {
	q := catalog.FirstCachedQuery{RegistryID: art.RegistryID, Ecosystem: art.Ecosystem, Name: art.Name, Version: art.Version}
	switch art.Ecosystem {
	case "composer":
		// First-seen is keyed by the dist reference, which several versions
		// can share and a branch version changes: match the dist file.
		dot := strings.LastIndexByte(art.Path, '.')
		if !strings.HasPrefix(art.Path, "dists/") || dot < 0 {
			return time.Time{}, false, nil
		}
		q.PathPrefix = art.Path[:dot+1]
	default:
		if art.Version == "" {
			return time.Time{}, false, nil
		}
	}
	return f.r.FirstCachedAt(ctx, tenantID, q)
}

// governanceExemptions waives the minimum release age for an artifact an
// unexpired allow override covers.
type governanceExemptions struct {
	store artifactgovernance.Store
}

func (g governanceExemptions) Exempt(ctx context.Context, principal auth.Principal, art registry.Artifact) (minage.Exemption, error) {
	o, found, err := artifactgovernance.ExceptionFor(ctx, g.store, principal.TenantID, art, policy.GateMinAge)
	if err != nil || !found {
		return minage.Exemption{}, err
	}
	return minage.Exemption{Exempt: true, Reason: "exception: " + o.Reason}, nil
}
