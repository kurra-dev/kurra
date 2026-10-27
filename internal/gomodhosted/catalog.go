package gomodhosted

import (
	"context"

	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// uncatalog drops the catalog rows of versions that left the registry: the
// catalog lists a version while it is live.
func (e *Handler) uncatalog(ctx context.Context, reg registries.Registry, versions []gomodpackage.Version) {
	for _, v := range versions {
		e.Gateway.ForgetHostedKey(ctx, reg.TenantID, gomodpackage.BlobKey(reg.ID, v.ContentDigest))
	}
}

// catalog lists a restored version again.
func (e *Handler) catalog(ctx context.Context, reg registries.Registry, pkg gomodpackage.Package, fallbackPath string, v gomodpackage.Version) {
	modulePath, err := module.UnescapePath(pkg.EscapedModule)
	if err != nil {
		modulePath = fallbackPath
	}
	art := zipArtifact(reg, modulePath, v.Version, v.ContentDigest)
	e.Gateway.RecordHostedFile(ctx, reg.TenantID, art.StorageKey, art, v.SizeBytes, v.ContentDigest)
}
