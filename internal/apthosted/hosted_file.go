package apthosted

import (
	"context"
	"errors"
	"strings"

	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
)

// HostedFileServed reports whether reg serves the .deb rec names: a package
// that is neither removed nor purged, at the pool key its content digest
// gives, as servePool serves it. The catalog row carries "version/arch" in
// Version.
func (h *Handler) HostedFileServed(ctx context.Context, reg registries.Registry, rec catalog.Record) (bool, error) {
	i := strings.LastIndex(rec.Version, "/")
	if rec.Path != "apt" || rec.Name == "" || i <= 0 || i == len(rec.Version)-1 {
		return false, nil
	}
	version, arch := rec.Version[:i], rec.Version[i+1:]
	_, fileVersion, hasEpoch := strings.Cut(version, ":")
	if !hasEpoch {
		fileVersion = version
	}
	pkg, err := h.Store.GetPackage(ctx, reg.TenantID, reg.ID, rec.Name, fileVersion, arch)
	if errors.Is(err, aptpackage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return pkg.Name == rec.Name && pkg.Version == version && pkg.Arch == arch &&
		rec.StorageKey == aptpackage.PoolKey(reg.ID, pkg.SHA256), nil
}
