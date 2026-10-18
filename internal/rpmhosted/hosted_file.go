package rpmhosted

import (
	"context"
	"errors"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

// HostedFileServed reports whether reg serves the .rpm rec names: only a ready
// package, at the key its content digest gives, as servePackage serves it. The
// catalog row carries "version-release.arch" in Version.
func (h *Handler) HostedFileServed(ctx context.Context, reg registries.Registry, rec catalog.Record) (bool, error) {
	if rec.Path != "rpm" || rec.Name == "" || rec.Version == "" {
		return false, nil
	}
	name, version, release, arch, ok := parsePackageFilename(rec.Name + "-" + rec.Version + ".rpm")
	if !ok || name != rec.Name {
		return false, nil
	}
	pkg, err := h.Store.GetReady(ctx, reg.TenantID, reg.ID, name, version, release, arch)
	if errors.Is(err, rpmpackage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return rec.StorageKey == rpmpackage.BlobKey(reg.ID, pkg.ContentDigest), nil
}
