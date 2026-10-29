package nugethosted_test

import (
	"fmt"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedbench"
	"github.com/kurra-dev/kurra/internal/nugethosted"
	nugetpackagepg "github.com/kurra-dev/kurra/internal/nugetpackage/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
)

// seedBulk gives reg n packages of three listed versions each: two releases
// and a SemVer 2 prerelease. Every tenth package declares the DotnetTool
// package type, and every seventh has an unlisted fourth version. Times are
// fixed, so the documents built from it are too.
func seedBulk(tb testing.TB, f *hostedbench.Fixture, reg registries.Registry, n int) {
	tb.Helper()
	f.Exec(tb, `WITH pk AS (
		INSERT INTO nuget_packages (tenant_id, registry_id, package_key, display_id, created_at, updated_at)
		SELECT ?, ?, 'bench.package' || lpad(i::text, 6, '0'), 'Bench.Package' || lpad(i::text, 6, '0'),
			timestamptz '2026-01-01 00:00:00Z' + i * interval '1 second', timestamptz '2026-01-01 00:00:00Z' + i * interval '1 second'
		FROM generate_series(1, ?) AS i
		RETURNING id, package_key, created_at
	)
	INSERT INTO nuget_package_versions (tenant_id, registry_id, package_id, version, version_key, is_semver2, listed,
		nuspec_xml, metadata, content_digest, package_hash, size_bytes, state, created_at, published_at)
	SELECT ?, ?, pk.id, v.version, v.version, v.semver2, v.listed,
		'<?xml version="1.0"?><package><metadata><id>' || pk.package_key || '</id>' || repeat('<!-- padding -->', 60) || '</metadata></package>',
		jsonb_build_object(
			'title', initcap(pk.package_key), 'description', 'The ' || pk.package_key || ' package, seeded for benchmarks.',
			'authors', 'Bench Authors, Kurra', 'owners', 'kurra', 'tags', 'bench http json',
			'projectUrl', 'https://example.com/' || pk.package_key, 'licenseUrl', 'https://example.com/license',
			'dependencyGroups', jsonb_build_array(jsonb_build_object('targetFramework', 'net8.0',
				'dependencies', jsonb_build_array(jsonb_build_object('id', 'Newtonsoft.Json', 'range', '[13.0.1, )')))),
			'packageTypes', CASE WHEN right(pk.package_key, 1) = '0' THEN jsonb_build_array(jsonb_build_object('name', 'DotnetTool')) ELSE '[]'::jsonb END),
		md5(pk.package_key || v.version) || md5(v.version || pk.package_key), 'c2hhNTEy', 4096, 'ready',
		pk.created_at + v.n * interval '1 millisecond', pk.created_at + v.n * interval '1 millisecond'
	FROM pk CROSS JOIN (VALUES (1, '1.0.0', false, true), (2, '1.1.0', false, true), (3, '2.0.0-beta.1', true, true), (4, '0.9.0', false, false)) AS v(n, version, semver2, listed)
	WHERE v.n < 4 OR right(pk.package_key, 6)::int % 7 = 0`,
		reg.TenantID, reg.ID, n, reg.TenantID, reg.ID)
}

// BenchmarkSearch serves the search and autocomplete services of a hosted
// registry of n packages: a browse (no query, the default page), a query that
// matches a few packages, and autocomplete's id listing.
func BenchmarkSearch(b *testing.B) {
	f := hostedbench.New(b)
	targets := []struct{ name, target string }{
		{"browse", "/query?semVerLevel=2.0.0&prerelease=true"},
		{"query", "/query?q=package0001&semVerLevel=2.0.0"},
		{"autocomplete", "/autocomplete?prerelease=true"},
	}
	for _, n := range hostedbench.Sizes {
		b.Run(fmt.Sprintf("packages=%d", n), func(b *testing.B) {
			reg := f.Registry(b, ecosystem.NuGet, fmt.Sprintf("bench-%d", n), nil)
			seedBulk(b, f, reg, n)
			h := &nugethosted.Handler{Store: nugetpackagepg.New(f.DB)}
			router := hostedbench.Router(func(c *gin.Context) {
				if c.Request.URL.Path == "/autocomplete" {
					h.ServeAutocomplete(c, reg)
					return
				}
				h.ServeSearch(c, reg, "https://kurra.example.com/nuget/bench")
			})
			for _, t := range targets {
				for _, workers := range hostedbench.Workers {
					b.Run(fmt.Sprintf("%s/workers=%d", t.name, workers), func(b *testing.B) {
						hostedbench.Serve(b, f, workers, router, t.target)
					})
				}
			}
		})
	}
}
