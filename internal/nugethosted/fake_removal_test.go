package nugethosted_test

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// The removal side of fakeStore, with the semantics of the real store: a
// removal tombstones the canonical version, a purge keeps the tombstone, and
// the blobs a purge deletes are the ones no live row still references.

// versionRow returns the non-pending row of the version spelled version. The
// caller holds the lock.
func (f *fakeStore) versionRow(k, version string) *nugetpackage.Version {
	versionKey, err := nugetpackage.ParseVersion(version)
	if err != nil {
		return nil
	}
	if v, ok := f.versions[k][versionKey]; ok && v.State != nugetpackage.StatePending {
		return v
	}
	return nil
}

func (f *fakeStore) removeLocked(k string, v *nugetpackage.Version, by string) {
	now := time.Now()
	v.State, v.RemovedAt, v.RemovedBy = nugetpackage.StateRemoved, &now, by
	f.tombs[k+"|"+v.VersionKey] = true
}

func (f *fakeStore) RemoveVersion(_ context.Context, tenantID, registryID, id, version, by, _ string) (nugetpackage.Package, nugetpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, id)
	pkg, ok := f.packages[k]
	if !ok {
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrNotFound
	}
	v := f.versionRow(k, version)
	if v == nil || v.State != nugetpackage.StateReady {
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrNotFound
	}
	f.removeLocked(k, v, by)
	bump(pkg)
	return *pkg, *v, nil
}

func (f *fakeStore) RemovePackage(_ context.Context, tenantID, registryID, id, by, _ string) (nugetpackage.Package, []nugetpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, id)
	pkg, ok := f.packages[k]
	if !ok {
		return nugetpackage.Package{}, nil, nugetpackage.ErrNotFound
	}
	var out []nugetpackage.Version
	for _, v := range f.versions[k] {
		if v.State == nugetpackage.StateReady {
			f.removeLocked(k, v, by)
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		return nugetpackage.Package{}, nil, nugetpackage.ErrNotFound
	}
	bump(pkg)
	return *pkg, out, nil
}

func (f *fakeStore) RestoreVersion(_ context.Context, tenantID, registryID, id, version string, notBefore time.Time) (nugetpackage.Package, nugetpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, id)
	pkg, ok := f.packages[k]
	if !ok {
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrNotFound
	}
	v := f.versionRow(k, version)
	switch {
	case v == nil:
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrNotFound
	case v.State == nugetpackage.StateReady:
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrNotRemoved
	case v.State == nugetpackage.StatePurged:
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrPurged
	case v.RemovedAt != nil && !v.RemovedAt.After(notBefore):
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrRetentionEnded
	}
	delete(f.tombs, k+"|"+v.VersionKey)
	v.State, v.RemovedAt, v.RemovedBy = nugetpackage.StateReady, nil, ""
	bump(pkg)
	return *pkg, *v, nil
}

// unreferenced returns the blob keys of vs that no live row of the registry
// references. The caller holds the lock.
func (f *fakeStore) unreferenced(registryID string, vs []nugetpackage.Version) []string {
	var keys []string
	seen := map[string]bool{}
	for _, v := range vs {
		if seen[v.ContentDigest] {
			continue
		}
		seen[v.ContentDigest] = true
		referenced := false
		for k, rows := range f.versions {
			if f.packages[k].RegistryID != registryID {
				continue
			}
			for _, other := range rows {
				if other.ContentDigest == v.ContentDigest && other.State != nugetpackage.StatePurged {
					referenced = true
				}
			}
		}
		if !referenced {
			keys = append(keys, nugetpackage.BlobKey(registryID, v.ContentDigest))
		}
	}
	sort.Strings(keys)
	return keys
}

