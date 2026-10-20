package cargohosted_test

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// The removal side of fakeStore, with the semantics of the real store: a
// removal tombstones the canonical version, a purge keeps the tombstone, and
// the blobs a purge deletes are the ones no live version still references.

// version finds a version of the crate by any spelling of it. The caller
// holds the lock.
func (f *fakeStore) version(k, version string) (*cargopackage.Version, error) {
	versionKey, err := cargopackage.ParseVersion(version)
	if err != nil {
		return nil, cargopackage.ErrNotFound
	}
	v, ok := f.versions[k][versionKey]
	if !ok {
		return nil, cargopackage.ErrNotFound
	}
	return v, nil
}

func (f *fakeStore) removeLocked(k string, v *cargopackage.Version) {
	now := time.Now()
	v.State, v.RemovedAt = cargopackage.StateRemoved, &now
	f.tombs[k+"|"+v.VersionKey] = true
}

func (f *fakeStore) RemoveVersion(_ context.Context, tenantID, registryID, name, version, _, _ string) (cargopackage.Package, cargopackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, name)
	if _, ok := f.packages[k]; !ok {
		return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrNotFound
	}
	v, err := f.version(k, version)
	if err != nil || v.State != cargopackage.StateReady {
		return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrNotFound
	}
	f.removeLocked(k, v)
	f.bump(k)
	return *f.packages[k], *v, nil
}

func (f *fakeStore) RemovePackage(_ context.Context, tenantID, registryID, name, _, _ string) (cargopackage.Package, []cargopackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, name)
	if _, ok := f.packages[k]; !ok {
		return cargopackage.Package{}, nil, cargopackage.ErrNotFound
	}
	var out []cargopackage.Version
	for _, v := range f.versions[k] {
		if v.State == cargopackage.StateReady {
			f.removeLocked(k, v)
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		return cargopackage.Package{}, nil, cargopackage.ErrNotFound
	}
	f.bump(k)
	return *f.packages[k], out, nil
}

func (f *fakeStore) bump(k string) {
	f.packages[k].Revision++
	f.packages[k].UpdatedAt = time.Now()
}

func (f *fakeStore) RestoreVersion(_ context.Context, tenantID, registryID, name, version string, notBefore time.Time) (cargopackage.Package, cargopackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, name)
	if _, ok := f.packages[k]; !ok {
		return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrNotFound
	}
	v, err := f.version(k, version)
	if err != nil {
		return cargopackage.Package{}, cargopackage.Version{}, err
	}
	switch v.State {
	case cargopackage.StatePurged:
		return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrPurged
	case cargopackage.StateRemoved:
		if v.RemovedAt != nil && !v.RemovedAt.After(notBefore) {
			return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrRetentionEnded
		}
	default:
		return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrNotRemoved
	}
	v.State, v.RemovedAt = cargopackage.StateReady, nil
	delete(f.tombs, k+"|"+v.VersionKey)
	f.bump(k)
	return *f.packages[k], *v, nil
}

// unreferenced returns the blob keys of vs that no live version of the
// registry references. The caller holds the lock.
func (f *fakeStore) unreferenced(registryID string, vs []cargopackage.Version) []string {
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
				if other.ContentDigest == v.ContentDigest && other.State != cargopackage.StatePurged {
					referenced = true
				}
			}
		}
		if !referenced {
			keys = append(keys, cargopackage.BlobKey(registryID, v.ContentDigest))
		}
	}
	sort.Strings(keys)
	return keys
}

func (f *fakeStore) PurgeVersion(_ context.Context, tenantID, registryID, name, version, _ string, deleteBlobs func(context.Context, []string) error) (cargopackage.Package, cargopackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, name)
	if _, ok := f.packages[k]; !ok {
		f.mu.Unlock()
		return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrNotFound
	}
	v, err := f.version(k, version)
	if err != nil || v.State == cargopackage.StatePending {
		f.mu.Unlock()
		return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrNotFound
	}
	if v.State == cargopackage.StateReady {
		f.mu.Unlock()
		return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrNotRemoved
	}
	v.State = cargopackage.StatePurged
	f.tombs[k+"|"+v.VersionKey] = true
	pkg, got := *f.packages[k], *v
	keys := f.unreferenced(registryID, []cargopackage.Version{got})
	f.mu.Unlock()
	if deleteBlobs != nil && len(keys) > 0 {
		if err := deleteBlobs(context.Background(), keys); err != nil {
			return pkg, got, err
		}
	}
	return pkg, got, nil
}

func (f *fakeStore) PurgePackage(_ context.Context, tenantID, registryID, name, _ string, deleteBlobs func(context.Context, []string) error) (cargopackage.Package, []cargopackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, name)
	if _, ok := f.packages[k]; !ok {
		f.mu.Unlock()
		return cargopackage.Package{}, nil, cargopackage.ErrNotFound
	}
	var out []cargopackage.Version
	for _, v := range f.versions[k] {
		switch v.State {
		case cargopackage.StateReady:
			f.mu.Unlock()
			return cargopackage.Package{}, nil, cargopackage.ErrNotRemoved
		case cargopackage.StateRemoved, cargopackage.StatePurged:
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		f.mu.Unlock()
		return cargopackage.Package{}, nil, cargopackage.ErrNotFound
	}
	for _, v := range f.versions[k] {
		if v.State == cargopackage.StateRemoved {
			v.State = cargopackage.StatePurged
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

func (f *fakeStore) ListStalePending(_ context.Context, cutoff time.Time, _ int) ([]cargopackage.PendingClaim, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []cargopackage.PendingClaim
	for k, byVersion := range f.versions {
		for _, v := range byVersion {
			if v.State == cargopackage.StatePending && v.PendingSince != nil && v.PendingSince.Before(cutoff) {
				p := f.packages[k]
				out = append(out, cargopackage.PendingClaim{ID: k + "|" + v.VersionKey, TenantID: p.TenantID, RegistryID: p.RegistryID, Name: p.Name, Version: v.Version, Digest: v.ContentDigest, Since: *v.PendingSince})
			}
		}
	}
	return out, nil
}

func (f *fakeStore) ReapPending(context.Context, cargopackage.PendingClaim, time.Time, func(context.Context, []string) error) (bool, error) {
	return false, nil
}

func (f *fakeStore) AllVersionsPurged(_ context.Context, tenantID, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.packages {
		if p.TenantID != tenantID || cargopackage.NameKey(p.Name) != cargopackage.NameKey(name) {
			continue
		}
		for _, v := range f.versions[key(p.TenantID, p.RegistryID, p.Name)] {
			if v.State != cargopackage.StatePurged {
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
			held = held || v.State != cargopackage.StatePurged
		}
		if !held {
			continue
		}
		nameKey := cargopackage.NameKey(p.Name)
		for _, g := range globs {
			if regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(g), `\*`, ".*") + "$").MatchString(nameKey) {
				return reservations.HostedName{TenantID: p.TenantID, RegistryID: p.RegistryID, Name: nameKey}, true, nil
			}
		}
	}
	return reservations.HostedName{}, false, nil
}

// backdateRemovals moves the removal time of every removed version of the
// crate back by d, to pass a retention period.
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
