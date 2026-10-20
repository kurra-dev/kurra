package rubygemshosted_test

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
)

// The removal side of fakeStore, with the semantics of the real store: a
// removal tombstones the canonical version of the platform, a purge keeps the
// tombstone, and the blobs a purge deletes are the ones no live version still
// references.

// version finds a version of the gem by any spelling of it and its platform.
// The caller holds the lock.
func (f *fakeStore) version(k, version, platform string) (*rubygemspackage.Version, error) {
	versionKey, err := rubygemspackage.ParseVersion(version, platform)
	if err != nil {
		return nil, rubygemspackage.ErrNotFound
	}
	v, ok := f.versions[k][versionKey]
	if !ok {
		return nil, rubygemspackage.ErrNotFound
	}
	return v, nil
}

func (f *fakeStore) removeLocked(k string, v *rubygemspackage.Version, by string) {
	now := time.Now()
	v.State, v.RemovedAt, v.RemovedBy = rubygemspackage.StateRemoved, &now, by
	f.tombs[k+"|"+v.VersionKey] = true
}

func (f *fakeStore) RemoveVersion(_ context.Context, tenantID, registryID, name, version, platform, by, _ string) (rubygemspackage.Package, rubygemspackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, name)
	if _, ok := f.packages[k]; !ok {
		return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrNotFound
	}
	v, err := f.version(k, version, platform)
	switch {
	case err != nil || v.State == rubygemspackage.StatePending:
		return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrNotFound
	case v.State != rubygemspackage.StateReady:
		return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrRemoved
	}
	f.removeLocked(k, v, by)
	f.packages[k].UpdatedAt = time.Now()
	return *f.packages[k], *v, nil
}

func (f *fakeStore) RemovePackage(_ context.Context, tenantID, registryID, name, by, _ string) (rubygemspackage.Package, []rubygemspackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, name)
	if _, ok := f.packages[k]; !ok {
		return rubygemspackage.Package{}, nil, rubygemspackage.ErrNotFound
	}
	var out []rubygemspackage.Version
	for _, v := range f.versions[k] {
		if v.State == rubygemspackage.StateReady {
			f.removeLocked(k, v, by)
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		return rubygemspackage.Package{}, nil, rubygemspackage.ErrNotFound
	}
	f.packages[k].UpdatedAt = time.Now()
	return *f.packages[k], out, nil
}

func (f *fakeStore) RestoreVersion(_ context.Context, tenantID, registryID, name, version, platform string, notBefore time.Time) (rubygemspackage.Package, rubygemspackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, name)
	if _, ok := f.packages[k]; !ok {
		return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrNotFound
	}
	v, err := f.version(k, version, platform)
	if err != nil {
		return rubygemspackage.Package{}, rubygemspackage.Version{}, err
	}
	switch v.State {
	case rubygemspackage.StatePurged:
		return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrPurged
	case rubygemspackage.StateRemoved:
		if v.RemovedAt != nil && !v.RemovedAt.After(notBefore) {
			return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrRetentionEnded
		}
	case rubygemspackage.StateReady:
		return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrNotRemoved
	default:
		return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrNotFound
	}
	v.State, v.RemovedAt, v.RemovedBy = rubygemspackage.StateReady, nil, ""
	delete(f.tombs, k+"|"+v.VersionKey)
	f.packages[k].UpdatedAt = time.Now()
	return *f.packages[k], *v, nil
}

// unreferenced returns the blob keys of vs that no live version of the
// registry references. The caller holds the lock.
func (f *fakeStore) unreferenced(registryID string, vs []rubygemspackage.Version) []string {
	var keys []string
	seen := map[string]bool{}
	for _, v := range vs {
		if seen[v.ContentDigest] {
			continue
		}
		seen[v.ContentDigest] = true
		referenced := false
		for k, byVersion := range f.versions {
			if f.packages[k].RegistryID != registryID {
				continue
			}
			for _, other := range byVersion {
				if other.ContentDigest == v.ContentDigest && other.State != rubygemspackage.StatePurged {
					referenced = true
				}
			}
		}
		if !referenced {
			keys = append(keys, rubygemspackage.BlobKey(registryID, v.ContentDigest))
		}
	}
	sort.Strings(keys)
	return keys
}

