package helmhosted

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ocihosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// gate is the ociregistry.ManifestGate of a hosted Helm registry. One is
// built with each engine, and an engine serves one request, so the push a
// check accepted is still the one the store hook hears about.
type gate struct {
	h   *Handler
	reg registries.Registry

	pending *Version
	// recorded is the push ReserveManifest recorded, for ManifestStored to file
	// in the catalog once its manifest is stored.
	recorded *Version
	// tagged is the push whose tag is moving, recorded now or before.
	tagged *Version
}

var (
	_ ociregistry.ManifestGate     = (*gate)(nil)
	_ ociregistry.ManifestReadGate = (*gate)(nil)
)

type descJSON struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
}

type manifestJSON struct {
	ArtifactType string     `json:"artifactType"`
	Config       *descJSON  `json:"config"`
	Layers       []descJSON `json:"layers"`
	Subject      *descJSON  `json:"subject"`
}

// isMediaType reports whether got names want, ignoring case, surrounding space
// and parameters.
func isMediaType(got, want string) bool {
	got, _, _ = strings.Cut(got, ";")
	return strings.EqualFold(strings.TrimSpace(got), want)
}

// chartShaped reports whether the manifest declares itself, in its artifact
// type, config or layers, to be Helm content.
func (m manifestJSON) chartShaped() bool {
	if isMediaType(m.ArtifactType, MediaTypeConfig) {
		return true
	}
	if m.Config != nil && isMediaType(m.Config.MediaType, MediaTypeConfig) {
		return true
	}
	for _, l := range m.Layers {
		if isMediaType(l.MediaType, MediaTypeChart) || isMediaType(l.MediaType, MediaTypeProv) {
			return true
		}
	}
	return false
}

func refuse(status int, code, format string, args ...any) error {
	return ociregistry.NewError(status, code, format, args...)
}

func invalidManifest(format string, args ...any) error {
	return refuse(http.StatusBadRequest, ociregistry.CodeManifestInvalid, format, args...)
}

func denied(format string, args ...any) error {
	return refuse(http.StatusConflict, ociregistry.CodeDenied, format, args...)
}

// readBounded reads a blob the push names, at most limit bytes. what names the
// blob in the refusal of one that is too large.
func readBounded(ctx context.Context, p ociregistry.ManifestPush, digest string, limit int64, what string) ([]byte, error) {
	rc, err := p.OpenBlob(ctx, digest)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	body, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, invalidManifest("%s is larger than %d bytes", what, limit)
	}
	return body, nil
}

