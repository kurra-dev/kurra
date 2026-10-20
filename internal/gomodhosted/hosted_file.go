package gomodhosted

import (
	"context"
	"errors"

	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/gomodpath"
	"github.com/kurra-dev/kurra/internal/registries"
)

// HostedFileServed reports whether reg serves the module zip rec names: only
// a ready version's zip, at the key its content digest gives, as ServeContent
// serves it.
func (e *Handler) HostedFileServed(ctx context.Context, reg registries.Registry, rec catalog.Record) (bool, error) {
	if rec.Path != "zip" || rec.Name == "" || module.CanonicalVersion(rec.Version) != rec.Version {
		return false, nil
	}
	// The store is keyed by the escaped path; a record names the module by its
	// own path, or (an older record) by the escaped one.
	v, err := e.Store.GetVersion(ctx, reg.TenantID, reg.ID, gomodpath.Escape(gomodpath.Canonical(rec.Name)), rec.Version)
	if errors.Is(err, gomodpackage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return rec.StorageKey == gomodpackage.BlobKey(reg.ID, v.ContentDigest), nil
}
