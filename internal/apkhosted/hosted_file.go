package apkhosted

import (
	"context"
	"errors"
	"strings"

	"github.com/kurra-dev/kurra/internal/apkpackage"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
)

// HostedFileServed reports whether reg serves the .apk rec names: a package
// that is not removed, listed in a repository that serves an index, at the
// pool key its content digest gives, as servePackage serves it. The catalog row
// carries "version/arch" in Version.
func (h *Handler) HostedFileServed(ctx context.Context, reg registries.Registry, rec catalog.Record) (bool, error) {
	i := strings.LastIndex(rec.Version, "/")
	if rec.Path != "apk" || rec.Name == "" || i <= 0 || i == len(rec.Version)-1 {
		return false, nil
	}
	version, arch := rec.Version[:i], rec.Version[i+1:]
	pkg, err := h.Store.GetPackage(ctx, reg.TenantID, reg.ID, apkpackage.PackageRef{Name: rec.Name, Version: version, Arch: arch})
	if errors.Is(err, apkpackage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if rec.StorageKey != apkpackage.PoolKey(reg.ID, pkg.SHA256) {
		return false, nil
	}
	repos, err := h.Store.ListRepos(ctx, reg.TenantID, reg.ID)
	if err != nil {
		return false, err
	}
	for _, repo := range repos {
		if pkg.Arch != noArch && repo.Arch != pkg.Arch {
			continue
		}
		listed, err := h.Store.GetListedPackage(ctx, reg.TenantID, reg.ID, repo.RepoRef, pkg.Name, pkg.Version)
		if errors.Is(err, apkpackage.ErrNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		if listed.ID != pkg.ID {
			continue
		}
		_, err = h.Store.ActiveSnapshot(ctx, reg.TenantID, reg.ID, repo.RepoRef)
		if errors.Is(err, apkpackage.ErrNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}
