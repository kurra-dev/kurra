package composerhosted_test

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// The removal side of fakeStore, with the semantics of the real store: a
// removal tombstones a release's normalized version, a dev version is never
// tombstoned and takes the uploads it superseded with it, a purge keeps the
// tombstone, and the blobs a purge deletes are the ones no live row still
// references.

// uploads returns the non-pending uploads of the version spelled version, in
// any state, newest first. The caller holds the lock.
func (f *fakeStore) uploads(k, version string) []*composerpackage.Version {
	versionKey, dev, err := composerpackage.ParseVersion(version)
	if err != nil {
		return nil
	}
	var out []*composerpackage.Version
	for _, v := range f.versions[k] {
		if v.VersionKey == versionKey && v.Dev == dev && v.State != composerpackage.StatePending {
			out = append(out, v)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].PublishedAt.After(out[j].PublishedAt) })
	return out
}

func (f *fakeStore) removeLocked(k string, v *composerpackage.Version, by string) {
	now := f.now()
	v.State, v.RemovedAt, v.RemovedBy = composerpackage.StateRemoved, &now, by
	if v.Dev {
		for _, other := range f.versions[k] {
			if other.Dev && other.VersionKey == v.VersionKey && other.State == composerpackage.StateSuperseded {
				at := now
				other.State, other.RemovedAt, other.RemovedBy = composerpackage.StateRemoved, &at, by
			}
		}
		return
	}
	f.tombs[k+"|"+v.VersionKey] = true
}

func (f *fakeStore) RemoveVersion(_ context.Context, tenantID, registryID, vendor, name, version, by, _ string) (composerpackage.Package, composerpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, vendor, name)
	pkg, ok := f.packages[k]
	if !ok {
		return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrNotFound
	}
	for _, v := range f.uploads(k, version) {
		if v.State == composerpackage.StateReady {
			f.removeLocked(k, v, by)
			f.bump(pkg)
			return *pkg, *v, nil
		}
	}
	return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrNotFound
}

func (f *fakeStore) RemovePackage(_ context.Context, tenantID, registryID, vendor, name, by, _ string) (composerpackage.Package, []composerpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, vendor, name)
	pkg, ok := f.packages[k]
	if !ok {
		return composerpackage.Package{}, nil, composerpackage.ErrNotFound
	}
	var out []composerpackage.Version
	for _, v := range f.versions[k] {
		if v.State == composerpackage.StateReady {
			f.removeLocked(k, v, by)
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		return composerpackage.Package{}, nil, composerpackage.ErrNotFound
	}
	f.bump(pkg)
	return *pkg, out, nil
}

func (f *fakeStore) RestoreVersion(_ context.Context, tenantID, registryID, vendor, name, version string, notBefore time.Time) (composerpackage.Package, composerpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, vendor, name)
	pkg, ok := f.packages[k]
	if !ok {
		return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrNotFound
	}
	rows := f.uploads(k, version)
	if len(rows) == 0 {
		return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrNotFound
	}
	var target *composerpackage.Version
	purged := false
	for _, v := range rows {
		switch v.State {
		case composerpackage.StateReady:
			if v.Dev {
				return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrVersionExists
			}
			return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrNotRemoved
		case composerpackage.StateRemoved:
			if target == nil {
				target = v
			}
		case composerpackage.StatePurged:
			purged = true
		}
	}
	switch {
	case target == nil && purged:
		return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrPurged
	case target == nil:
		return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrNotFound
	}
	if target.Dev {
		for _, v := range f.versions[k] {
			if v.Dev && v.VersionKey == target.VersionKey && v.State == composerpackage.StatePending {
				return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrVersionPending
			}
		}
	}
	if target.RemovedAt != nil && !target.RemovedAt.After(notBefore) {
		return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrRetentionEnded
	}
	if target.Dev {
		for _, v := range rows {
			if v != target && v.State == composerpackage.StateRemoved && v.RemovedAt != nil && target.RemovedAt != nil && v.RemovedAt.Equal(*target.RemovedAt) {
				at := f.now()
				v.State, v.RemovedAt, v.RemovedBy = composerpackage.StateSuperseded, &at, ""
			}
		}
	} else {
		delete(f.tombs, k+"|"+target.VersionKey)
	}
	target.State, target.RemovedAt, target.RemovedBy = composerpackage.StateReady, nil, ""
	f.bump(pkg)
	return *pkg, *target, nil
}

// unreferenced returns the blob keys of vs that no live row of the registry
// references. The caller holds the lock.
func (f *fakeStore) unreferenced(registryID string, vs []composerpackage.Version) []string {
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
				if other.ContentDigest == v.ContentDigest && other.State != composerpackage.StatePurged {
					referenced = true
				}
			}
		}
		if !referenced {
			keys = append(keys, composerpackage.BlobKey(registryID, v.ContentDigest))
		}
	}
	sort.Strings(keys)
	return keys
}

