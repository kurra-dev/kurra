package api

import (
	"context"
	"time"

	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/registries"
)

// fakeHostsBase is the registry base domain the fake store builds platform
// hostnames under.
const fakeHostsBase = registries.BaseDomain("registry.example.com")

// fakeHost is one row of the fake hostname ledger.
type fakeHost struct {
	registryID, tenantID string
	hostname             string
	kind                 registries.HostnameKind
	primary              bool
	released             bool
	createdAt            time.Time
}

var _ registries.HostnameStore = (*fakeRegistryStore)(nil)

func (f *fakeRegistryStore) addHostLocked(h *fakeHost) {
	if f.hostRows == nil {
		f.hostRows = map[string]*fakeHost{}
	}
	if _, exists := f.hostRows[h.hostname]; !exists {
		f.hostOrder = append(f.hostOrder, h.hostname)
	}
	h.createdAt = time.Now()
	f.hostRows[h.hostname] = h
}

// claimLocked gives registry r the custom host: a free name, or a released
// one under the base domain that is the tenant's own.
func (f *fakeRegistryStore) claimLocked(r registries.Registry, host string) error {
	if held, ok := f.hostRows[host]; ok {
		if !held.released || held.tenantID != r.TenantID {
			return registries.ErrHostnameInUse
		}
		held.registryID, held.released = r.ID, false
		return nil
	}
	f.addHostLocked(&fakeHost{registryID: r.ID, tenantID: r.TenantID, hostname: host, kind: registries.HostnameCustom})
	return nil
}

// writeHostsLocked writes the hosts of a new hostname-addressed registry and
// sets its primary on r.
func (f *fakeRegistryStore) writeHostsLocked(r *registries.Registry) error {
	platform := r.Slug + "." + string(fakeHostsBase)
	if _, taken := f.hostRows[platform]; taken {
		return registries.ErrConflict
	}
	custom := ""
	if r.CustomHostname != "" {
		var err error
		if custom, err = registries.ValidateCustomHostname(r.CustomHostname, fakeHostsBase); err != nil {
			return err
		}
		if held, ok := f.hostRows[custom]; ok && (!held.released || held.tenantID != r.TenantID) {
			return registries.ErrHostnameInUse
		}
	}
	f.addHostLocked(&fakeHost{registryID: r.ID, tenantID: r.TenantID, hostname: platform, kind: registries.HostnamePlatform, primary: custom == ""})
	r.Hostname = platform
	if custom == "" || custom == platform {
		return nil
	}
	if err := f.claimLocked(*r, custom); err != nil {
		return err
	}
	f.hostRows[custom].primary = true
	r.Hostname = custom
	return nil
}

func (f *fakeRegistryStore) hostsOfLocked(registryID string) []registries.RegistryHostname {
	var out []registries.RegistryHostname
	for _, name := range f.hostOrder {
		h := f.hostRows[name]
		if h.registryID != registryID || h.released {
			continue
		}
		e := registries.RegistryHostname{Hostname: h.hostname, Kind: h.kind, Primary: h.primary, CreatedAt: h.createdAt}
		if h.primary {
			out = append([]registries.RegistryHostname{e}, out...)
		} else {
			out = append(out, e)
		}
	}
	return out
}

func (f *fakeRegistryStore) findByHostLocked(host string) (registries.Registry, bool) {
	h, ok := f.hostRows[host]
	if !ok || h.released {
		return registries.Registry{}, false
	}
	r, ok := f.rows[h.registryID]
	return r, ok
}

func (f *fakeRegistryStore) ListHostnames(_ context.Context, tenantID, registryID string) ([]registries.RegistryHostname, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return nil, f.failWith
	}
	if _, err := f.find(tenantID, registryID, false); err != nil {
		return nil, err
	}
	return f.hostsOfLocked(registryID), nil
}

func (f *fakeRegistryStore) ListHostnamesFor(_ context.Context, tenantID string, ids []string) (map[string][]registries.RegistryHostname, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return nil, f.failWith
	}
	out := map[string][]registries.RegistryHostname{}
	for _, id := range ids {
		if _, err := f.find(tenantID, id, false); err != nil {
			continue
		}
		if hs := f.hostsOfLocked(id); len(hs) > 0 {
			out[id] = hs
		}
	}
	return out, nil
}

func (f *fakeRegistryStore) HostnameChallenge(_ context.Context, tenantID string) (string, error) {
	return "token-of-" + tenantID, nil
}

func (f *fakeRegistryStore) SwitchPrimaryHostname(ctx context.Context, tenantID, registryID, hostname string) (registries.Registry, error) {
	f.mu.Lock()
	held, ok := f.hostRows[registries.NormalizeHostname(hostname)]
	notHeld := !ok || held.released || held.registryID != registryID
	f.mu.Unlock()
	if notHeld {
		return registries.Registry{}, registries.ErrHostnameNotHeld
	}
	return f.SetPrimaryHostname(ctx, tenantID, registryID, hostname, 0)
}

func (f *fakeRegistryStore) SetPrimaryHostname(_ context.Context, tenantID, registryID, hostname string, limit int) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return registries.Registry{}, f.failWith
	}
	r, err := f.find(tenantID, registryID, true)
	if err != nil {
		return registries.Registry{}, err
	}
	if r.Addressing != registries.AddressingHostname {
		return registries.Registry{}, registries.ErrInvalid
	}
	host := registries.NormalizeHostname(hostname)
	if held, ok := f.hostRows[host]; !ok || held.registryID != r.ID || held.released {
		if host, err = registries.ValidateCustomHostname(host, fakeHostsBase); err != nil {
			return registries.Registry{}, err
		}
		used := 0
		for _, h := range f.hostRows {
			if h.registryID == r.ID && h.kind == registries.HostnameCustom && !h.released {
				used++
			}
		}
		if limit > 0 && used >= limit {
			return registries.Registry{}, &planlimit.Error{Resource: planlimit.RegistryHostnames, Limit: limit, Used: used}
		}
		if err := f.claimLocked(r, host); err != nil {
			return registries.Registry{}, err
		}
	}
	for _, h := range f.hostRows {
		if h.registryID == r.ID {
			h.primary = h.hostname == host
		}
	}
	r.Hostname, r.UpdatedAt = host, time.Now()
	f.rows[r.ID] = r
	return r, nil
}

func (f *fakeRegistryStore) ReleaseHostname(_ context.Context, tenantID, hostname string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return registries.Registry{}, f.failWith
	}
	host := registries.NormalizeHostname(hostname)
	h, ok := f.hostRows[host]
	if !ok || h.released || h.tenantID != tenantID {
		return registries.Registry{}, registries.ErrNotFound
	}
	switch {
	case h.kind == registries.HostnamePlatform:
		return registries.Registry{}, registries.ErrHostnamePlatform
	case h.primary:
		return registries.Registry{}, registries.ErrHostnamePrimary
	}
	if fakeHostsBase.Contains(host) {
		h.released = true
	} else {
		delete(f.hostRows, host)
	}
	return f.rows[h.registryID], nil
}
