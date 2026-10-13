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

// registrationLeafInfo is what the adapter keeps of one version's entry in a
// package's registration pages.
type registrationLeafInfo struct {
	// Published is the registry-set publish time; zero when the entry states
	// none, an unlisted version (published 1900-01-01), or a time that does
	// not parse.
	Published time.Time
	// CatalogID is the URL of the version's catalog entry, which is where the
	// package hash is; empty when the feed has none.
	CatalogID string
}

// registrationMemo remembers a package's registration entries: the age check
// and the digest lookup both read them, and a restore fetches many packages at
// once. A version the remembered entries lack is looked for again (see
// registry.IndexMemo.Get).
var registrationMemo = registry.NewIndexMemo[map[string]registrationLeafInfo](5*time.Minute, 30*time.Second, 256)

// registrationLeaves reads the registration pages of art's package and returns
// the entry of each version by normalised version. want is the version the
// caller needs, for the memo to know when what it holds is stale; "" asks for
// whatever is remembered.
func (a *Adapter) registrationLeaves(ctx context.Context, art registry.Artifact, cred *registry.Credential, want string) (map[string]registrationLeafInfo, error) {
	if !ValidID(art.Name) {
		return nil, fmt.Errorf("nuget: invalid package id %q", art.Name)
	}
	has := func(m map[string]registrationLeafInfo) bool {
		_, ok := m[normalizeVersion(want)]
		return want == "" || ok
	}
	key := registry.MemoKey(a.IndexUpstream+"|"+a.Upstream, strings.ToLower(art.Name), cred)
	return registrationMemo.Get(key, has, func() (map[string]registrationLeafInfo, error) {
		return a.readRegistration(ctx, art, cred)
	})
}

func (a *Adapter) readRegistration(ctx context.Context, art registry.Artifact, cred *registry.Credential) (map[string]registrationLeafInfo, error) {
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

	out := map[string]registrationLeafInfo{}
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
			v := normalizeVersion(e.Version)
			if v == "" {
				continue
			}
			info := registrationLeafInfo{CatalogID: e.ID}
			if t, err := time.Parse(time.RFC3339Nano, e.Published); err == nil && t.Year() > 1900 {
				info.Published = t
			}
			out[v] = info
		}
	}
	return out, nil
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
	ID        string `json:"@id"`
	Version   string `json:"version"`
	Published string `json:"published"`
}
