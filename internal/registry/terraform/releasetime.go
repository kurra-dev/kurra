package terraform

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

var _ registry.ReleaseTimeAdapter = (*Adapter)(nil)

// ReleaseTimeAuthority implements registry.ReleaseTimeAdapter: the version
// document's published_at is set by the registry.
func (a *Adapter) ReleaseTimeAuthority() registry.TimeAuthority { return registry.TimeByRegistry }

// ReleaseVersion implements registry.ReleaseTimeAdapter: a provider or module
// archive is keyed by its version. Discovery, version lists and download
// metadata are not package files.
func (a *Adapter) ReleaseVersion(art registry.Artifact) (string, bool) {
	if art.Version == "" || !isArchiveURL(art.Path) {
		return "", false
	}
	if _, _, ok := ParseProviderName(art.Name); ok {
		return art.Version, true
	}
	if _, _, _, ok := ParseModuleName(art.Name); ok {
		return art.Version, true
	}
	return "", false
}

func isArchiveURL(p string) bool {
	return strings.HasPrefix(p, "https://") || strings.HasPrefix(p, "http://")
}

// releaseURL is where the registry states when a provider or module version
// was published: the version's own document in the provider or module service.
func (a *Adapter) releaseURL(art registry.Artifact) (string, error) {
	if !ValidSegment(art.Version) {
		return "", fmt.Errorf("terraform: %q is not a usable version", art.Version)
	}
	if ns, typ, ok := ParseProviderName(art.Name); ok && ValidSegment(ns) && ValidSegment(typ) {
		if a.ProvidersURL == "" {
			return "", ErrNoService
		}
		return a.ProvidersURL + "/" + ns + "/" + typ + "/" + art.Version, nil
	}
	if ns, mod, system, ok := ParseModuleName(art.Name); ok && ValidSegment(ns) && ValidSegment(mod) && ValidSegment(system) {
		if a.ModulesURL == "" {
			return "", ErrNoService
		}
		return a.ModulesURL + "/" + ns + "/" + mod + "/" + system + "/" + art.Version, nil
	}
	return "", fmt.Errorf("terraform: no release time for %q", art.Name)
}

// ReleaseTimes implements registry.ReleaseTimeAdapter, reading the requested
// version's document, whose published_at the public Terraform Registry sets
// when it accepts the version. The Terraform protocols do not define the field,
// so a registry that does not state it gives no time (the version is then
// treated as having an unknown age). Only the requested version is returned.
func (a *Adapter) ReleaseTimes(ctx context.Context, art registry.Artifact, cred *registry.Credential) (map[string]time.Time, error) {
	target, err := a.releaseURL(art)
	if err != nil {
		return nil, err
	}
	resp, err := a.do(ctx, target, cred)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return map[string]time.Time{}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("terraform: version document for %q %s: upstream status %d", art.Name, art.Version, resp.StatusCode)
	}
	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, a.metadataLimit())
	if err != nil {
		return nil, err
	}
	var doc struct {
		PublishedAt string `json:"published_at"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("terraform: decode version document for %q %s: %w", art.Name, art.Version, err)
	}
	at, err := time.Parse(time.RFC3339, doc.PublishedAt)
	if err != nil || at.IsZero() {
		return map[string]time.Time{}, nil
	}
	return map[string]time.Time{art.Version: at}, nil
}
