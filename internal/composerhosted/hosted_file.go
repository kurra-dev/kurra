package composerhosted

import (
	"context"
	"errors"
	"strings"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// HostedFileServed reports whether reg serves the package zip rec names: only
// the ready upload of a version, at the key its content digest gives. A
// superseded, removed, purged or pending upload is not served by the console.
func (e *Handler) HostedFileServed(ctx context.Context, reg registries.Registry, rec catalog.Record) (bool, error) {
	vendor, name, ok := strings.Cut(rec.Name, "/")
	if rec.Path != "zip" || !ok || vendor == "" || name == "" || strings.Contains(name, "/") || rec.Version == "" {
		return false, nil
	}
	v, err := e.Store.GetVersion(ctx, reg.TenantID, reg.ID, vendor, name, rec.Version)
	if errors.Is(err, composerpackage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return rec.StorageKey == composerpackage.BlobKey(reg.ID, v.ContentDigest), nil
}
