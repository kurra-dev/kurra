package nuget

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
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
	if !ValidID(art.Name) {
		return nil, fmt.Errorf("nuget: invalid package id %q", art.Name)
	}
	own := a.Discover == nil && a.Upstream == ""
	var res Resources
	var err error
	if own {
		res, err = a.fetchResources(ctx, art, cred)
	} else {
		res, err = a.resources(ctx)
	}
	if err != nil {
		return nil, err
	}
	base := res.RegistrationSemVer2
	if base == "" {
		base = res.Registration
	}
	if base == "" {
		return nil, ErrNotOffered
	}

	get := func(target string) ([]byte, error) {
		c := cred
		if own {
			c = a.indexOriginCredential(target, cred)
		}
		r, err := a.get(ctx, target, c, "")
		if err != nil {
			return nil, err
		}
		if r.StatusCode != http.StatusOK {
			return nil, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: r.StatusCode}
		}
		return r.Body, nil
	}

	body, err := get(base + strings.ToLower(art.Name) + "/index.json")
	if err != nil {
		return nil, err
	}
	var index registrationPage
	if err := json.Unmarshal(body, &index); err != nil {
		return nil, fmt.Errorf("nuget: invalid registration index: %w", err)
	}

	times := map[string]time.Time{}
	fetched := 0
	for _, p := range index.Items {
		leaves := p.Items
		if leaves == nil {
			if p.ID == "" {
				continue
			}
			if fetched++; fetched > maxRegistrationPages {
				return nil, fmt.Errorf("nuget: registration of %q has more than %d pages", art.Name, maxRegistrationPages)
			}
			pb, err := get(p.ID)
			if err != nil {
				return nil, err
			}
			var page struct {
				Items []registrationLeaf `json:"items"`
			}
			if err := json.Unmarshal(pb, &page); err != nil {
				return nil, fmt.Errorf("nuget: invalid registration page: %w", err)
			}
			leaves = page.Items
		}
		for _, leaf := range leaves {
			e := leaf.CatalogEntry
			if e.Version == "" || e.Published == "" {
				continue
			}
			t, err := time.Parse(time.RFC3339Nano, e.Published)
			if err != nil || t.Year() <= 1900 {
				continue
			}
			if v := normalizeVersion(e.Version); v != "" {
				times[v] = t
			}
		}
	}
	return times, nil
}

// registrationPage is a registration index: its pages hold their leaves
// inline or only name them by @id.
type registrationPage struct {
	Items []registrationItem `json:"items"`
}

type registrationItem struct {
	ID    string             `json:"@id"`
	Items []registrationLeaf `json:"items"`
}

type registrationLeaf struct {
	CatalogEntry catalogEntry `json:"catalogEntry"`
}

type catalogEntry struct {
	Version   string `json:"version"`
	Published string `json:"published"`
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