// CheckManifest applies Helm's rules to a manifest push. A manifest with a
// subject is an artifact attached to another (a signature, say) and is held to
// checkReferrer; anything else must be a Helm chart.
func (g *gate) CheckManifest(ctx context.Context, p ociregistry.ManifestPush) error {
	g.pending = nil
	var m manifestJSON
	if err := json.Unmarshal(p.Body, &m); err != nil {
		return invalidManifest("the manifest is not valid JSON")
	}
	if m.Subject != nil {
		return g.checkReferrer(ctx, p, m)
	}
	if m.Config == nil || m.Config.MediaType != MediaTypeConfig {
		return invalidManifest("a Helm registry holds Helm charts: the manifest's config media type must be %s", MediaTypeConfig)
	}
	chart, prov, err := chartLayers(m.Layers)
	if err != nil {
		return err
	}

	body, err := readBounded(ctx, p, m.Config.Digest, maxConfigBytes, "the chart config")
	if err != nil {
		return err
	}
	md, err := parseConfig(body)
	if err != nil {
		return invalidManifest("%v", err)
	}
	if want := path.Base(p.Repo); md.Name != want {
		return invalidManifest("the chart is named %q but its repository is %q: the chart name must be the last component of the repository", md.Name, p.Repo)
	}
	key, err := VersionKey(md.Version)
	if err != nil {
		return invalidManifest("the chart version %q is not a semantic version", md.Version)
	}
	if p.Tag != "" && p.Tag != TagFor(md.Version) {
		return refuse(http.StatusBadRequest, ociregistry.CodeTagInvalid,
			"the tag %q must be the chart version %q, with a plus sign written as an underscore (%q)", p.Tag, md.Version, TagFor(md.Version))
	}
	if err := g.checkArchive(ctx, p, chart.Digest, md); err != nil {
		return err
	}
	sig, err := g.checkProvenance(ctx, p, md, chart, prov)
	if err != nil {
		return err
	}

	t, rs := g.reg.TenantID, g.reg.ID
	repo, bound, err := g.h.cfg.Charts.ChartRepo(ctx, t, rs, md.Name)
	if err != nil {
		return err
	}
	if bound && repo != p.Repo {
		return denied("the chart %q lives in the repository %q of this registry; a chart name has one repository", md.Name, repo)
	}
	removed, err := g.h.cfg.Tombstones.IsTombstoned(ctx, t, rs, ecosystem.Helm, md.Name, md.Version)
	if err != nil {
		return err
	}
	if removed {
		return denied("version %s of the chart %q was removed from this registry and cannot be published again until an administrator restores it", md.Version, md.Name)
	}
	existing, err := g.h.cfg.Charts.Versions(ctx, t, rs, md.Name, key)
	if err != nil {
		return err
	}
	for _, v := range existing {
		if v.ChartDigest != chart.Digest {
			return denied("version %s of the chart %q is already published with other content, and a published version cannot change", md.Version, md.Name)
		}
	}
	if prov == nil {
		for _, v := range existing {
			if v.ProvDigest != "" {
				return denied("provenance exists for the chart %q version %s: a push without it would drop it", md.Name, md.Version)
			}
		}
	}

	push := Version{
		TenantID: t, RegistryID: rs, Name: md.Name, Version: md.Version, VersionKey: key, Repo: p.Repo, Tag: p.Tag,
		ManifestDigest: p.Digest, ChartDigest: chart.Digest, ChartSize: chart.Size, Metadata: md.Raw, Signature: sig,
	}
	if prov != nil {
		push.ProvDigest = prov.Digest
	}
	g.pending = &push
	return nil
}

// checkReferrer applies the rules for an artifact attached to another one (a
// signature, SBOM or attestation): it is stored as-is, but it can never be, or
// pose as, a chart. A chart rule is never skipped because a subject is present.
func (g *gate) checkReferrer(ctx context.Context, p ociregistry.ManifestPush, m manifestJSON) error {
	switch {
	case p.Tag != "":
		return invalidManifest("a manifest with a subject is a referrer and must be pushed by digest, not under the tag %q", p.Tag)
	case p.MediaType != ociregistry.MediaTypeOCIManifest:
		return invalidManifest("a referrer must be an OCI image manifest")
	case m.chartShaped():
		return invalidManifest("a Helm chart cannot be a referrer: a manifest with a subject must not use the Helm config, chart or provenance media types")
	}
	scope := ociregistry.Scope{TenantID: g.reg.TenantID, RegistryID: g.reg.ID}
	if _, err := g.h.cfg.Meta.FindManifest(ctx, scope, p.Repo, m.Subject.Digest); err != nil {
		if errors.Is(err, ociregistry.ErrNotFound) {
			return invalidManifest("the subject %s is not a manifest of the repository %q", m.Subject.Digest, p.Repo)
		}
		return err
	}
	return nil
}

// unpublishedReadWindow is how long after a chart manifest is pushed by digest
// a token that may push can read it back before it is tagged, as Helm 4 does
// between its digest push and its tag.
const unpublishedReadWindow = 10 * time.Minute

