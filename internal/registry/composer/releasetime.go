package composer

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

// distPath matches the path of a reference-addressed dist download,
// dists/{vendor}/{package}/{reference}.{type}. The download carries no
// version, only the dist reference (a commit hash), so publish times are
// keyed by package and reference: the reference is the value the p2
// document's dist.reference holds for every version. A version-less token
// download has no reference and is not covered.
var distPath = regexp.MustCompile(`^dists/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/([A-Za-z0-9._-]{1,128})\.[A-Za-z0-9]+$`)

// ReleaseVersion implements registry.ReleaseTimeAdapter: the dist reference
// of a dist archive download.
func (a *Adapter) ReleaseVersion(art registry.Artifact) (string, bool) {
	m := distPath.FindStringSubmatch(art.Path)
	if m == nil {
		return "", false
	}
	return releaseKey(m[1], m[2]), true
}

// releaseKey qualifies a dist reference with its package: two packages can
// ship the same commit, and their publish times differ.
func releaseKey(pkg, ref string) string { return strings.ToLower(pkg) + "@" + ref }

// ReleaseTimes implements registry.ReleaseTimeAdapter from the package's p2
// document, keyed by dist reference. A version's time is the later of
// "time" (taken from the VCS, which a publisher can backdate) and
// "published-time" (when the registry first saw it; absent on old versions).
// When several versions share a reference the latest time wins. Because
// "time" can be backdated, the minimum release age policy also holds a
// version for the age after this registry first saw it.
func (a *Adapter) ReleaseTimes(ctx context.Context, art registry.Artifact, cred *registry.Credential) (map[string]time.Time, error) {
	name := strings.ToLower(art.Name)
	if name == "" {
		if m := distPath.FindStringSubmatch(art.Path); m != nil {
			name = strings.ToLower(m[1])
		}
	}
	doc := registry.Artifact{Ecosystem: "composer", Name: name, Path: "p2/" + name + ".json", RegistryID: art.RegistryID}
	res, err := a.FetchMetadata(ctx, doc, cred, "")
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("composer: provider document %s answered %d", doc.Path, res.StatusCode)
	}

	var body struct {
		Minified string                      `json:"minified"`
		Packages map[string][]map[string]any `json:"packages"`
	}
	if err := json.Unmarshal(res.Body, &body); err != nil {
		return nil, fmt.Errorf("composer: decode provider document: %w", err)
	}

	out := map[string]time.Time{}
	for key, versions := range body.Packages {
		if !strings.EqualFold(key, name) {
			continue
		}
		if body.Minified != "" {
			versions = expandVersions(versions)
		}
		for _, v := range versions {
			dist, _ := v["dist"].(map[string]any)
			ref, _ := dist["reference"].(string)
			if ref == "" {
				continue
			}
			t, ok := releaseTime(v)
			if !ok {
				continue
			}
			k := releaseKey(name, ref)
			if prev, seen := out[k]; !seen || t.After(prev) {
				out[k] = t
			}
		}
	}
	return out, nil
}

// releaseTime is the later of a version's parseable "time" and
// "published-time".
func releaseTime(v map[string]any) (time.Time, bool) {
	var best time.Time
	var found bool
	for _, field := range []string{"time", "published-time"} {
		s, _ := v[field].(string)
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			continue
		}
		if !found || t.After(best) {
			best, found = t, true
		}
	}
	return best, found
}

// expandVersions undoes Composer's minified version lists: each entry after
// the first holds only the fields that differ from the one before it, and
// "__unset" removes a field.
func expandVersions(versions []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(versions))
	var prev map[string]any
	for _, delta := range versions {
		cur := make(map[string]any, len(prev)+len(delta))
		maps.Copy(cur, prev)
		for k, v := range delta {
			if s, ok := v.(string); ok && s == "__unset" {
				delete(cur, k)
				continue
			}
			cur[k] = v
		}
		out = append(out, cur)
		prev = cur
	}
	return out
}

var _ registry.ReleaseTimeAdapter = (*Adapter)(nil)

// ReleaseTimeAuthority implements registry.ReleaseTimeAdapter: the VCS time is
// the publisher's, and the registry's own published-time is absent on old
// versions and on repositories other than Packagist, so the class is
// publisher-stated.
func (a *Adapter) ReleaseTimeAuthority() registry.TimeAuthority { return registry.TimeByPublisher }
