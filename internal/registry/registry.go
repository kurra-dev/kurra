// Package registry defines the pull-through cache contract implemented by
// each package-ecosystem adapter (internal/registry/npm, .../pypi,
// .../maven, .../docker, ...) and a Manager that routes incoming requests
// to the right one.
//
// The intended request path for a package fetch is:
//
//  1. api layer resolves the ecosystem + artifact path from the URL and
//     calls Manager.Adapter(ecosystem).
//  2. Adapter checks storage.Store for a cached copy; on a miss it fetches
//     from the upstream registry, streams the artifact through scan.Scanner
//     and policy.Evaluator, and writes it to storage.Store before serving.
//  3. audit.Logger records the fetch (who, what, verdict) regardless of
//     whether it was a cache hit or a fresh pull.
//
// Only the interfaces and the npm adapter skeleton exist so far; every other
// ecosystem should follow the same shape.
package registry

import (
	"context"
	"fmt"
	"io"
)

// Artifact identifies a single fetchable object within an ecosystem, e.g.
// an npm tarball or a Maven jar.
type Artifact struct {
	// Ecosystem is the adapter name, e.g. "npm", "pypi", "maven".
	Ecosystem string
	// Name is the package name (npm package, PyPI project, Maven
	// groupId:artifactId, ...).
	Name string
	// Version is the package version being requested.
	Version string
	// Path is the remaining upstream-specific path (filename, etc.).
	Path string
}

// CacheKey returns the storage key an Artifact should be cached under.
func (a Artifact) CacheKey() string {
	return fmt.Sprintf("%s/%s/%s/%s", a.Ecosystem, a.Name, a.Version, a.Path)
}

// Adapter fetches artifacts from a single upstream package ecosystem.
type Adapter interface {
	// Name returns the ecosystem identifier this adapter serves, e.g. "npm".
	Name() string

	// Fetch retrieves an artifact from the upstream registry. Implementations
	// do not consult or populate the cache themselves — that's the caller's
	// job — they only know how to talk to upstream.
	Fetch(ctx context.Context, a Artifact) (io.ReadCloser, error)
}

// Manager routes requests to the adapter registered for an ecosystem.
type Manager struct {
	adapters map[string]Adapter
}

// NewManager returns an empty Manager; register adapters with Register.
func NewManager() *Manager {
	return &Manager{adapters: make(map[string]Adapter)}
}

// Register adds an adapter, keyed by its Name().
func (m *Manager) Register(a Adapter) {
	m.adapters[a.Name()] = a
}

// Adapter returns the adapter registered for ecosystem, or false if none is.
func (m *Manager) Adapter(ecosystem string) (Adapter, bool) {
	a, ok := m.adapters[ecosystem]
	return a, ok
}