// CheckManifestRead serves a chart manifest by digest only once the version it
// carries is recorded, so a push that never got its tag, or that was pushed
// beside a version before the version was removed, is not a way around the
// version's removal. The one exception is a token that may push reading a
// manifest pushed within unpublishedReadWindow whose version is not removed.
// Referrers carry no version and are served unless they declare themselves to
// be Helm content.
func (g *gate) CheckManifestRead(ctx context.Context, repo string, m ociregistry.Manifest) error {
	if m.SubjectDigest != "" {
		if isMediaType(m.ArtifactType, MediaTypeConfig) {
			return ociregistry.ErrNotFound
		}
		return nil
	}
	_, recorded, err := g.h.cfg.Charts.ByManifest(ctx, g.reg.TenantID, g.reg.ID, repo, m.Digest)
	if err != nil {
		return err
	}
	if recorded {
		return nil
	}
	if !ocihosted.MayPublish(ctx) || time.Since(m.CreatedAt) > unpublishedReadWindow {
		return ociregistry.ErrNotFound
	}
	md, err := g.unpublishedChart(ctx, repo, m)
	if err != nil {
		return err
	}
	removed, err := g.h.cfg.Tombstones.IsTombstoned(ctx, g.reg.TenantID, g.reg.ID, ecosystem.Helm, md.Name, md.Version)
	if err != nil {
		return err
	}
	if removed {
		return ociregistry.ErrNotFound
	}
	return nil
}

