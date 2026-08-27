// Package registry defines Adapter, the per-ecosystem upstream-fetch
// contract, and Manager, which routes to the right one. See
// the architecture doc for how this fits into the request flow.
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
