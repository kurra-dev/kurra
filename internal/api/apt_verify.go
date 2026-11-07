package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	aptregistry "github.com/kurra-dev/kurra/internal/registry/apt"
)

// A package's path does not say which suite lists it, so a mirror verifies a
// package against the suites it has served a Release file or index for. apt
// reads those before it downloads anything, so they are known by the time a
// package is asked for; after a restart, or on another replica, they are not
// until a client updates again, and the package is judged then.

// Bounds on what is remembered: suites per registry, registries, and how long
// a sighting counts.
const (
	aptSuitesPerRegistry  = 64
	aptSightingRegistries = 4096
	aptSightingTTL        = 7 * 24 * time.Hour
)

type aptSightings struct {
	mu   sync.Mutex
	seen map[string]map[string]time.Time // registry id -> release dir -> last served
}

var aptSuiteSightings = &aptSightings{seen: map[string]map[string]time.Time{}}

// note records that registryID served a file of the Release directory dir.
func (s *aptSightings) note(registryID, dir string) {
	if registryID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.seen[registryID]
	if m == nil {
		if len(s.seen) >= aptSightingRegistries {
			return
		}
		m = map[string]time.Time{}
		s.seen[registryID] = m
	}
	if _, known := m[dir]; !known && len(m) >= aptSuitesPerRegistry {
		return
	}
	m[dir] = time.Now()
}

// list returns the Release directories registryID has served recently.
func (s *aptSightings) list(registryID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().Add(-aptSightingTTL)
	var out []string
	for dir, at := range s.seen[registryID] {
		if at.After(cutoff) {
			out = append(out, dir)
		}
	}
	sort.Strings(out)
	return out
}

// aptNoteServed records the suite a metadata file served by reg belongs to.
func aptNoteServed(reg string, p string) {
	if aptregistry.IsTrustRoot(p) || aptregistry.IsPackagesIndex(p) {
		aptSuiteSightings.note(reg, aptregistry.ReleaseDir(p))
	}
}

// bindAptVerification gives adapter what it needs to verify a package of reg:
// the keys registered on the mirror, a way to read its signed metadata through
// the gateway as principal, and the suites served so far.
func bindAptVerification(deps Deps, principal auth.Principal, reg registries.Registry, adapter *aptregistry.Adapter) {
	adapter.Keys = mirrorKeyProvider(deps, reg)
	adapter.Suites = aptSuiteSightings.list(reg.ID)
	if deps.Gateway == nil {
		return
	}
	adapter.Metadata = func(ctx context.Context, p string) ([]byte, bool, error) {
		if sum256, sum512, ok := aptregistry.VerifiableByHash(p); ok && aptregistry.Classify(p) == aptregistry.KindByHash {
			return aptCachedByHash(ctx, deps, principal, reg, adapter, p, sum256, sum512)
		}
		res, err := deps.Gateway.FetchMetadataLiveThrottled(ctx, principal, aptMirrorArtifact(reg, "", "", p), adapter)
		if err != nil {
			return nil, false, err
		}
		switch res.StatusCode {
		case http.StatusOK:
			return res.Body, true, nil
		case http.StatusNotFound, http.StatusGone:
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("apt: %s answered %d", p, res.StatusCode)
	}
}

// aptCachedByHash reads a by-hash index through the cache that serves it to
// clients, so the check and the client share one upstream fetch.
func aptCachedByHash(ctx context.Context, deps Deps, principal auth.Principal, reg registries.Registry, adapter *aptregistry.Adapter, p, sum256, sum512 string) ([]byte, bool, error) {
	art := aptMirrorArtifact(reg, "", "", p)
	art.ExpectedSHA256, art.ExpectedSHA512 = sum256, sum512
	rc, _, err := deps.Gateway.FetchWithAdapter(ctx, principal, art, adapter)
	var upstream *registry.ErrUpstreamStatus
	if errors.As(err, &upstream) && (upstream.StatusCode == http.StatusNotFound || upstream.StatusCode == http.StatusGone) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rc.Close() }()
	limit := adapter.MaxMetadataBytes
	if limit <= 0 {
		limit = aptregistry.DefaultMaxMetadataBytes
	}
	body, err := registry.ReadAllBounded(rc, -1, limit)
	if err != nil {
		return nil, false, err
	}
	return body, true, nil
}
