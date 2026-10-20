package rubygems

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/registry"
)

var _ registry.ReleaseTimeAdapter = (*Adapter)(nil)

// ReleaseTimeAuthority implements registry.ReleaseTimeAdapter: the compact
// index creation time is set by the registry.
func (a *Adapter) ReleaseTimeAuthority() registry.TimeAuthority { return registry.TimeByRegistry }

// ReleaseVersion implements registry.ReleaseTimeAdapter. A gem's publish time
// is keyed by its version with any platform suffix, as it appears in the file
// name ("nokogiri-1.16.0-x86_64-linux.gem" is "1.16.0-x86_64-linux").
func (a *Adapter) ReleaseVersion(art registry.Artifact) (string, bool) {
	if !ValidFilename(art.Path) {
		return "", false
	}
	return fileversion.RubyGemsRelease(art.Name, art.Path)
}

// ReleaseTimes implements registry.ReleaseTimeAdapter from the gem's compact
// index document, whose requirements carry the registry-set created_at.
func (a *Adapter) ReleaseTimes(ctx context.Context, art registry.Artifact, cred *registry.Credential) (map[string]time.Time, error) {
	if !ValidName(art.Name) {
		return nil, fmt.Errorf("rubygems: invalid gem name %q", art.Name)
	}
	res, err := a.FetchMetadata(ctx, registry.Artifact{Ecosystem: art.Ecosystem, Name: art.Name, Path: "info/" + art.Name}, cred, "")
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("rubygems: info/%s: upstream status %d", art.Name, res.StatusCode)
	}
	return parseReleaseTimes(res.Body), nil
}

// parseReleaseTimes reads "<version>[-platform] <deps>|<requirements>" lines
// and keeps those whose requirements include a valid created_at.
func parseReleaseTimes(body []byte) map[string]time.Time {
	out := map[string]time.Time{}
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		version, rest, ok := strings.Cut(line, " ")
		if !ok || version == "" || version == "---" {
			continue
		}
		_, reqs, ok := cutLast(rest, "|")
		if !ok {
			continue
		}
		// Requirement values such as ruby:>= 2.4.0, < 4 contain commas, so
		// match the key per segment instead of parsing key:value pairs.
		for _, seg := range strings.Split(reqs, ",") {
			val, ok := strings.CutPrefix(strings.TrimSpace(seg), "created_at:")
			if !ok {
				continue
			}
			if t, err := time.Parse(time.RFC3339, strings.TrimSpace(val)); err == nil {
				out[version] = t
			}
			break
		}
	}
	return out
}

func cutLast(s, sep string) (before, after string, ok bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}
