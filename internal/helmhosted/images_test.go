package helmhosted_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/ociimage"
)

// A chart is read from the registry by its chart name, whatever repository it
// lives in: its tag is the version, and its manifest and config come from the
// registry while the version is live.
func TestImages_AChartIsReadByItsName(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "charts/mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}

	page, err := s.images.ListTags(ctx, s.tenantID, "helm", "mychart", ociimage.TagListFilter{})
	if err != nil || len(page.Records) != 1 || page.Records[0].Tag != "1.0.0" {
		t.Fatalf("tags = %+v, %v", page, err)
	}
	digest := page.Records[0].ManifestDigest
	if tags, err := s.images.TagsOf(ctx, s.tenantID, "helm", "mychart", digest); err != nil || len(tags) != 1 || tags[0] != "1.0.0" {
		t.Fatalf("TagsOf = %v, %v", tags, err)
	}
	if body, found, err := s.images.ManifestBody(ctx, s.tenantID, "helm", "mychart", digest); err != nil || !found || len(body) == 0 {
		t.Fatalf("ManifestBody = %d bytes, %v, %v", len(body), found, err)
	}
	if cfg, found, err := s.images.BlobBody(ctx, s.tenantID, "helm", "mychart", sum(c.config), 1<<20); err != nil || !found || string(cfg) != string(c.config) {
		t.Fatalf("BlobBody = %q, %v, %v", cfg, found, err)
	}
	// The repository's own name is not the chart's.
	if page, _ := s.images.ListTags(ctx, s.tenantID, "helm", "charts/mychart", ociimage.TagListFilter{}); len(page.Records) != 0 {
		t.Fatalf("tags by repository name = %+v", page)
	}

	// Removed, the chart has nothing to read.
	body := map[string]any{"name": "mychart", "version": "1.0.0"}
	if rec := s.api(http.MethodPost, "/registries/"+s.regA.ID+"/helm-charts/remove", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if page, _ := s.images.ListTags(ctx, s.tenantID, "helm", "mychart", ociimage.TagListFilter{}); len(page.Records) != 0 {
		t.Fatalf("tags of a removed chart = %+v", page)
	}
	if _, found, _ := s.images.ManifestBody(ctx, s.tenantID, "helm", "mychart", digest); found {
		t.Fatal("the manifest of a removed chart was found")
	}
}
