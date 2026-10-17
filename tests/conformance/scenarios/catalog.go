package scenarios

import (
	"net/url"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

// catalogRow is one package of the tenant's catalog.
type catalogRow struct {
	Ecosystem     string `json:"ecosystem"`
	Name          string `json:"name"`
	Hosted        bool   `json:"hosted"`
	VersionCount  int    `json:"version_count"`
	DownloadCount int    `json:"download_count"`
}

// catalogVersion is one cached version of a package.
type catalogVersion struct {
	Version       string `json:"version"`
	SizeBytes     int64  `json:"size_bytes"`
	DownloadCount int    `json:"download_count"`
}

// catalogPackages lists the catalog's packages of the scenario's ecosystem
// whose name contains name.
func catalogPackages(c *engine.Ctx, name string) []catalogRow {
	c.T.Helper()
	return catalogPackagesOf(c, ecosystem(c), name)
}

// catalogPackagesOf is catalogPackages for the ecosystem the catalog files the
// package under, when it is not the registry's.
func catalogPackagesOf(c *engine.Ctx, eco, name string) []catalogRow {
	c.T.Helper()
	var out struct {
		Data []catalogRow `json:"data"`
	}
	c.Admin("GET", "/artifacts?"+url.Values{"ecosystem": {eco}, "name": {name}, "limit": {"50"}}.Encode(), nil, &out)
	return out.Data
}

// catalogVersions lists the cached versions of one package.
func catalogVersions(c *engine.Ctx, name string, hosted bool) []catalogVersion {
	c.T.Helper()
	hostedParam := "false"
	if hosted {
		hostedParam = "true"
	}
	var out struct {
		Data []catalogVersion `json:"data"`
	}
	c.Admin("GET", "/artifacts/versions?"+url.Values{"ecosystem": {ecosystem(c)}, "name": {name}, "hosted": {hostedParam}}.Encode(), nil, &out)
	// A version cached as several files (a Go module's .info, .mod and zip)
	// is one version.
	var versions []catalogVersion
	at := map[string]int{}
	for _, v := range out.Data {
		i, seen := at[v.Version]
		if !seen {
			at[v.Version] = len(versions)
			versions = append(versions, v)
			continue
		}
		versions[i].SizeBytes += v.SizeBytes
		versions[i].DownloadCount = max(versions[i].DownloadCount, v.DownloadCount)
	}
	return versions
}

// eventually polls ok until it holds. The catalog, usage and audit records
// are written after the response, so a read straight afterwards may be early.
func eventually(c *engine.Ctx, what string, ok func() bool) {
	c.T.Helper()
	eventuallyWithin(c, 20*time.Second, what, ok)
}

// eventuallyWithin is eventually with its own limit, for a change kurra
// applies on a timer.
func eventuallyWithin(c *engine.Ctx, limit time.Duration, what string, ok func() bool) {
	c.T.Helper()
	deadline := time.Now().Add(limit)
	for {
		if ok() {
			return
		}
		if time.Now().After(deadline) {
			c.T.Errorf("never saw (in %s): %s", limit, what)
			c.T.FailNow()
		}
		c.Sleep(500 * time.Millisecond)
	}
}

func catalogScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "catalog-records-a-cached-package",
			Category:    "catalog",
			Description: "A package a client installs through a mirror appears in the tenant's catalog as a mirrored package, with its version and size, and not before.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				if rows := catalogPackages(c, ref.Name); len(rows) != 0 {
					c.T.Errorf("the catalog lists %s before it was installed: %+v", ref.Name, rows)
					c.T.FailNow()
				}
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))

				eventually(c, ref.Name+" in the catalog", func() bool { return len(catalogPackages(c, ref.Name)) == 1 })
				row := catalogPackages(c, ref.Name)[0]
				if row.Name != ref.Name || row.Ecosystem != ecosystem(c) || row.Hosted || row.VersionCount != 1 {
					c.T.Errorf("catalog row = %+v, want a mirrored %s package with one version", row, ecosystem(c))
					c.T.FailNow()
				}
				versions := catalogVersions(c, ref.Name, false)
				if len(versions) != 1 || versions[0].Version != ref.Version || versions[0].SizeBytes <= 0 {
					c.T.Errorf("versions = %+v, want %s with a size", versions, ref.Version)
					c.T.FailNow()
				}
			},
		},
		{
			Name:        "catalog-lists-every-cached-version",
			Category:    "catalog",
			Needs:       needsAge,
			Description: "Each version of a package a client installs is listed, and the package counts them.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureMultiVersion)
				for _, rel := range ref.Releases {
					c.FreshClient()
					engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref.At(rel)))
				}
				eventually(c, "both versions in the catalog", func() bool { return len(catalogVersions(c, ref.Name, false)) == len(ref.Releases) })
				rows := catalogPackages(c, ref.Name)
				if len(rows) != 1 || rows[0].VersionCount != len(ref.Releases) {
					c.T.Errorf("catalog rows = %+v, want one package with %d versions", rows, len(ref.Releases))
					c.T.FailNow()
				}
			},
		},
		{
			Name:        "catalog-counts-repeat-downloads",
			Category:    "catalog",
			Description: "A second download of a cached package is counted against it.",
			Run: func(c *engine.Ctx) {
				ref := warm(c, engine.FixtureSimple)
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				eventually(c, "two downloads counted", func() bool {
					rows := catalogPackages(c, ref.Name)
					return len(rows) == 1 && rows[0].DownloadCount >= 2
				})
			},
		},
		{
			Name:        "usage-counts-requests-and-cache-hits",
			Category:    "catalog",
			Description: "The tenant's usage counts the requests it served for the ecosystem, the bytes, and the downloads served from the cache.",
			Run: func(c *engine.Ctx) {
				before := usageFor(c)
				ref := warm(c, engine.FixtureSimple)
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				eventually(c, "usage to grow", func() bool {
					now := usageFor(c)
					return now.RequestCount > before.RequestCount && now.CacheHitCount > before.CacheHitCount && now.BytesServed > before.BytesServed
				})
			},
		},
		{
			Name:        "catalog-lists-a-published-package-as-hosted",
			Category:    "catalog",
			Profile:     "enterprise",
			Needs:       needsPublish,
			Description: "A package published to a hosted registry appears in the catalog as hosted, and a mirror filter leaves it out.",
			Run: func(c *engine.Ctx) {
				ref := published(c, "")
				toHosted(c, ref.Name, false)
				engine.RequireSuccess(c.T, c.RunRef(engine.OpPublish, ref))

				name, eco := orDefault(ref.HostedName, ref.Name), orDefault(ref.HostedEcosystem, ecosystem(c))
				eventually(c, name+" in the catalog as hosted", func() bool {
					rows := catalogPackagesOf(c, eco, name)
					return len(rows) == 1 && rows[0].Hosted
				})
				var mirrors struct {
					Data []catalogRow `json:"data"`
				}
				c.Admin("GET", "/artifacts?"+url.Values{"ecosystem": {eco}, "name": {name}, "mirror": {"true"}}.Encode(), nil, &mirrors)
				if len(mirrors.Data) != 0 {
					c.T.Errorf("a mirror-only listing includes a hosted package: %+v", mirrors.Data)
					c.T.FailNow()
				}
			},
		},
		{
			Name:        "audit-records-an-age-refusal",
			Category:    "catalog",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "A download refused by the minimum release age policy is recorded in the audit log, naming the package.",
			Run: func(c *engine.Ctx) {
				c.Settings(minAge)
				ref := c.Fixture(engine.FixtureFresh)
				require451(c, artifactResource(ref), "7 days")

				eventually(c, "an artifact.age_blocked audit event for "+ref.Name, func() bool {
					var out struct {
						Data []struct {
							Action   string `json:"action"`
							Artifact string `json:"artifact"`
						} `json:"data"`
					}
					c.Admin("GET", "/audit-events?"+url.Values{"action": {"artifact.age_blocked"}, "limit": {"50"}}.Encode(), nil, &out)
					for _, e := range out.Data {
						if containsFold(e.Artifact, ref.Name) {
							return true
						}
					}
					return false
				})
			},
		},
	}
}

// usage is the tenant's usage counters for the scenario's ecosystem.
type usage struct {
	RequestCount  int64 `json:"request_count"`
	CacheHitCount int64 `json:"cache_hit_count"`
	BytesServed   int64 `json:"bytes_served"`
}

func usageFor(c *engine.Ctx) usage {
	c.T.Helper()
	var out struct {
		Data []struct {
			Ecosystem string `json:"ecosystem"`
			usage
		} `json:"data"`
	}
	c.Admin("GET", "/usage", nil, &out)
	for _, row := range out.Data {
		if row.Ecosystem == ecosystem(c) {
			return row.usage
		}
	}
	return usage{}
}
