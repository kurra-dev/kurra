package nugethosted

import (
	"context"
	"errors"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// HostedFileServed reports whether reg serves the .nupkg rec names: only a
// ready version's, listed or not, as ServePackageFile serves it.
func (e *Handler) HostedFileServed(ctx context.Context, reg registries.Registry, rec catalog.Record) (bool, error) {
	pkg, v, err := e.Store.GetVersion(ctx, reg.TenantID, reg.ID, rec.Name, rec.Version)
	if errors.Is(err, nugetpackage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	art := packageArtifact(reg, pkg.Key, v)
	return rec.Name == art.Name && rec.Version == art.Version && rec.Path == art.Path && rec.StorageKey == art.StorageKey, nil
}
