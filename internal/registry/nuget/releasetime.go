package nuget

import (
	"context"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

// maxRegistrationPages caps the non-inline registration pages fetched for one
// package.
const maxRegistrationPages = 50

// ReleaseVersion implements registry.ReleaseTimeAdapter: the normalised
// version of a .nupkg download. Every other document is not covered.
func (a *Adapter) ReleaseVersion(art registry.Artifact) (string, bool) {
	if art.Version == "" || !strings.HasSuffix(strings.ToLower(art.Path), ".nupkg") {
		return "", false
	}
	v := normalizeVersion(art.Version)
	return v, v != ""
}

// ReleaseTimes implements registry.ReleaseTimeAdapter with the package's
// registration pages, whose catalog entries carry the registry-set publish
// time. An unlisted version (published 1900-01-01) is left out, as is one
// whose time does not parse.
func (a *Adapter) ReleaseTimes(ctx context.Context, art registry.Artifact, cred *registry.Credential) (map[string]time.Time, error) {
	leaves, err := a.registrationLeaves(ctx, art, cred, "")
	if err != nil {
		return nil, err
	}
	times := map[string]time.Time{}
	for v, leaf := range leaves {
		if leaf.Published.IsZero() {
			continue
		}
		times[v] = leaf.Published
	}
	return times, nil
}

// normalizeVersion spells a version as NuGet does in URLs: lower case, no
// build metadata, no leading zeros in the numeric parts and no zero fourth
// part.
func normalizeVersion(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	core, pre := v, ""
	if i := strings.IndexByte(v, '-'); i >= 0 {
		core, pre = v[:i], v[i:]
	}
	parts := strings.Split(core, ".")
	for i, p := range parts {
		if t := strings.TrimLeft(p, "0"); t != "" || p == "" {
			parts[i] = t
		} else {
			parts[i] = "0"
		}
	}
	if len(parts) == 4 && parts[3] == "0" {
		parts = parts[:3]
	}
	return strings.Join(parts, ".") + pre
}

var _ registry.ReleaseTimeAdapter = (*Adapter)(nil)

// ReleaseTimeAuthority implements registry.ReleaseTimeAdapter: the
// registration's published time is set by the registry.
func (a *Adapter) ReleaseTimeAuthority() registry.TimeAuthority { return registry.TimeByRegistry }
