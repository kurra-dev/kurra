package pypihosted

import (
	"context"
	"errors"
	"strings"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// HostedFileServed reports whether reg serves the file rec names: a ready
// distribution file, or its .metadata or .provenance sidecar, as ServeFile and
// ServeProvenance serve them. A yanked file is served like any other.
func (e *Handler) HostedFileServed(ctx context.Context, reg registries.Registry, rec catalog.Record) (bool, error) {
	if rec.Name == "" || pypipackage.NormalizeName(rec.Name) != rec.Name {
		return false, nil
	}
	filename, sidecar := rec.Path, ""
	for _, suffix := range []string{".provenance", ".metadata"} {
		if trimmed, ok := strings.CutSuffix(rec.Path, suffix); ok {
			filename, sidecar = trimmed, suffix
			break
		}
	}
	f, err := e.Store.GetFile(ctx, reg.TenantID, reg.ID, rec.Name, filename)
	if errors.Is(err, pypipackage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if f.Filename != filename || f.Version != rec.Version {
		return false, nil
	}
	switch sidecar {
	case ".metadata":
		return f.HasMetadata && rec.StorageKey == f.MetadataKey(reg.ID), nil
	case ".provenance":
		canonical, cerr := tombstones.CanonicalVersion(ecosystem.PyPI, rec.Version)
		return f.ProvenanceSHA256 != "" && cerr == nil && canonical == f.CanonicalVersion && rec.StorageKey == f.ProvenanceKey(reg.ID), nil
	}
	return rec.StorageKey == f.BlobKey(reg.ID), nil
}
