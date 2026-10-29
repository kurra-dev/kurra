package terraformhosted

import (
	"context"
	"errors"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
	tfregistry "github.com/kurra-dev/kurra/internal/registry/terraform"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// HostedFileServed reports whether reg serves the file rec names: only a ready
// version's module archive, or its provider's platform zip, SHA256SUMS or
// signature, at the key its content digest gives, as the archive and file
// routes serve them.
func (e *Handler) HostedFileServed(ctx context.Context, reg registries.Registry, rec catalog.Record) (bool, error) {
	if namespace, name, system, ok := tfregistry.ParseModuleName(rec.Name); ok {
		key, err := terraformpackage.VersionKey(rec.Version)
		if err != nil {
			return false, nil
		}
		v, err := e.Store.GetVersion(ctx, reg.TenantID, reg.ID, namespace, name, system, key)
		if errors.Is(err, terraformpackage.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return catalogFilesInclude(moduleFiles(reg, namespace, name, system, v), rec), nil
	}
	if namespace, typ, ok := tfregistry.ParseProviderName(rec.Name); ok {
		if e.Providers == nil {
			return false, nil
		}
		key, err := terraformpackage.VersionKey(rec.Version)
		if err != nil {
			return false, nil
		}
		v, err := e.Providers.GetProviderVersion(ctx, reg.TenantID, reg.ID, namespace, typ, key)
		if errors.Is(err, terraformpackage.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return catalogFilesInclude(providerFiles(reg, namespace, typ, v), rec), nil
	}
	return false, nil
}

// catalogFilesInclude reports whether rec is one of files: the same version,
// path and storage key.
func catalogFilesInclude(files []catalogFile, rec catalog.Record) bool {
	for _, f := range files {
		if f.art.Version == rec.Version && f.art.Path == rec.Path && f.art.StorageKey == rec.StorageKey {
			return true
		}
	}
	return false
}
