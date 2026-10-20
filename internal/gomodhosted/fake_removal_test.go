package gomodhosted_test

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// The removal side of fakeStore, with the semantics of the real store: a
// removal tombstones the canonical version under the case-folded module path,
// a purge keeps the tombstone, and the blobs a purge deletes are the ones no
// live version still references.

// escapedPath is the GOPROXY-escaped form of a module path.
func escapedPath(modulePath string) string {
	escaped, err := module.EscapePath(modulePath)
	if err != nil {
		panic(err)
	}
	return escaped
}

// foldedPath is the case-folded module path of an escaped one: the name
// tombstones are keyed on.
func foldedPath(escapedModule string) string {
	return strings.ReplaceAll(escapedModule, "!", "")
}

// tombKey is the key of a tombstone: the case-folded path, so letter-case
// spellings of a module path share it.
func tombKey(tenantID, registryID, escapedModule, versionKey string) string {
	return tenantID + "/" + registryID + "/" + foldedPath(escapedModule) + "|" + versionKey
}

// version finds a version of the module by any spelling of it. The caller
// holds the lock.
func (f *fakeStore) version(k, version string) (*gomodpackage.Version, error) {
	versionKey, err := gomodpackage.VersionKey(version)
	if err != nil {
		return nil, gomodpackage.ErrNotFound
	}
	v, ok := f.versions[k][versionKey]
	if !ok {
		return nil, gomodpackage.ErrNotFound
	}
	return v, nil
}

func (f *fakeStore) removeLocked(tenantID, registryID, escapedModule string, v *gomodpackage.Version, by string) {
	now := time.Now()
	v.State, v.RemovedAt, v.RemovedBy = gomodpackage.StateRemoved, &now, by
	f.tombs[tombKey(tenantID, registryID, escapedModule, v.VersionKey)] = true
}

func (f *fakeStore) RemoveVersion(_ context.Context, tenantID, registryID, escapedModule, version, by, _ string) (gomodpackage.Package, gomodpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, escapedModule)
	if _, ok := f.packages[k]; !ok {
		return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrNotFound
	}
	v, err := f.version(k, version)
	if err != nil || v.State != gomodpackage.StateReady {
		return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrNotFound
	}
	f.removeLocked(tenantID, registryID, escapedModule, v, by)
	f.packages[k].UpdatedAt = time.Now()
	return *f.packages[k], *v, nil
}

func (f *fakeStore) RemovePackage(_ context.Context, tenantID, registryID, escapedModule, by, _ string) (gomodpackage.Package, []gomodpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, escapedModule)
	if _, ok := f.packages[k]; !ok {
		return gomodpackage.Package{}, nil, gomodpackage.ErrNotFound
	}
	var out []gomodpackage.Version
	for _, v := range f.versions[k] {
		if v.State == gomodpackage.StateReady {
			f.removeLocked(tenantID, registryID, escapedModule, v, by)
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		return gomodpackage.Package{}, nil, gomodpackage.ErrNotFound
	}
	f.packages[k].UpdatedAt = time.Now()
	return *f.packages[k], out, nil
}

func (f *fakeStore) RestoreVersion(_ context.Context, tenantID, registryID, escapedModule, version string, notBefore time.Time) (gomodpackage.Package, gomodpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, escapedModule)
	if _, ok := f.packages[k]; !ok {
		return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrNotFound
	}
	v, err := f.version(k, version)
	if err != nil {
		return gomodpackage.Package{}, gomodpackage.Version{}, err
	}
	switch v.State {
	case gomodpackage.StatePurged:
		return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrPurged
	case gomodpackage.StateRemoved:
		if v.RemovedAt != nil && !v.RemovedAt.After(notBefore) {
			return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrRetentionEnded
		}
	case gomodpackage.StateReady:
		return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrNotRemoved
	default:
		return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrNotFound
	}
	v.State, v.RemovedAt, v.RemovedBy = gomodpackage.StateReady, nil, ""
	delete(f.tombs, tombKey(tenantID, registryID, escapedModule, v.VersionKey))
	f.packages[k].UpdatedAt = time.Now()
	return *f.packages[k], *v, nil
}

