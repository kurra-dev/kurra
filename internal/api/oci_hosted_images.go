package api

import (
	"context"
	"log/slog"
	"strings"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry/helmrepo"
)

// ociReads is what the OCI image endpoints read: a mirror's recorded
// bookkeeping (ociimage.Store) or, for a package published to a hosted
// registry, what that registry holds.
type ociReads interface {
	ListTags(ctx context.Context, tenantID, ecosystem, name string, filter ociimage.TagListFilter) (ociimage.TagPage, error)
	GetManifest(ctx context.Context, tenantID, ecosystem, name, digest string) ([]ociimage.ManifestEntry, error)
	GetImageHistory(ctx context.Context, tenantID, ecosystem, name, configDigest string) ([]ociimage.HistoryEntry, error)
	GetChartMetadata(ctx context.Context, tenantID, ecosystem, name, configDigest string) (ociimage.ChartMetadata, bool, error)
}

// ociReadsFor returns where the endpoints read the package of ecosystem from,
// and the ecosystem to ask it about. The package detail names a hosted package
// by its catalog id (docker-published); nil means there is nothing to read from
// and the endpoint answers empty.
func ociReadsFor(deps Deps, ecosystem string) (ociReads, string) {
	base, hosted := catalog.SplitEcosystem(ecosystem)
	if !hosted {
		if deps.OCIImages == nil {
			return nil, ecosystem
		}
		return deps.OCIImages, ecosystem
	}
	if deps.OCIHostedImages == nil || (base != string(registries.Docker) && base != string(registries.Helm)) {
		return nil, base
	}
	return hostedOCIReads{deps.OCIHostedImages}, base
}

// hostedOCIFile maps the file the OCI detail asks for, a manifest by digest
// with no version as a mirror's rows are named, to the catalog row of the tag
// or chart version that points at it: a hosted registry's rows are named by
// tag. Anything else is returned as given.
func hostedOCIFile(ctx context.Context, deps Deps, tenantID, ecosystem, name, version, path string) (string, string) {
	base, hosted := catalog.SplitEcosystem(ecosystem)
	digest, isManifest := strings.CutPrefix(path, "manifests/")
	if !hosted || version != "" || !isManifest || deps.OCIHostedImages == nil || (base != string(registries.Docker) && base != string(registries.Helm)) {
		return version, path
	}
	tags, err := deps.OCIHostedImages.TagsOf(ctx, tenantID, base, name, digest)
	if err != nil {
		slog.WarnContext(ctx, "finding the tags of a hosted manifest failed", "ecosystem", ecosystem, "name", name, "err", err)
		return version, path
	}
	if len(tags) == 0 {
		return version, path
	}
	if base == string(registries.Helm) {
		// A chart's tag is its version with the plus sign written as an
		// underscore, which a semantic version cannot otherwise contain.
		v := strings.ReplaceAll(tags[0], "_", "+")
		return v, helmrepo.ChartFile(name, v)
	}
	return tags[0], "manifests/" + tags[0]
}

// hostedOCIReads reads the structure of an image or chart from the hosted
// registry that holds it.
type hostedOCIReads struct{ src ociimage.HostedSource }

func (h hostedOCIReads) ListTags(ctx context.Context, tenantID, ecosystem, name string, filter ociimage.TagListFilter) (ociimage.TagPage, error) {
	return h.src.ListTags(ctx, tenantID, ecosystem, name, filter)
}

func (h hostedOCIReads) GetManifest(ctx context.Context, tenantID, ecosystem, name, digest string) ([]ociimage.ManifestEntry, error) {
	body, found, err := h.src.ManifestBody(ctx, tenantID, ecosystem, name, digest)
	if err != nil || !found {
		return nil, err
	}
	entries, _ := parseOCIManifestEntries(body)
	return entries, nil
}

func (h hostedOCIReads) GetImageHistory(ctx context.Context, tenantID, ecosystem, name, configDigest string) ([]ociimage.HistoryEntry, error) {
	body, found, err := h.src.BlobBody(ctx, tenantID, ecosystem, name, configDigest, ociMaxConfigBytesForHistory)
	if err != nil || !found {
		return nil, err
	}
	entries, _ := parseOCIImageHistory(body)
	return entries, nil
}

func (h hostedOCIReads) GetChartMetadata(ctx context.Context, tenantID, ecosystem, name, configDigest string) (ociimage.ChartMetadata, bool, error) {
	body, found, err := h.src.BlobBody(ctx, tenantID, ecosystem, name, configDigest, ociMaxConfigBytesForHistory)
	if err != nil || !found {
		return ociimage.ChartMetadata{}, false, err
	}
	meta, ok := parseHelmChartMetadata(body)
	return meta, ok, nil
}
