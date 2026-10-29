package ociwire_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedbench"
	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
	"github.com/kurra-dev/kurra/internal/ociwire"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// seedReferrers gives the repository "app" of reg a subject manifest and n
// manifests that refer to it, alternately signatures and SBOMs, pushed one
// second apart, and returns the subject's digest.
func seedReferrers(tb testing.TB, f *hostedbench.Fixture, reg registries.Registry, n int) string {
	tb.Helper()
	subject := "sha256:" + strings.Repeat("5", 64)
	f.Exec(tb, `INSERT INTO oci_repos (tenant_id, registry_id, name) VALUES (?, ?, 'app')`, reg.TenantID, reg.ID)
	f.Exec(tb, `WITH s AS (
		SELECT 0 AS i, ?::text AS digest, '' AS artifact_type, NULL::text AS subject
		UNION ALL
		SELECT i, 'sha256:' || encode(sha256(convert_to(?::text || '/' || i, 'UTF8')), 'hex'),
			CASE WHEN i % 2 = 0 THEN 'application/vnd.example.sbom' ELSE 'application/vnd.example.signature' END, ?::text
		FROM generate_series(1, ?) AS i
	), m AS (
		INSERT INTO oci_manifests (tenant_id, registry_id, digest, media_type, size, storage_key, artifact_type, subject_digest, annotations, created_at)
		SELECT ?, ?, s.digest, 'application/vnd.oci.image.manifest.v1+json', 700, 'bench/' || s.digest, s.artifact_type, s.subject,
			CASE WHEN s.i = 0 THEN '{}'::jsonb ELSE jsonb_build_object('org.opencontainers.image.created', '2026-01-01T00:00:00Z') END,
			timestamptz '2026-01-01 00:00:00Z' + s.i * interval '1 second'
		FROM s
		RETURNING digest, created_at
	)
	INSERT INTO oci_repo_manifests (tenant_id, registry_id, repo_id, digest, pushed_at)
	SELECT ?, ?, (SELECT id FROM oci_repos WHERE registry_id = ? AND name = 'app'), m.digest, m.created_at FROM m`,
		subject, reg.ID, subject, n, reg.TenantID, reg.ID, reg.TenantID, reg.ID, reg.ID)
	return subject
}

// BenchmarkReferrers serves the referrers of a subject that n manifests
// refer to: the first response, the first response filtered to one artifact
// type, and every page a client following Link would fetch.
func BenchmarkReferrers(b *testing.B) {
	f := hostedbench.New(b)
	for _, n := range hostedbench.Sizes {
		b.Run(fmt.Sprintf("referrers=%d", n), func(b *testing.B) {
			reg := f.Registry(b, ecosystem.Docker, fmt.Sprintf("bench-%d", n), nil)
			subject := seedReferrers(b, f, reg, n)
			eng, err := ociregistry.New(ociregistry.Config{
				TenantID: reg.TenantID, RegistryID: reg.ID,
				Meta: ocipg.New(f.DB), Blobs: ociregistry.NewBlobStore(memstore.New()),
			})
			if err != nil {
				b.Fatal(err)
			}
			h := ociwire.NewHandler(ociwire.Options{Engine: func(*http.Request) (*ociregistry.Engine, error) { return eng, nil }})
			first := "/v2/app/referrers/" + subject
			for _, workers := range hostedbench.Workers {
				b.Run(fmt.Sprintf("first/workers=%d", workers), func(b *testing.B) {
					hostedbench.Serve(b, f, workers, h, first)
				})
				b.Run(fmt.Sprintf("filtered/workers=%d", workers), func(b *testing.B) {
					hostedbench.Serve(b, f, workers, h, first+"?artifactType=application/vnd.example.sbom")
				})
				b.Run(fmt.Sprintf("all-pages/workers=%d", workers), func(b *testing.B) {
					b.ReportAllocs()
					f.Queries.Reset()
					var pages loadtest.Counter
					loadtest.Run(b, workers, func(context.Context) error {
						for target := first; target != ""; {
							status, header, _ := hostedbench.Get(h, target, nil)
							if status != http.StatusOK {
								return fmt.Errorf("status %d", status)
							}
							pages.Add(1)
							target = nextLink(header.Get("Link"))
						}
						return nil
					})
					f.Queries.ReportPerOp(b, "db-queries/op")
					pages.ReportPerOp(b, "pages/op")
				})
			}
		})
	}
}

// nextLink is the target of a Link header's rel="next", or "".
func nextLink(link string) string {
	target, params, ok := strings.Cut(link, ">;")
	if !ok || !strings.Contains(params, `rel="next"`) {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(target), "<")
}