// unreferenced returns the blob keys of vs that no live version of the
// registry references. The caller holds the lock.
func (f *fakeStore) unreferenced(registryID string, vs []gomodpackage.Version) []string {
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
				if other.ContentDigest == v.ContentDigest && other.State != gomodpackage.StatePurged {
					referenced = true
				}
			}
		}
		if !referenced {
			keys = append(keys, gomodpackage.BlobKey(registryID, v.ContentDigest))
		}
	}
	sort.Strings(keys)
	return keys
}

func (f *fakeStore) PurgeVersion(_ context.Context, tenantID, registryID, escapedModule, version, _ string, deleteBlobs func(context.Context, []string) error) (gomodpackage.Package, gomodpackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, escapedModule)
	if _, ok := f.packages[k]; !ok {
		f.mu.Unlock()
		return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrNotFound
	}
	v, err := f.version(k, version)
	if err != nil || v.State == gomodpackage.StatePending {
		f.mu.Unlock()
		return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrNotFound
	}
	if v.State == gomodpackage.StateReady {
		f.mu.Unlock()
		return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrNotRemoved
	}
	v.State = gomodpackage.StatePurged
	f.tombs[tombKey(tenantID, registryID, escapedModule, v.VersionKey)] = true
	pkg, got := *f.packages[k], *v
	keys := f.unreferenced(registryID, []gomodpackage.Version{got})
	f.mu.Unlock()
	if deleteBlobs != nil && len(keys) > 0 {
		if err := deleteBlobs(context.Background(), keys); err != nil {
			return pkg, got, err
		}
	}
	return pkg, got, nil
}

func (f *fakeStore) PurgePackage(_ context.Context, tenantID, registryID, escapedModule, _ string, deleteBlobs func(context.Context, []string) error) (gomodpackage.Package, []gomodpackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, escapedModule)
	if _, ok := f.packages[k]; !ok {
		f.mu.Unlock()
		return gomodpackage.Package{}, nil, gomodpackage.ErrNotFound
	}
	var out []gomodpackage.Version
	for _, v := range f.versions[k] {
		switch v.State {
		case gomodpackage.StateReady:
			f.mu.Unlock()
			return gomodpackage.Package{}, nil, gomodpackage.ErrNotRemoved
		case gomodpackage.StateRemoved, gomodpackage.StatePurged:
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		f.mu.Unlock()
		return gomodpackage.Package{}, nil, gomodpackage.ErrNotFound
	}
	for _, v := range f.versions[k] {
		if v.State == gomodpackage.StateRemoved {
			v.State = gomodpackage.StatePurged
			f.tombs[tombKey(tenantID, registryID, escapedModule, v.VersionKey)] = true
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

func (f *fakeStore) ListStalePending(context.Context, time.Time, int) ([]gomodpackage.PendingClaim, error) {
	return nil, nil
}

func (f *fakeStore) ReapPending(context.Context, gomodpackage.PendingClaim, time.Time, func(context.Context, []string) error) (bool, error) {
	return false, nil
}

func (f *fakeStore) AllVersionsPurged(_ context.Context, tenantID, modulePath string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	want := strings.ToLower(modulePath)
	for k, p := range f.packages {
		if p.TenantID != tenantID || foldedPath(p.EscapedModule) != want {
			continue
		}
		for _, v := range f.versions[k] {
			if v.State != gomodpackage.StatePurged {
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
			held = held || v.State != gomodpackage.StatePurged
		}
		if !held {
			continue
		}
		folded := strings.ReplaceAll(p.EscapedModule, "!", "")
		for _, g := range globs {
			if regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(g), `\*`, ".*") + "$").MatchString(folded) {
				return reservations.HostedName{TenantID: p.TenantID, RegistryID: p.RegistryID, Name: folded}, true, nil
			}
		}
	}
	return reservations.HostedName{}, false, nil
}

// backdateRemovals moves the removal time of every removed version of the
// module back by d, to pass a retention period.
func (f *fakeStore) backdateRemovals(tenantID, registryID, escapedModule string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.versions[key(tenantID, registryID, escapedModule)] {
		if v.RemovedAt != nil {
			t := v.RemovedAt.Add(-d)
			v.RemovedAt = &t
		}
	}
}
