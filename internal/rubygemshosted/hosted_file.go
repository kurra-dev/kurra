package rubygemshosted

import (
	"context"
	"errors"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
)

// HostedFileServed reports whether reg serves the .gem rec names: only a ready
// version's, found by filename as ServeGemFile does. A yanked version is
// removed and not served.
func (e *Handler) HostedFileServed(ctx context.Context, reg registries.Registry, rec catalog.Record) (bool, error) {
	nv, err := e.Store.GetByFilename(ctx, reg.TenantID, reg.ID, rec.Path)
	if errors.Is(err, rubygemspackage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	art := gemArtifact(reg, nv.Name, nv.Version)
	return rec.Name == art.Name && rec.Version == art.Version && rec.Path == art.Path && rec.StorageKey == art.StorageKey, nil
}
