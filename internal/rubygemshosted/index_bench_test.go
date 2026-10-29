package rubygemshosted_test

import (
	"fmt"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedbench"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rubygemshosted"
	rubygemspackagepg "github.com/kurra-dev/kurra/internal/rubygemspackage/postgres"
)

// seedBulk gives reg n gems of three versions each, one of them a java
// platform build with a dependency and a Ruby requirement. Every fifth gem's
// first version is removed (yanked) and every eleventh's is purged. Times are
// fixed, so the documents built from it are too.
func seedBulk(tb testing.TB, f *hostedbench.Fixture, reg registries.Registry, n int) {
	tb.Helper()
	f.Exec(tb, `WITH pk AS (
		INSERT INTO rubygems_packages (tenant_id, registry_id, name, name_key, created_at, updated_at)
		SELECT ?, ?, 'bench-gem' || lpad(i::text, 6, '0'), 'bench-gem' || lpad(i::text, 6, '0'),
			timestamptz '2026-01-01 00:00:00Z' + i * interval '1 second', timestamptz '2026-01-01 00:00:00Z' + i * interval '1 second'
		FROM generate_series(1, ?) AS i
		RETURNING id, name, created_at
	)
	INSERT INTO rubygems_package_versions (tenant_id, registry_id, package_id, version, platform, version_key, dependencies,
		ruby_version, content_digest, size_bytes, state, removed_at, filename, created_at)
	SELECT ?, ?, pk.id, v.version, v.platform, v.version || '-' || v.platform,
		CASE WHEN v.n = 3 THEN '[{"name":"rack","requirements":">= 2.0, < 4"},{"name":"json","requirements":"~> 2.6"}]'::jsonb ELSE '[]'::jsonb END,
		CASE WHEN v.n = 3 THEN '>= 3.0' ELSE '' END,
		encode(sha256(convert_to(pk.name || v.version || v.platform, 'UTF8')), 'hex'), 2048,
		CASE WHEN v.n = 1 AND right(pk.name, 6)::int % 11 = 0 THEN 'purged'
			WHEN v.n = 1 AND right(pk.name, 6)::int % 5 = 0 THEN 'removed' ELSE 'ready' END,
		CASE WHEN v.n = 1 AND (right(pk.name, 6)::int % 11 = 0 OR right(pk.name, 6)::int % 5 = 0) THEN pk.created_at + interval '1 hour' END,
		pk.name || '-' || v.version || CASE WHEN v.platform = 'ruby' THEN '' ELSE '-' || v.platform END || '.gem',
		pk.created_at + v.n * interval '1 millisecond'
	FROM pk CROSS JOIN (VALUES (1, '1.0.0', 'ruby'), (2, '1.1.0', 'ruby'), (3, '1.1.0', 'java')) AS v(n, version, platform)`,
		reg.TenantID, reg.ID, n, reg.TenantID, reg.ID)
}

// BenchmarkCompactIndex serves the versions and names documents of a hosted
// registry of n gems, the two documents built from every gem it holds.
func BenchmarkCompactIndex(b *testing.B) {
	f := hostedbench.New(b)
	for _, n := range hostedbench.Sizes {
		b.Run(fmt.Sprintf("gems=%d", n), func(b *testing.B) {
			reg := f.Registry(b, ecosystem.RubyGems, fmt.Sprintf("bench-%d", n), nil)
			seedBulk(b, f, reg, n)
			h := &rubygemshosted.Handler{Store: rubygemspackagepg.New(f.DB)}
			router := hostedbench.Router(func(c *gin.Context) {
				if c.Request.URL.Path == "/names" {
					h.ServeNames(c, reg)
					return
				}
				h.ServeVersions(c, reg)
			})
			for _, doc := range []string{"versions", "names"} {
				for _, workers := range hostedbench.Workers {
					b.Run(fmt.Sprintf("%s/workers=%d", doc, workers), func(b *testing.B) {
						hostedbench.Serve(b, f, workers, router, "/"+doc)
					})
				}
			}
		})
	}
}