func (f *fakeStore) PurgeVersion(_ context.Context, tenantID, registryID, name, version, platform, _ string, deleteBlobs func(context.Context, []string) error) (rubygemspackage.Package, rubygemspackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, name)
	if _, ok := f.packages[k]; !ok {
		f.mu.Unlock()
		return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrNotFound
	}
	v, err := f.version(k, version, platform)
	if err != nil || v.State == rubygemspackage.StatePending {
		f.mu.Unlock()
		return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrNotFound
	}
	if v.State == rubygemspackage.StateReady {
		f.mu.Unlock()
		return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrNotRemoved
	}
	v.State = rubygemspackage.StatePurged
	f.tombs[k+"|"+v.VersionKey] = true
	pkg, got := *f.packages[k], *v
	keys := f.unreferenced(registryID, []rubygemspackage.Version{got})
	f.mu.Unlock()
	if deleteBlobs != nil && len(keys) > 0 {
		if err := deleteBlobs(context.Background(), keys); err != nil {
			return pkg, got, err
		}
	}
	return pkg, got, nil
}

func (f *fakeStore) PurgePackage(_ context.Context, tenantID, registryID, name, _ string, deleteBlobs func(context.Context, []string) error) (rubygemspackage.Package, []rubygemspackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, name)
	if _, ok := f.packages[k]; !ok {
		f.mu.Unlock()
		return rubygemspackage.Package{}, nil, rubygemspackage.ErrNotFound
	}
	var out []rubygemspackage.Version
	for _, v := range f.versions[k] {
		switch v.State {
		case rubygemspackage.StateReady:
			f.mu.Unlock()
			return rubygemspackage.Package{}, nil, rubygemspackage.ErrNotRemoved
		case rubygemspackage.StateRemoved, rubygemspackage.StatePurged:
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		f.mu.Unlock()
		return rubygemspackage.Package{}, nil, rubygemspackage.ErrNotFound
	}
	for _, v := range f.versions[k] {
		if v.State == rubygemspackage.StateRemoved {
			v.State = rubygemspackage.StatePurged
			f.tombs[k+"|"+v.VersionKey] = true
		}
	}
	pkg := *f.packages[k]
	keys := f.unreferenced(registryID, out)
	f.mu.Unlock()
	if deleteBlobs != nil && len(keys) > 0 {
		if err := deleteBlobs(context.Background(), keys); err != nil {
			return pkg, out, err
		}
	}
	return pkg, out, nil
}

func (f *fakeStore) ListStalePending(context.Context, time.Time, int) ([]rubygemspackage.PendingClaim, error) {
	return nil, nil
}

func (f *fakeStore) ReapPending(context.Context, rubygemspackage.PendingClaim, time.Time, func(context.Context, []string) error) (bool, error) {
	return false, nil
}

func (f *fakeStore) AllVersionsPurged(_ context.Context, tenantID, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.packages {
		if p.TenantID != tenantID || rubygemspackage.NameKey(p.Name) != rubygemspackage.NameKey(name) {
			continue
		}
		for _, v := range f.versions[key(p.TenantID, p.RegistryID, p.Name)] {
			if v.State != rubygemspackage.StatePurged {
				return false, nil
			}
		}
	}
	return true, nil
}

// FindHostedName treats every tenant of the fake as one organisation.
func (f *fakeStore) FindHostedName(_ context.Context, _ reservations.NameScope, _ string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, p := range f.packages {
		if p.RegistryID == excludeRegistryID {
			continue
		}
		held := false
		for _, v := range f.versions[k] {
			held = held || v.State != rubygemspackage.StatePurged
		}
		if !held {
			continue
		}
		nameKey := rubygemspackage.NameKey(p.Name)
		for _, g := range globs {
			if regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(g), `\*`, ".*") + "$").MatchString(nameKey) {
				return reservations.HostedName{TenantID: p.TenantID, RegistryID: p.RegistryID, Name: nameKey}, true, nil
			}
		}
	}
	return reservations.HostedName{}, false, nil
}

// backdateRemovals moves the removal time of every removed version of the gem
// back by d, to pass a retention period.
func (f *fakeStore) backdateRemovals(tenantID, registryID, name string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.versions[key(tenantID, registryID, name)] {
		if v.RemovedAt != nil {
			t := v.RemovedAt.Add(-d)
			v.RemovedAt = &t
		}
	}
}