// purgeLocked purges the removed rows and returns the rows a purge acted on,
// or the error for a set it must refuse.
func (f *fakeStore) purgeLocked(k string, rows []*nugetpackage.Version) ([]nugetpackage.Version, error) {
	var out []nugetpackage.Version
	live := false
	for _, v := range rows {
		switch v.State {
		case nugetpackage.StateReady:
			live = true
		case nugetpackage.StateRemoved:
			v.State = nugetpackage.StatePurged
			f.tombs[k+"|"+v.VersionKey] = true
			out = append(out, *v)
		case nugetpackage.StatePurged:
			out = append(out, *v)
		}
	}
	switch {
	case len(out) == 0 && live:
		return nil, nugetpackage.ErrNotRemoved
	case len(out) == 0:
		return nil, nugetpackage.ErrNotFound
	}
	return out, nil
}

func (f *fakeStore) PurgeVersion(_ context.Context, tenantID, registryID, id, version, _ string, deleteBlobs func(context.Context, []string) error) (nugetpackage.Package, nugetpackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, id)
	pkg, ok := f.packages[k]
	if !ok {
		f.mu.Unlock()
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrNotFound
	}
	v := f.versionRow(k, version)
	if v == nil {
		f.mu.Unlock()
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrNotFound
	}
	affected, err := f.purgeLocked(k, []*nugetpackage.Version{v})
	if err != nil {
		f.mu.Unlock()
		return nugetpackage.Package{}, nugetpackage.Version{}, err
	}
	keys := f.unreferenced(registryID, affected)
	out := *pkg
	f.mu.Unlock()
	if deleteBlobs != nil && len(keys) > 0 {
		if err := deleteBlobs(context.Background(), keys); err != nil {
			return out, affected[0], err
		}
	}
	return out, affected[0], nil
}

func (f *fakeStore) PurgePackage(_ context.Context, tenantID, registryID, id, _ string, deleteBlobs func(context.Context, []string) error) (nugetpackage.Package, []nugetpackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, id)
	pkg, ok := f.packages[k]
	if !ok {
		f.mu.Unlock()
		return nugetpackage.Package{}, nil, nugetpackage.ErrNotFound
	}
	var rows []*nugetpackage.Version
	for _, v := range f.versions[k] {
		if v.State == nugetpackage.StateReady {
			f.mu.Unlock()
			return nugetpackage.Package{}, nil, nugetpackage.ErrNotRemoved
		}
		if v.State != nugetpackage.StatePending {
			rows = append(rows, v)
		}
	}
	affected, err := f.purgeLocked(k, rows)
	if err != nil {
		f.mu.Unlock()
		return nugetpackage.Package{}, nil, err
	}
	keys := f.unreferenced(registryID, affected)
	out := *pkg
	f.mu.Unlock()
	if deleteBlobs != nil && len(keys) > 0 {
		if err := deleteBlobs(context.Background(), keys); err != nil {
			return out, affected, err
		}
	}
	return out, affected, nil
}

func (f *fakeStore) ListStalePending(context.Context, time.Time, int) ([]nugetpackage.PendingClaim, error) {
	return nil, nil
}

func (f *fakeStore) ReapPending(context.Context, nugetpackage.PendingClaim, time.Time, func(context.Context, []string) error) (bool, error) {
	return false, nil
}

func (f *fakeStore) AllVersionsPurged(_ context.Context, tenantID, id string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	want := nugetpackage.IDKey(id)
	for k, p := range f.packages {
		if p.TenantID != tenantID || p.Key != want {
			continue
		}
		for _, v := range f.versions[k] {
			if v.State != nugetpackage.StatePurged {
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
			held = held || v.State != nugetpackage.StatePurged
		}
		if !held {
			continue
		}
		for _, g := range globs {
			if regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(g), `\*`, ".*") + "$").MatchString(p.Key) {
				return reservations.HostedName{TenantID: p.TenantID, RegistryID: p.RegistryID, Name: p.Key}, true, nil
			}
		}
	}
	return reservations.HostedName{}, false, nil
}

// backdateRemovals moves the removal time of every removed version of the
// package back by d, to pass a retention period.
func (f *fakeStore) backdateRemovals(tenantID, registryID, id string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.versions[key(tenantID, registryID, id)] {
		if v.State == nugetpackage.StateRemoved && v.RemovedAt != nil {
			t := v.RemovedAt.Add(-d)
			v.RemovedAt = &t
		}
	}
}
