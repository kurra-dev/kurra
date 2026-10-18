package cargohosted

import (
	"context"
	"errors"

	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
)

// HostedFileServed reports whether reg serves the .crate rec names: only a
// ready version's, as ServeDownload serves it. A yanked version is served like
// any other.
func (e *Handler) HostedFileServed(ctx context.Context, reg registries.Registry, rec catalog.Record) (bool, error) {
	v, err := e.Store.GetVersion(ctx, reg.TenantID, reg.ID, rec.Name, rec.Version)
	if errors.Is(err, cargopackage.ErrNotFound) || errors.Is(err, cargopackage.ErrRemoved) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	art := crateArtifact(reg, rec.Name, v)
	return rec.Version == art.Version && rec.Path == art.Path && rec.StorageKey == art.StorageKey, nil
}
