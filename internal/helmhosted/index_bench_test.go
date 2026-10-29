package helmhosted_test

import (
	"fmt"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/helmhosted"
	helmpg "github.com/kurra-dev/kurra/internal/helmhosted/postgres"
	"github.com/kurra-dev/kurra/internal/hostedbench"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
)

// seedBulk gives reg n chart versions spread over n/10 charts (at least
// one), each version a tagged, live manifest of its own repository. Every
// thirteenth version's manifest is removed, so the index leaves it out.
// Times are fixed, so the documents built from it are too.
func seedBulk(tb testing.TB, f *hostedbench.Fixture, reg registries.Registry, n int) {
	tb.Helper()
	charts := max(1, n/10)
	f.Exec(tb, `INSERT INTO oci_repos (tenant_id, registry_id, name)
		SELECT ?, ?, 'charts/chart' || lpad(c::text, 5, '0') FROM generate_series(1, ?) AS c`,
		reg.TenantID, reg.ID, charts)
	f.Exec(tb, `INSERT INTO helm_chart_repos (tenant_id, registry_id, chart_name, repo)
		SELECT ?, ?, 'chart' || lpad(c::text, 5, '0'), 'charts/chart' || lpad(c::text, 5, '0') FROM generate_series(1, ?) AS c`,
		reg.TenantID, reg.ID, charts)
	// One row per version: its chart, version and digests. Digests are per
	// registry in every table, so they need not differ across registries, and
	// fixed ones keep the documents of two seeded registries equal.
	const series = `SELECT i, 'chart' || lpad(((i - 1) % ?::int + 1)::text, 5, '0') AS chart,
		'1.' || ((i - 1) / ?::int)::text || '.0' AS version,
		'sha256:' || encode(sha256(convert_to(?::text || '/m/' || i, 'UTF8')), 'hex') AS manifest,
		'sha256:' || encode(sha256(convert_to(?::text || '/c/' || i, 'UTF8')), 'hex') AS chart_digest,
		timestamptz '2026-01-01 00:00:00Z' + i * interval '1 second' AS at
		FROM generate_series(1, ?) AS i`
	args := []any{charts, charts, "bench", "bench", n}
	with := func(query string, extra ...any) {
		f.Exec(tb, "WITH s AS ("+series+") "+query, append(append([]any{}, args...), extra...)...)
	}
	with(`INSERT INTO oci_manifests (tenant_id, registry_id, digest, media_type, size, storage_key, created_at)
		SELECT ?, ?, s.manifest, 'application/vnd.oci.image.manifest.v1+json', 512, 'bench/' || s.manifest, s.at FROM s`,
		reg.TenantID, reg.ID)
	with(`INSERT INTO oci_repo_manifests (tenant_id, registry_id, repo_id, digest, pushed_at, removed_at)
		SELECT ?, ?, r.id, s.manifest, s.at, CASE WHEN s.i % 13 = 0 THEN s.at + interval '1 hour' END
		FROM s JOIN oci_repos r ON r.registry_id = ? AND r.name = 'charts/' || s.chart`,
		reg.TenantID, reg.ID, reg.ID)
	with(`INSERT INTO oci_tags (tenant_id, registry_id, repo_id, tag, manifest_digest, updated_at)
		SELECT ?, ?, r.id, s.version, s.manifest, s.at
		FROM s JOIN oci_repos r ON r.registry_id = ? AND r.name = 'charts/' || s.chart`,
		reg.TenantID, reg.ID, reg.ID)
	with(`INSERT INTO helm_chart_versions (tenant_id, registry_id, chart_name, version, version_key, repo, tag,
			manifest_digest, chart_digest, chart_size, metadata, pushed_at)
		SELECT ?, ?, s.chart, s.version, s.version, 'charts/' || s.chart, s.version, s.manifest, s.chart_digest, 4096,
			jsonb_build_object('apiVersion', 'v2', 'name', s.chart, 'version', s.version, 'appVersion', '2.4.1',
				'description', 'The ' || s.chart || ' chart, seeded for benchmarks.', 'type', 'application',
				'home', 'https://example.com/' || s.chart, 'keywords', jsonb_build_array('bench', 'web'),
				'maintainers', jsonb_build_array(jsonb_build_object('name', 'Kurra', 'email', 'charts@example.com')),
				'annotations', jsonb_build_object('category', 'Infrastructure')),
			s.at
		FROM s`,
		reg.TenantID, reg.ID)
}

// BenchmarkClassicIndex serves index.yaml of a hosted registry of n chart
// versions, the document built from every live version it holds.
func BenchmarkClassicIndex(b *testing.B) {
	f := hostedbench.New(b)
	for _, n := range hostedbench.Sizes {
		b.Run(fmt.Sprintf("versions=%d", n), func(b *testing.B) {
			reg := f.Registry(b, ecosystem.Helm, fmt.Sprintf("bench-%d", n), nil)
			seedBulk(b, f, reg, n)
			h := helmhosted.New(helmhosted.Config{Meta: ocipg.New(f.DB), Charts: helmpg.New(f.DB)})
			router := hostedbench.Router(func(c *gin.Context) { h.ServeIndex(c, reg) })
			for _, workers := range hostedbench.Workers {
				b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
					hostedbench.Serve(b, f, workers, router, "/index.yaml")
				})
			}
		})
	}
}