// purgeLocked purges the removed rows of rows and returns the rows a purge
// acted on, or the error for a set it must refuse.
func (f *fakeStore) purgeLocked(k string, rows []*composerpackage.Version) ([]composerpackage.Version, error) {
	var affected []*composerpackage.Version
	live := false
	for _, v := range rows {
		switch v.State {
		case composerpackage.StateRemoved, composerpackage.StatePurged:
			affected = append(affected, v)
		case composerpackage.StateReady, composerpackage.StateSuperseded:
			live = true
		}
	}
	switch {
	case len(affected) == 0 && live:
		return nil, composerpackage.ErrNotRemoved
	case len(affected) == 0:
		return nil, composerpackage.ErrNotFound
	}
	out := make([]composerpackage.Version, len(affected))
	for i, v := range affected {
		if v.State == composerpackage.StateRemoved {
			v.State = composerpackage.StatePurged
			if !v.Dev {
				f.tombs[k+"|"+v.VersionKey] = true
			}
		}
		out[i] = *v
	}
	return out, nil
}

func (f *fakeStore) PurgeVersion(_ context.Context, tenantID, registryID, vendor, name, version, _ string, deleteBlobs func(context.Context, []string) error) (composerpackage.Package, composerpackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, vendor, name)
	pkg, ok := f.packages[k]
	if !ok {
		f.mu.Unlock()
		return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrNotFound
	}
	affected, err := f.purgeLocked(k, f.uploads(k, version))
	if err != nil {
		f.mu.Unlock()
		return composerpackage.Package{}, composerpackage.Version{}, err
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

func (f *fakeStore) PurgePackage(_ context.Context, tenantID, registryID, vendor, name, _ string, deleteBlobs func(context.Context, []string) error) (composerpackage.Package, []composerpackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, vendor, name)
	pkg, ok := f.packages[k]
	if !ok {
		f.mu.Unlock()
		return composerpackage.Package{}, nil, composerpackage.ErrNotFound
	}
	var rows []*composerpackage.Version
	for _, v := range f.versions[k] {
		if v.State == composerpackage.StateReady || v.State == composerpackage.StateSuperseded {
			f.mu.Unlock()
			return composerpackage.Package{}, nil, composerpackage.ErrNotRemoved
		}
		if v.State != composerpackage.StatePending {
			rows = append(rows, v)
		}
	}
	affected, err := f.purgeLocked(k, rows)
	if err != nil {
		f.mu.Unlock()
		return composerpackage.Package{}, nil, err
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

func (f *fakeStore) ListStalePending(context.Context, time.Time, int) ([]composerpackage.PendingClaim, error) {
	return nil, nil
}

func (f *fakeStore) ReapPending(context.Context, composerpackage.PendingClaim, time.Time, func(context.Context, []string) error) (bool, error) {
	return false, nil
}

func (f *fakeStore) AllVersionsPurged(_ context.Context, tenantID, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	want := strings.ToLower(name)
	for k, p := range f.packages {
		if p.TenantID != tenantID || strings.ToLower(p.Vendor+"/"+p.Name) != want {
			continue
		}
		for _, v := range f.versions[k] {
			if v.State != composerpackage.StatePurged {
				return false, nil
			}
		}
	}
	return true, nil
}

// FindHostedName treats every tenant of the fake as one organisation and
// matches the globs against the vendor.
func (f *fakeStore) FindHostedName(_ context.Context, _ reservations.NameScope, _ string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, p := range f.packages {
		if p.RegistryID == excludeRegistryID {
			continue
		}
		held := false
		for _, v := range f.versions[k] {
			held = held || (v.State != composerpackage.StatePurged && v.State != composerpackage.StatePending)
		}
		if !held {
			continue
		}
		for _, g := range globs {
			if regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(g), `\*`, ".*") + "$").MatchString(p.Vendor) {
				return reservations.HostedName{TenantID: p.TenantID, RegistryID: p.RegistryID, Name: p.Vendor + "/" + p.Name}, true, nil
			}
		}
	}
	return reservations.HostedName{}, false, nil
}

// backdateRemovals moves the removal time of every removed upload of the
// package back by d, to pass a retention period.
func (f *fakeStore) backdateRemovals(tenantID, registryID, vendor, name string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.versions[key(tenantID, registryID, vendor, name)] {
		if v.State == composerpackage.StateRemoved && v.RemovedAt != nil {
			t := v.RemovedAt.Add(-d)
			v.RemovedAt = &t
		}
	}
}