// unpublishedChart reads the chart metadata an unrecorded manifest carries.
// Anything that is not a readable chart is ErrNotFound.
func (g *gate) unpublishedChart(ctx context.Context, repo string, m ociregistry.Manifest) (Metadata, error) {
	store, err := g.h.cfg.Storage(ctx, g.reg.TenantID)
	if err != nil {
		return Metadata{}, err
	}
	blobs := ociregistry.NewBlobStore(store)
	read := func(key string) ([]byte, error) {
		rc, err := blobs.Get(ctx, key, 0, maxConfigBytes+1)
		if errors.Is(err, storage.ErrNotFound) {
			return nil, ociregistry.ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		defer func() { _ = rc.Close() }()
		return io.ReadAll(rc)
	}
	body, err := read(m.StorageKey)
	if err != nil {
		return Metadata{}, err
	}
	var mj manifestJSON
	if json.Unmarshal(body, &mj) != nil || mj.Config == nil || mj.Config.MediaType != MediaTypeConfig {
		return Metadata{}, ociregistry.ErrNotFound
	}
	scope := ociregistry.Scope{TenantID: g.reg.TenantID, RegistryID: g.reg.ID}
	blob, err := g.h.cfg.Meta.FindBlob(ctx, scope, repo, mj.Config.Digest)
	if err != nil {
		return Metadata{}, err
	}
	config, err := read(blob.StorageKey)
	if err != nil {
		return Metadata{}, err
	}
	md, err := parseConfig(config)
	if err != nil {
		return Metadata{}, ociregistry.ErrNotFound
	}
	return md, nil
}

// FilterTags leaves the chart versions the governance blocklist blocks out of
// a tag listing, as the classic index does, so a version range never selects
// one; pulling it is still refused. A blocklist that cannot answer leaves the
// listing as it is.
func (g *gate) FilterTags(ctx context.Context, repo string, tags []string) ([]string, error) {
	if !g.h.cfg.Gateway.HasBlocklist() {
		return tags, nil
	}
	blocks, err := g.h.cfg.Gateway.HostedBlocks(ctx, ocihosted.PrincipalOf(ctx), string(ecosystem.Helm), true)
	if err != nil {
		slog.WarnContext(ctx, "helm tags: the blocklist could not judge the charts; listing every tag", "registry_id", g.reg.ID, "err", err)
		return tags, nil
	}
	if blocks == nil {
		return tags, nil
	}
	name := path.Base(repo)
	out := tags[:0:0]
	for _, t := range tags {
		if _, blocked := blocks.Blocked(name, strings.ReplaceAll(t, "_", "+")); !blocked {
			out = append(out, t)
		}
	}
	return out, nil
}

// chartLayers picks the chart archive and the optional provenance file out of
// a chart manifest's layers.
func chartLayers(layers []descJSON) (chart descJSON, prov *descJSON, err error) {
	found := false
	for i, l := range layers {
		switch l.MediaType {
		case MediaTypeChart:
			if found {
				return chart, nil, invalidManifest("a chart has exactly one %s layer", MediaTypeChart)
			}
			chart, found = l, true
		case MediaTypeProv:
			if prov != nil {
				return chart, nil, invalidManifest("a chart has at most one %s layer", MediaTypeProv)
			}
			prov = &layers[i]
		default:
			return chart, nil, invalidManifest("a chart has no layer of media type %q", l.MediaType)
		}
	}
	if !found {
		return chart, nil, invalidManifest("the manifest has no %s layer", MediaTypeChart)
	}
	return chart, prov, nil
}

// checkArchive compares the Chart.yaml inside the chart archive with the
// config the push declares: a client that is not Helm could push a config that
// disagrees with the chart it carries.
func (g *gate) checkArchive(ctx context.Context, p ociregistry.ManifestPush, digest string, declared Metadata) error {
	rc, err := p.OpenBlob(ctx, digest)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	inner, err := ParseArchive(rc)
	switch {
	case errors.Is(err, ErrNoChartYAML):
		return invalidManifest("the chart archive has no Chart.yaml")
	case err != nil:
		return invalidManifest("the chart layer is not a Helm chart archive: %v", err)
	}
	if inner.Name != declared.Name || inner.Version != declared.Version {
		return invalidManifest("the chart archive holds %s %s but its config declares %s %s", inner.Name, inner.Version, declared.Name, declared.Version)
	}
	return nil
}

// ReserveManifest records an accepted chart push before its version tag moves.
// Two clients publishing the first push of a chart name or version at the same
// moment both pass CheckManifest; the store serialises their claims and the
// later one is refused here, while the tag still points where it did, so the
// tag only ever names a manifest that is recorded. A digest push alone records
// nothing: the version is not published until it has its tag, so a push that
// never gets that far leaves no claim on the version. If storing the manifest
// then fails, the claim is given back.
func (g *gate) ReserveManifest(ctx context.Context, p ociregistry.ManifestPush) (func(), error) {
	v := g.pending
	g.pending = nil
	if v == nil || p.Tag == "" {
		return nil, nil
	}
	_, already, err := g.h.cfg.Charts.ByManifest(ctx, v.TenantID, v.RegistryID, v.Repo, v.ManifestDigest)
	if err != nil {
		return nil, err
	}
	switch err := g.h.cfg.Charts.Record(ctx, *v); {
	case errors.Is(err, ErrVersionConflict):
		return nil, denied("version %s of the chart %q is already published with other content, and a published version cannot change", v.Version, v.Name)
	case errors.Is(err, ErrRepoBound):
		return nil, denied("the chart %q lives in another repository of this registry; a chart name has one repository", v.Name)
	case errors.Is(err, ErrVersionRemoved):
		return nil, denied("version %s of the chart %q was removed from this registry and cannot be published again until an administrator restores it", v.Version, v.Name)
	case err != nil:
		return nil, err
	}
	g.tagged = v
	if already {
		return nil, nil
	}
	g.recorded = v
	return func() {
		g.recorded = nil
		if err := g.h.cfg.Charts.Forget(context.WithoutCancel(ctx), *v); err != nil {
			slog.ErrorContext(ctx, "helm push: giving back the claim on a chart version failed", "name", v.Name, "version", v.Version,
				"registry_id", g.reg.ID, "err", err)
		}
	}, nil
}

// ManifestStored files the chart version in the catalog. The push itself was
// recorded by ReserveManifest, before the tag moved.
func (g *gate) ManifestStored(ctx context.Context, _ ociregistry.ManifestPush) {
	v, tagged := g.recorded, g.tagged
	g.recorded, g.tagged = nil, nil
	// A removal can tombstone the version between this push's record and its
	// tag move, which also brings a removed manifest back; the manifest is
	// removed again so the removal holds.
	if tagged != nil {
		removed, err := g.h.cfg.Tombstones.IsTombstoned(ctx, g.reg.TenantID, g.reg.ID, ecosystem.Helm, tagged.Name, tagged.Version)
		if err != nil {
			slog.ErrorContext(ctx, "helm push: checking the version tombstone failed", "name", tagged.Name, "version", tagged.Version, "registry_id", g.reg.ID, "err", err)
		}
		if removed {
			scope := ociregistry.Scope{TenantID: g.reg.TenantID, RegistryID: g.reg.ID}
			removal := ociregistry.Removal{By: ociregistry.ActorFrom(ctx), Reason: "pushed while the version was being removed", Now: time.Now().UTC(), Cleanup: true}
			if err := g.h.cfg.Meta.RemoveManifest(ctx, scope, tagged.Repo, tagged.ManifestDigest, removal); err != nil && !errors.Is(err, ociregistry.ErrNotFound) {
				slog.ErrorContext(ctx, "helm push: removing a push of a removed version failed", "name", tagged.Name, "version", tagged.Version, "registry_id", g.reg.ID, "err", err)
			}
			g.h.uncatalogChart(ctx, *tagged)
			return
		}
	}
	if v != nil {
		g.h.catalogChart(ctx, *v)
	}
}

// ManifestRemoved hears that a DELETE request removed a manifest. A chart
// version has no tags of its own to remove: removing its manifest removes the
// version, with every other manifest the version was pushed as, and writes the
// version tombstone.
func (g *gate) ManifestRemoved(ctx context.Context, repo, digest string) {
	v, ok, err := g.h.cfg.Charts.ByManifest(ctx, g.reg.TenantID, g.reg.ID, repo, digest)
	if err != nil || !ok {
		if err != nil {
			slog.ErrorContext(ctx, "helm delete: looking up the chart failed", "registry_id", g.reg.ID, "err", err)
		}
		return
	}
	g.h.uncatalogChart(ctx, v)
	// Tombstoned before the other pushes are read, as removeVersion does.
	if _, _, err := g.h.cfg.Tombstones.Add(ctx, g.reg.TenantID, g.reg.ID, ecosystem.Helm, v.Name, v.Version,
		tombstones.KindRemoved, "removed with a registry DELETE request", ociregistry.ActorFrom(ctx)); err != nil {
		slog.ErrorContext(ctx, "helm delete: writing the version tombstone failed", "name", v.Name, "version", v.Version,
			"registry_id", g.reg.ID, "err", err)
	}
	if err := g.h.removeOthers(ctx, g.reg, v, ociregistry.ActorFrom(ctx), "removed with a registry DELETE request"); err != nil {
		slog.ErrorContext(ctx, "helm delete: removing the other manifests of the chart version failed", "name", v.Name, "version", v.Version,
			"registry_id", g.reg.ID, "err", err)
	}
}

// removeOthers removes the manifests a chart version was pushed as, other than
// the one in v, ignoring those that are already gone.
func (h *Handler) removeOthers(ctx context.Context, reg registries.Registry, v Version, by, reason string) error {
	all, err := h.cfg.Charts.Versions(ctx, reg.TenantID, reg.ID, v.Name, v.VersionKey)
	if err != nil {
		return err
	}
	scope := ociregistry.Scope{TenantID: reg.TenantID, RegistryID: reg.ID}
	var errs []error
	for _, o := range all {
		if o.Repo == v.Repo && o.ManifestDigest == v.ManifestDigest {
			continue
		}
		// No digest tombstone: the version tombstone covers every manifest of it.
		err := h.cfg.Meta.RemoveManifest(ctx, scope, o.Repo, o.ManifestDigest, ociregistry.Removal{By: by, Reason: reason, Now: time.Now().UTC(), Cleanup: true})
		if err != nil && !errors.Is(err, ociregistry.ErrNotFound) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
