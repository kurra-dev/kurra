package composerhosted_test

import (
	"fmt"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/composerhosted"
	composerpackagepg "github.com/kurra-dev/kurra/internal/composerpackage/postgres"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedbench"
	"github.com/kurra-dev/kurra/internal/registries"
)

// seedBulk gives reg n packages spread over vendors of up to 50 packages,
// each with two ready versions. Every ninth package also has a pending
// first upload only, which no listing shows. Times are fixed, so the
// documents built from it are too.
func seedBulk(tb testing.TB, f *hostedbench.Fixture, reg registries.Registry, n int) {
	tb.Helper()
	f.Exec(tb, `WITH pk AS (
		INSERT INTO composer_packages (tenant_id, registry_id, vendor, name, created_at, updated_at)
		SELECT ?, ?, 'vendor' || lpad((i / 50)::text, 4, '0'), 'package' || lpad(i::text, 6, '0'),
			timestamptz '2026-01-01 00:00:00Z' + i * interval '1 second', timestamptz '2026-01-01 00:00:00Z' + i * interval '1 second'
		FROM generate_series(1, ?) AS i
		RETURNING id, vendor, name, created_at
	)
	INSERT INTO composer_package_versions (tenant_id, registry_id, package_id, version, version_key, composer_json,
		content_digest, size_bytes, state, pending_since, created_at, published_at)
	SELECT ?, ?, pk.id, v.version, v.version || '.0',
		jsonb_build_object('name', pk.vendor || '/' || pk.name, 'type', 'library', 'require', jsonb_build_object('php', '>=8.1')),
		encode(sha256(convert_to(pk.name || v.version, 'UTF8')), 'hex'), 2048,
		CASE WHEN right(pk.name, 6)::int % 9 = 0 THEN 'pending' ELSE 'ready' END,
		CASE WHEN right(pk.name, 6)::int % 9 = 0 THEN pk.created_at END,
		pk.created_at + v.n * interval '1 millisecond', pk.created_at + v.n * interval '1 millisecond'
	FROM pk CROSS JOIN (VALUES (1, '1.0.0'), (2, '1.1.0')) AS v(n, version)
	WHERE v.n = 1 OR right(pk.name, 6)::int % 9 <> 0`,
		reg.TenantID, reg.ID, n, reg.TenantID, reg.ID)
}

// BenchmarkRootDocuments serves packages.json and packages/list.json of a
// hosted registry of n packages: both name every package it holds.
func BenchmarkRootDocuments(b *testing.B) {
	f := hostedbench.New(b)
	for _, n := range hostedbench.Sizes {
		b.Run(fmt.Sprintf("packages=%d", n), func(b *testing.B) {
			reg := f.Registry(b, ecosystem.Composer, fmt.Sprintf("bench-%d", n), nil)
			seedBulk(b, f, reg, n)
			h := &composerhosted.Handler{Store: composerpackagepg.New(f.DB), BaseURL: "https://kurra.example.com"}
			router := hostedbench.Router(func(c *gin.Context) {
				h.ServePath(c, reg, c.Request.URL.Path[1:])
			})
			for _, doc := range []struct{ name, path string }{{"root", "/packages.json"}, {"list", "/packages/list.json"}} {
				for _, workers := range hostedbench.Workers {
					b.Run(fmt.Sprintf("%s/workers=%d", doc.name, workers), func(b *testing.B) {
						hostedbench.Serve(b, f, workers, router, doc.path)
					})
				}
			}
		})
	}
}
