// Package ocimirror is the upstream an OCI mirror registry stands for, and
// the one place that turns it into an adapter and a scoped artifact. The
// request path and the background workers build both through it, so a worker
// fetches with the same credential, cache key and URL scheme a pull does.
package ocimirror

import (
	"net"
	"net/http"
	"net/url"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
)

// Mirror is the upstream of one mirror registry.
type Mirror struct {
	Ecosystem ecosystem.Ecosystem
	// Host is the upstream registry's host (and port).
	Host string
	// Scheme is the upstream's URL scheme; empty picks one from Host.
	Scheme string
	// RegistryID keys the mirror's cache entries and catalog rows. TenantID
	// is the tenant whose registered keys judge what the mirror serves.
	// CredentialID is the shared upstream credential the mirror references,
	// if any.
	RegistryID   string
	TenantID     string
	CredentialID string
	// BuildInfo is the registry's build info setting (registries.BuildInfo).
	BuildInfo string
}

// Of is the mirror a mirror registry stands for, and false when its upstream
// URL is not a usable http or https URL.
func Of(reg registries.Registry) (Mirror, bool) {
	u, err := url.Parse(reg.UpstreamURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return Mirror{}, false
	}
	return Mirror{
		Ecosystem: reg.Ecosystem, Host: u.Host, Scheme: u.Scheme,
		RegistryID: reg.ID, TenantID: reg.TenantID, CredentialID: reg.UpstreamCredentialID,
		BuildInfo: registries.BuildInfo(reg.Settings),
	}, true
}

// Adapter is the adapter that fetches from the mirror's upstream. A nil
// client leaves the adapter's default in place.
func (m Mirror) Adapter(client *http.Client) *ociregistry.Adapter {
	a := ociregistry.New(string(m.Ecosystem), m.Host)
	a.Scheme = m.Scheme
	if a.Scheme == "" {
		a.Scheme = UpstreamScheme(m.Host)
	}
	if client != nil {
		a.Client = client
	}
	return a
}

// Scope adds the mirror registry's cache scope and credential to art. An
// artifact fetched without it is read from the tenant's cache key and sent
// to the upstream anonymously.
func (m Mirror) Scope(art registry.Artifact) registry.Artifact {
	art.RegistryID = m.RegistryID
	art.UpstreamCredentialID = m.CredentialID
	return art
}

// UpstreamScheme returns "http" for a loopback upstream host, or Docker
// Desktop's host alias "host.docker.internal" for a kurra that runs as a
// container, and "https" otherwise. A real upstream is never one of these; it
// only spares a local test registry a certificate kurra's own process would
// have to trust. It matches Docker's own CLI, which exempts loopback the same
// way.
func UpstreamScheme(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	switch host {
	case "localhost", "127.0.0.1", "::1", "host.docker.internal":
		return "http"
	default:
		return "https"
	}
}
