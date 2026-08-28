// Package gomod is a registry.Adapter for a specific module version's
// content (proxy.golang.org). @latest and @v/list are mutable — new
// versions get published — and are handled live in internal/api's gomod.go
// instead; only .info/.mod/.zip for an already-known version are immutable
// per the GOPROXY protocol (https://go.dev/ref/mod#goproxy-protocol) and
// safe to cache here.
package gomod

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/therealgambo/cachegate/internal/registry"
)

const defaultUpstream = "https://proxy.golang.org"

// Adapter fetches a module version's .info/.mod/.zip content from an
// upstream Go module proxy.
type Adapter struct {
	Upstream string
	Client   *http.Client
}

// New returns an Adapter pointed at the public Go module proxy.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, Client: http.DefaultClient}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "go" }

// Fetch implements registry.Adapter. art.Name is the module path, already
// escaped by the go tool (uppercase letters as "!"+lowercase) — passed
// through as-is, never re-escaped. art.Path is one of "info", "mod", "zip".
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching a
// tenant-supplied credential instead of fetching anonymously.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	url := fmt.Sprintf("%s/%s/@v/%s.%s", a.Upstream, art.Name, art.Version, art.Path)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("gomod: upstream fetch %s: status %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
)
