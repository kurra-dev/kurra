package registries

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// packagistHost is the host of the public Packagist repository, whose dist
// downloads mostly come from GitHub.
const packagistHost = "repo.packagist.org"

// composerAnonymousDistWarning is shown on a public Packagist mirror: its
// dist downloads from GitHub carry no token.
const composerAnonymousDistWarning = "Dist downloads from GitHub are anonymous: GitHub allows 60 requests per hour per egress address. " +
	"Dists already cached are not affected, and a rate-limited download is answered with a 503 and Retry-After."

// dockerHubHosts are the hosts that serve Docker Hub's registry API.
var dockerHubHosts = map[string]bool{
	"registry-1.docker.io":    true,
	"index.docker.io":         true,
	"docker.io":               true,
	"registry.hub.docker.com": true,
}

// IsDockerHubHost reports whether host (a bare host name or host:port) is a
// Docker Hub registry host. Hub hosts take single-segment repository names as
// library/<name> and meter pulls per account or, anonymously, per address.
func IsDockerHubHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return dockerHubHosts[strings.ToLower(host)]
}

// The Docker Hub advisory: what an anonymous Docker Hub mirror draws on, and
// the fix.
const (
	dockerHubAnonymousLimit = "Docker Hub allows 100 anonymous pulls per 6 hours per egress address, " +
		"shared by everyone pulling through this kurra from that address"
	dockerHubCredentialFix = "add a Docker Hub credential to this mirror to use your own limit" //nolint:gosec // advice, not a secret
)

// dockerAnonymousHubWarning is shown on a Docker Hub mirror with no credential.
const dockerAnonymousHubWarning = "Pulls from Docker Hub are anonymous: " + dockerHubAnonymousLimit +
	". Layers already cached are not affected; " + dockerHubCredentialFix + "."

// DockerHubCredentialRequired is the refusal of a Docker Hub mirror with no
// credential where one is required, said of its upstream_credential_id.
const DockerHubCredentialRequired = "is required for a Docker Hub mirror: " + dockerHubAnonymousLimit + "; " + dockerHubCredentialFix

// AnonymousDockerHub reports a Docker Hub mirror that fetches anonymously.
func (r Registry) AnonymousDockerHub() bool {
	if r.Ecosystem != ecosystem.Docker || r.Kind != KindMirror || r.UpstreamCredentialID != "" {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(r.UpstreamURL))
	return err == nil && IsDockerHubHost(u.Host)
}

// storageMissingWarning is shown on every registry of a tenant without a
// bucket.
const storageMissingWarning = "This tenant has no storage configured, so this registry can't fetch, serve or publish anything " +
	"until an admin configures object storage."

// computeWarnings lists conditions of r an admin should know about. It is
// derived from the registry's fields and its environment, and never stored.
func (r Registry) computeWarnings() []string {
	var warnings []string
	for _, h := range r.Hostnames {
		if h.VerifyFailingSince != nil {
			warnings = append(warnings, fmt.Sprintf(
				"The DNS of %s has not pointed at this registry since %s. Kurra releases the hostname if that goes on; "+
					"restore its CNAME record to keep it.", h.Hostname, h.VerifyFailingSince.UTC().Format("2006-01-02")))
		}
	}
	if r.Environment != nil && !r.Environment.StorageConfigured {
		warnings = append(warnings, storageMissingWarning)
	}
	if r.Environment != nil && r.Environment.StorageConfigured {
		if w := deliveryWarning(r.effectiveDelivery()); w != "" {
			warnings = append(warnings, w)
		}
	}
	if r.AnonymousDockerHub() {
		return append(warnings, dockerAnonymousHubWarning)
	}
	if r.Ecosystem != ecosystem.Composer || r.Kind != KindMirror || r.UpstreamCredentialID != "" {
		return warnings
	}
	u, err := url.Parse(strings.TrimSpace(r.UpstreamURL))
	if err != nil || !strings.EqualFold(u.Hostname(), packagistHost) {
		return warnings
	}
	return append(warnings, composerAnonymousDistWarning)
}

// effectiveDelivery resolves r's delivery against its environment, which must
// be set.
func (r Registry) effectiveDelivery() EffectiveDelivery {
	env := r.Environment
	return EffectiveDeliveryMode(r, env.TenantSettings, env.StorageConfigured && env.CanPresign)
}

// MarshalJSON adds the computed warnings, credential state and delivery to
// every response that carries a registry, and reports its settings as they
// take effect.
func (r Registry) MarshalJSON() ([]byte, error) {
	type plain Registry
	r.Settings = effectiveSettings(r.Ecosystem, r.Settings)
	r.Warnings = r.computeWarnings()
	r.CredentialRecommended = r.AnonymousDockerHub()
	if c, ok := DeliveryCapabilityFor(r.Ecosystem, r.Kind, r.Addressing); ok {
		r.DeliveryCapability = &c
	}
	if r.Environment != nil {
		d := r.effectiveDelivery()
		r.Delivery = &d
	}
	return json.Marshal(plain(r))
}
