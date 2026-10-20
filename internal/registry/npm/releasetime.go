package npm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/registry"
)

// ReleaseVersion implements registry.ReleaseTimeAdapter. The version is the
// tarball file name in a.Path (<unscoped-name>-<version>.tgz) with the name
// prefix and extension stripped, so prereleases and build metadata survive.
func (a *Adapter) ReleaseVersion(art registry.Artifact) (string, bool) {
	return fileversion.NPM(art.Name, art.Path)
}

// ReleaseTimes implements registry.ReleaseTimeAdapter from the packument's
// registry-set "time" object. Entries that are not versions (created,
// modified) or whose time does not parse are left out.
func (a *Adapter) ReleaseTimes(ctx context.Context, art registry.Artifact, cred *registry.Credential) (map[string]time.Time, error) {
	res, err := a.FetchMetadata(ctx, registry.Artifact{Ecosystem: art.Ecosystem, Name: art.Name}, cred, "")
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("npm: packument for %s: upstream status %d", art.Name, res.StatusCode)
	}
	var doc struct {
		Time map[string]string `json:"time"`
	}
	if err := json.Unmarshal(res.Body, &doc); err != nil {
		return nil, fmt.Errorf("npm: parse packument for %s: %w", art.Name, err)
	}
	times := make(map[string]time.Time, len(doc.Time))
	for version, raw := range doc.Time {
		if version == "created" || version == "modified" {
			continue
		}
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			continue
		}
		times[version] = t
	}
	return times, nil
}

var _ registry.ReleaseTimeAdapter = (*Adapter)(nil)

// ReleaseTimeAuthority implements registry.ReleaseTimeAdapter: the packument
// time is set by the registry.
func (a *Adapter) ReleaseTimeAuthority() registry.TimeAuthority { return registry.TimeByRegistry }
