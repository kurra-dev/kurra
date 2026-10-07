package npm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

// ReleaseVersion implements registry.ReleaseTimeAdapter. The version is the
// tarball file name in a.Path (<unscoped-name>-<version>.tgz) with the name
// prefix and extension stripped, so prereleases and build metadata survive.
func (a *Adapter) ReleaseVersion(art registry.Artifact) (string, bool) {
	return TarballVersion(art.Name, art.Path)
}

// TarballVersion recovers the version from an npm tarball path
// (<unscoped-name>-<version>.tgz; a scoped name drops its "@scope/"). ok is
// false for anything else, such as a metadata request's empty path.
func TarballVersion(name, tarballPath string) (string, bool) {
	file := path.Base(tarballPath)
	if !strings.HasSuffix(file, ".tgz") {
		return "", false
	}
	unscoped := name
	if i := strings.LastIndex(unscoped, "/"); i >= 0 {
		unscoped = unscoped[i+1:]
	}
	if unscoped == "" {
		return "", false
	}
	version := strings.TrimSuffix(strings.TrimPrefix(file, unscoped+"-"), ".tgz")
	if version == "" || version == strings.TrimSuffix(file, ".tgz") {
		return "", false
	}
	return version, true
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
