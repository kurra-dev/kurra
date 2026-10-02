package registries

import (
	"encoding/json"
	"net/url"
	"strings"
)

// packagistHost is the host of the public Packagist repository, whose dist
// downloads mostly come from GitHub.
const packagistHost = "repo.packagist.org"

// composerAnonymousDistWarning is shown on a public Packagist mirror: its
// dist downloads from GitHub carry no token.
const composerAnonymousDistWarning = "Dist downloads from GitHub are anonymous: GitHub allows 60 requests per hour per egress address. " +
	"Dists already cached are not affected, and a rate-limited download is answered with a 503 and Retry-After."

// computeWarnings lists conditions of r an admin should know about. It is
// derived from the registry's fields and never stored.
func (r Registry) computeWarnings() []string {
	if r.Ecosystem != Composer || r.Kind != KindMirror || r.UpstreamCredentialID != "" {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(r.UpstreamURL))
	if err != nil || !strings.EqualFold(u.Hostname(), packagistHost) {
		return nil
	}
	return []string{composerAnonymousDistWarning}
}

// MarshalJSON adds the computed warnings to every response that carries a
// registry.
func (r Registry) MarshalJSON() ([]byte, error) {
	type plain Registry
	r.Warnings = r.computeWarnings()
	return json.Marshal(plain(r))
}
