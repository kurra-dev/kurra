package mavenhosted

import (
	"context"
	"errors"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

var _ api.HostedFileChecker = (*Handler)(nil)

// HostedFileServed reports whether reg serves the deployed file rec names, as
// serveStored would: a served file of its version, stored at rec's key, that
// passes the read-time snapshot requirement. Checksum sidecars are never
// catalogued, so a sidecar path is not one.
func (e *Handler) HostedFileServed(ctx context.Context, reg registries.Registry, rec catalog.Record) (bool, error) {
	p, err := mavenpackage.ParsePath(rec.Path)
	if err != nil || p.Kind != mavenpackage.PathFile || p.Checksum != "" || p.FilePath != rec.Path ||
		rec.Name != p.GroupID+":"+p.ArtifactID || (rec.Version != "" && rec.Version != p.Version) {
		return false, nil
	}
	v, f, err := e.Store.GetFile(ctx, reg.TenantID, reg.ID, p.GroupID, p.ArtifactID, p.Version, p.FilePath)
	switch {
	case errors.Is(err, mavenpackage.ErrNotFound):
		return false, nil
	case err != nil:
		return false, err
	case !f.Served(v) || f.ContentDigest == "" || rec.StorageKey != mavenpackage.BlobKey(reg.ID, f.ContentDigest):
		return false, nil
	}
	refusal, err := e.snapshotRefusal(ctx, reg, p, v, f)
	if err != nil || refusal != nil {
		return false, err
	}
	return true, nil
}
