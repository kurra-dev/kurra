// Package terraform is a registry.Adapter for Terraform provider and module
// archives. Unlike npm/PyPI/NuGet, a provider or module's download location
// isn't derivable from its name/version — the provider registry protocol's
// download-metadata endpoint returns an opaque download_url (typically
// releases.hashicorp.com, but not required to be), and the module registry
// protocol's download endpoint returns an opaque go-getter source string in
// a response header. internal/api/terraform.go base64url-encodes that
// upstream URL into cachegate's own download route; this adapter decodes it
// back via DecodeUpstreamURL. See EncodeUpstreamURL's doc for the full
// convention.
package terraform

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"

	"github.com/therealgambo/cachegate/internal/registry"
)

// Adapter fetches provider/module archives from whatever upstream URL is
// encoded into an Artifact's Path.
type Adapter struct {
	Client *http.Client
}

// New returns an Adapter using http.DefaultClient. There's no single
// "upstream" host to default to — see the package doc.
func New() *Adapter {
	return &Adapter{Client: http.DefaultClient}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "terraform" }

// EncodeUpstreamURL is the encoding half of this adapter's Artifact.Path
// convention: since a provider/module archive's real location is an opaque
// URL handed back by upstream (not something reconstructable from
// name/version), internal/api/terraform.go base64url-encodes that URL into
// the path segment of cachegate's own download route. DecodeUpstreamURL,
// used by Fetch, reverses it. Raw (unpadded) encoding keeps the result
// free of "=" so it never needs further URL-escaping as a path segment.
func EncodeUpstreamURL(u string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(u))
}

// DecodeUpstreamURL reverses EncodeUpstreamURL.
func DecodeUpstreamURL(s string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return "", fmt.Errorf("terraform: decode upstream url: %w", err)
	}
	return string(b), nil
}

// Fetch implements registry.Adapter. art.Path is expected to be an
// EncodeUpstreamURL-encoded upstream URL, as set by
// internal/api/terraform.go's archive handlers.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	url, err := DecodeUpstreamURL(art.Path)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("terraform: upstream fetch %s: status %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

var _ registry.Adapter = (*Adapter)(nil)
