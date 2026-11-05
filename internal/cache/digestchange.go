package cache

import (
	"context"
	"log/slog"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registry"
)

// DigestChange reports an upstream serving different bytes for a file it has
// served before. A release is normally immutable, so this is either a mutable
// file (a Maven snapshot) or a package that was replaced after publication,
// which is how a registry compromise or a maintainer takeover reaches
// consumers.
type DigestChange struct {
	TenantID   string
	Ecosystem  string
	Name       string
	Version    string
	Path       string
	StorageKey string
	Previous   string
	Current    string
}

// reportDigestChange compares the SHA-256 just fetched with the one the catalog
// holds for the same key, for a file the upstream gave no digest for (one that
// did was held to it, and a mismatch has already refused the fetch). It reports
// and never refuses: some files are mutable by design.
func (g *Gateway) reportDigestChange(ctx context.Context, principal auth.Principal, art registry.Artifact, key, current string) {
	if g.Catalog == nil || art.ExpectedSHA256 != "" || art.ExpectedSHA512 != "" {
		return
	}
	reader, ok := g.Catalog.(catalog.DigestReader)
	if !ok {
		return
	}
	previous, found, err := reader.StoredDigest(ctx, key)
	if err != nil {
		recordBestEffortError(ctx, err)
		return
	}
	if !found || previous == "" || previous == current {
		return
	}
	g.digestChanges.Add(ctx, 1, metric.WithAttributes(tenantAttr(principal.TenantID), attribute.String("ecosystem", art.Ecosystem)))
	change := DigestChange{
		TenantID: principal.TenantID, Ecosystem: art.Ecosystem, Name: art.Name, Version: art.Version, Path: art.Path,
		StorageKey: key, Previous: previous, Current: current,
	}
	if g.OnDigestChange != nil {
		g.OnDigestChange(ctx, change)
		return
	}
	slog.ErrorContext(ctx, "an upstream served different bytes for a file it served before",
		"ecosystem", change.Ecosystem, "name", change.Name, "version", change.Version, "path", change.Path,
		"tenant_id", change.TenantID, "previous_sha256", change.Previous, "sha256", change.Current)
}
