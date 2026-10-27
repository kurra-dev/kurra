package terraformhosted

import (
	"context"
	"io"
	"log/slog"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// A published version's files have catalog rows while the version is live:
// removing the version drops them, restoring it brings them back, and a purge
// drops whatever a removal left.

// catalogFile is one file of a version as the catalog lists it.
type catalogFile struct {
	art    registry.Artifact
	size   int64
	sha256 string
}

func moduleFiles(reg registries.Registry, namespace, name, system string, v terraformpackage.Version) []catalogFile {
	return []catalogFile{{moduleArtifact(reg, namespace, name, system, v.Version, v.ContentDigest), v.SizeBytes, v.ContentDigest}}
}

// providerFiles are the platform zips of v and its SHA256SUMS and signature.
// The signature's size is not kept (size 0 here).
func providerFiles(reg registries.Registry, namespace, typ string, v terraformpackage.ProviderVersion) []catalogFile {
	files := make([]catalogFile, 0, len(v.Packages)+2)
	for _, p := range v.Packages {
		files = append(files, catalogFile{providerArtifact(reg, namespace, typ, v.Version, p.Filename, p.OS+"_"+p.Arch, p.SHA256), p.SizeBytes, p.SHA256})
	}
	return append(files,
		catalogFile{providerArtifact(reg, namespace, typ, v.Version, "SHA256SUMS", "", v.ShasumsDigest), v.ShasumsSize, v.ShasumsDigest},
		catalogFile{providerArtifact(reg, namespace, typ, v.Version, "SHA256SUMS.sig", "", v.SignatureDigest), 0, v.SignatureDigest},
	)
}

// uncatalog drops the catalog rows of files. Best-effort, like recording them.
func (e *Handler) uncatalog(ctx context.Context, reg registries.Registry, files []catalogFile) {
	for _, f := range files {
		e.Gateway.ForgetHostedFile(ctx, reg.TenantID, reg.ID, f.art)
	}
}

// catalog files the rows of files again, for a restored version.
func (e *Handler) catalog(ctx context.Context, reg registries.Registry, files []catalogFile) {
	for _, f := range files {
		size := f.size
		if size == 0 {
			size = e.objectSize(ctx, reg, f.art)
		}
		e.Gateway.RecordHostedFile(ctx, reg.TenantID, f.art.StorageKey, f.art, size, f.sha256)
	}
}

// objectSize is the size of the stored object of art, 0 when it cannot be read.
func (e *Handler) objectSize(ctx context.Context, reg registries.Registry, art registry.Artifact) int64 {
	rc, err := e.Gateway.GetDirect(ctx, auth.Principal{TenantID: reg.TenantID}, art)
	if err != nil {
		slog.WarnContext(ctx, "terraform hosted: sizing a file for the catalog failed", "name", art.Name, "path", art.Path, "err", err)
		return 0
	}
	defer func() { _ = rc.Close() }()
	n, _ := io.Copy(io.Discard, rc)
	return n
}

func (e *Handler) uncatalogModules(ctx context.Context, reg registries.Registry, namespace, name, system string, versions []terraformpackage.Version) {
	for _, v := range versions {
		e.uncatalog(ctx, reg, moduleFiles(reg, namespace, name, system, v))
	}
}

func (e *Handler) uncatalogProviders(ctx context.Context, reg registries.Registry, namespace, typ string, versions []terraformpackage.ProviderVersion) {
	for _, v := range versions {
		e.uncatalog(ctx, reg, providerFiles(reg, namespace, typ, v))
	}
}
