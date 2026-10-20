package cargo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

var _ registry.ReleaseTimeAdapter = (*Adapter)(nil)

// ReleaseTimeAuthority implements registry.ReleaseTimeAdapter: the index
// publish time is set by the registry.
func (a *Adapter) ReleaseTimeAuthority() registry.TimeAuthority { return registry.TimeByRegistry }

// ReleaseVersion implements registry.ReleaseTimeAdapter: a .crate download is
// keyed by its version. Index files and config.json carry none.
func (a *Adapter) ReleaseVersion(art registry.Artifact) (string, bool) {
	if art.Version == "" || art.Path == ConfigPath {
		return "", false
	}
	return art.Version, true
}

// ReleaseTimes implements registry.ReleaseTimeAdapter, reading each version's
// pubtime from the crate's sparse-index file. Lines without a parseable
// pubtime, and lines that are not JSON, are skipped. Yanked versions are
// included.
func (a *Adapter) ReleaseTimes(ctx context.Context, art registry.Artifact, cred *registry.Credential) (map[string]time.Time, error) {
	res, err := a.FetchMetadata(ctx, registry.Artifact{Ecosystem: art.Ecosystem, Name: art.Name}, cred, "")
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("cargo: index file for %q: upstream status %d", art.Name, res.StatusCode)
	}

	times := map[string]time.Time{}
	for _, line := range bytes.Split(res.Body, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var entry struct {
			Vers    string `json:"vers"`
			PubTime string `json:"pubtime"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.Vers == "" || entry.PubTime == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, entry.PubTime)
		if err != nil {
			continue
		}
		times[entry.Vers] = t
	}
	return times, nil
}
