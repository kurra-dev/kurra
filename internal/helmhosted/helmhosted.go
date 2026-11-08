// Package helmhosted serves the Helm registries of kind hosted: kurra is the
// origin of the charts pushed or uploaded to them. A chart is an OCI artifact
// in the hosted OCI engine (internal/ociregistry, served by internal/ocihosted
// on the registry's hostname, where `helm push` and `helm pull oci://` work),
// and the same charts are listed by a classic chart repository at
// /helm/<slug>/ (`helm repo add`, index.yaml, ChartMuseum-style upload), built
// from the engine's live tags.
//
// Helm's rules sit on top of the engine as a manifest gate: a chart's name is
// the last component of its repository, versions are semantic versions, a
// published version is immutable (pushing the same chart again is accepted,
// different content is refused), a removed version stays removed, a chart
// name lives in one repository of the registry, and a provenance file once
// published cannot be dropped. A provenance file is checked against the keys
// registered on the registry, under its signature policy.
package helmhosted

import (
	"context"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/hosteddoc"
	"github.com/kurra-dev/kurra/internal/ocihosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociwire"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// DefaultMaxChartBytes is the largest chart archive accepted when Config does
// not set a limit.
const DefaultMaxChartBytes int64 = 100 << 20

// Config wires a Handler. Meta, Charts, Tombstones, Storage and Reservations
// are required.
type Config struct {
	// Meta is the OCI engine's metadata store.
	Meta ociregistry.MetaStore
	// Charts holds the chart metadata and the chart-name bindings.
	Charts Store
	// Tombstones records removed chart versions, which cannot be published
	// again.
	Tombstones tombstones.Store
	// Storage opens a tenant's blob store.
	Storage func(ctx context.Context, tenantID string) (storage.Store, error)
	// Governance audits publishes, removals and refused writes and meters
	// downloads. Nil skips both.
	Governance hosted.Governance
	// Reservations and EverHosted are the namespace rules of ocihosted: strict
	// mode against a registry's reserved chart-name prefixes and the
	// ever-hosted record of chart names.
	Reservations reservations.Store
	EverHosted   ocihosted.EverHostedRecorder
	// Registries finds a registry by id, for the admin routes.
	Registries RegistryLookup
	// MaxChartBytes bounds a chart archive or provenance file, in a push and
	// an upload; DefaultMaxChartBytes when not positive.
	MaxChartBytes int64
	// Gateway supplies the read policy (disabled ecosystems, manual
	// governance overrides) and redirect delivery for OCI chart pulls. nil
	// serves every read and never redirects.
	Gateway *cache.Gateway
	// SigningKeys supplies the public keys a registry's provenance files are
	// checked against. Nil means none are registered anywhere.
	SigningKeys signingkeys.Store
	// Published, when set, hears of every chart manifest pushed under a tag
	// through the registry's OCI endpoint or uploaded, once it is stored.
	Published func(ctx context.Context, p ocihosted.Publication)
}

// Handler serves hosted Helm registries. It implements api.HelmHosted.
type Handler struct {
	cfg Config
	oci *ocihosted.Handler
	// docs holds each registry's classic index.yaml.
	docs hosteddoc.Cache[*classicIndex]
}

var (
	_ api.HelmHosted                = (*Handler)(nil)
	_ reservations.PurgeChecker     = (*Handler)(nil)
	_ reservations.HostedNameFinder = (*Handler)(nil)
)

// New returns a Handler ready to serve.
func New(cfg Config) *Handler {
	if cfg.MaxChartBytes <= 0 {
		cfg.MaxChartBytes = DefaultMaxChartBytes
	}
	h := &Handler{cfg: cfg}
	h.oci = ocihosted.New(ocihosted.Handler{
		Ecosystem:        ecosystem.Helm,
		PushPermission:   rbac.PermissionHelmPublish,
		DeletePermission: rbac.PermissionHelmDelete,
		NameOf:           path.Base,
		Noun:             "chart",
		Meta:             cfg.Meta,
		Storage:          cfg.Storage,
		Governance:       cfg.Governance,
		Reservations:     cfg.Reservations,
		EverHosted:       cfg.EverHosted,
		Names:            cfg.Charts,
		MaxBlobBytes:     cfg.MaxChartBytes,
		MaxManifestBytes: 1 << 20,
		Gateway:          cfg.Gateway,
		Published:        cfg.Published,
		ReadVersions:     h.readVersions,
		Customize: func(reg registries.Registry, c *ociregistry.Config) {
			c.Gate = &gate{h: h, reg: reg}
			c.TagDeleteRemoves = true
			c.NoDigestTombstones = true
		},
	})
	return h
}

// readVersions names the chart versions a read of the registry is of, so a
// block on a version refuses a pull by digest as it refuses one by tag: a tag
// is its version (an underscore standing for a plus), a manifest by digest the
// version recorded for it, and a blob the versions whose chart archive or
// provenance file it is.
func (h *Handler) readVersions(ctx context.Context, reg registries.Registry, t ociwire.Target) ([]string, error) {
	switch {
	case t.Ref == "" || !t.Manifest && !t.Blob:
		return nil, nil
	case !strings.Contains(t.Ref, ":"):
		return []string{strings.ReplaceAll(t.Ref, "_", "+")}, nil
	case t.Manifest:
		v, ok, err := h.cfg.Charts.ByManifest(ctx, reg.TenantID, reg.ID, t.Name, t.Ref)
		if err != nil || !ok {
			return nil, err
		}
		return []string{v.Version}, nil
	}
	pushes, err := h.cfg.Charts.ByContent(ctx, reg.TenantID, reg.ID, t.Name, t.Ref)
	if err != nil {
		return nil, err
	}
	versions := make([]string, 0, len(pushes))
	for _, v := range pushes {
		if !slices.Contains(versions, v.Version) {
			versions = append(versions, v.Version)
		}
	}
	return versions, nil
}

// Governed reports whether the handler was built with a Governance.
func (h *Handler) Governed() bool { return h.cfg.Governance != nil }

// Serve answers the OCI request of a hosted Helm registry on its hostname.
func (h *Handler) Serve(c *gin.Context, reg registries.Registry) { h.oci.Serve(c, reg) }

// AllVersionsPurged implements reservations.PurgeChecker.
func (h *Handler) AllVersionsPurged(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	return h.oci.AllVersionsPurged(ctx, tenantID, ecosystem, name)
}

// FindHostedName implements reservations.HostedNameFinder.
func (h *Handler) FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	return h.oci.FindHostedName(ctx, scope, tenantID, globs, excludeRegistryID)
}

// statusOf maps an engine error to the status a REST client is answered with.
func statusOf(err error) (status int, message string, ok bool) {
	re, isRegistry := ociregistry.AsError(err)
	if !isRegistry {
		return http.StatusInternalServerError, "", false
	}
	switch {
	case re.Status == http.StatusConflict || re.Status == http.StatusForbidden || re.Status == http.StatusRequestEntityTooLarge || re.Status == http.StatusNotFound:
		return re.Status, re.Message, true
	case re.Status >= http.StatusInternalServerError:
		return http.StatusInternalServerError, "", false
	}
	return http.StatusUnprocessableEntity, re.Message, true
}
