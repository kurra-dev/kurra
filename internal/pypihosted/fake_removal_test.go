package pypihosted_test

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// The removal side of fakeStore, with the semantics of the real store: files
// removed with a release share its removal time, a purge keeps the
// tombstone, and the blobs a purge deletes are the ones no live file still
// references.

// removeRelease removes rel and its ready files and tombstones the version.
// The caller holds the lock.
func (f *fakeStore) removeRelease(key string, rel *pypipackage.Release) int {
	now := time.Now()
	rel.State, rel.RemovedAt = pypipackage.ReleaseRemoved, &now
	n := 0
	for _, file := range f.files[key] {
		if file.ReleaseID == rel.ID && file.State == pypipackage.StateReady {
			file.State, file.RemovedAt = pypipackage.StateRemoved, &now
			n++
		}
	}
	f.tombs[key+"|"+rel.CanonicalVersion] = true
	return n
}

func (f *fakeStore) RemovePackage(_ context.Context, tenantID, registryID, name, _, _ string) ([]pypipackage.Release, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := pkgKey(tenantID, registryID, name)
	var out []pypipackage.Release
	total := 0
	for _, rel := range f.releases[key] {
		if rel.State == pypipackage.ReleaseActive {
			total += f.removeRelease(key, rel)
			out = append(out, *rel)
		}
	}
	if len(out) == 0 {
		return nil, 0, pypipackage.ErrNotFound
	}
	f.packages[key].Revision++
	return out, total, nil
}

func (f *fakeStore) RemoveFile(_ context.Context, tenantID, registryID, name, filename, _ string) (pypipackage.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := pkgKey(tenantID, registryID, name)
	file, ok := f.files[key][filename]
	if !ok || file.State != pypipackage.StateReady {
		return pypipackage.File{}, pypipackage.ErrNotFound
	}
	now := time.Now()
	file.State, file.RemovedAt = pypipackage.StateRemoved, &now
	f.packages[key].Revision++
	return *file, nil
}

// checkRestorable is the real store's restore rule.
func checkRestorable(state, removed, purged string, removedAt *time.Time, notBefore time.Time) error {
	switch state {
	case purged:
		return pypipackage.ErrPurged
	case removed:
		if removedAt != nil && !removedAt.After(notBefore) {
			return pypipackage.ErrRetentionEnded
		}
		return nil
	}
	return pypipackage.ErrNotRemoved
}

func (f *fakeStore) release(key, version string) (*pypipackage.Release, error) {
	canonical, err := tombstones.CanonicalVersion(registries.PyPI, version)
	if err != nil {
		return nil, pypipackage.ErrNotFound
	}
	rel, ok := f.releases[key][canonical]
	if !ok {
		return nil, pypipackage.ErrNotFound
	}
	return rel, nil
}

func (f *fakeStore) RestoreRelease(_ context.Context, tenantID, registryID, name, version string, notBefore time.Time) (pypipackage.Release, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := pkgKey(tenantID, registryID, name)
	rel, err := f.release(key, version)
	if err != nil {
		return pypipackage.Release{}, 0, err
	}
	if err := checkRestorable(rel.State, pypipackage.ReleaseRemoved, pypipackage.ReleasePurged, rel.RemovedAt, notBefore); err != nil {
		return pypipackage.Release{}, 0, err
	}
	n := 0
	for _, file := range f.files[key] {
		if file.ReleaseID == rel.ID && file.State == pypipackage.StateRemoved && file.RemovedAt != nil && file.RemovedAt.Equal(*rel.RemovedAt) {
			file.State, file.RemovedAt = pypipackage.StateReady, nil
			n++
		}
	}
	rel.State, rel.RemovedAt = pypipackage.ReleaseActive, nil
	delete(f.tombs, key+"|"+rel.CanonicalVersion)
	f.packages[key].Revision++
	return *rel, n, nil
}

func (f *fakeStore) RestoreFile(_ context.Context, tenantID, registryID, name, filename string, notBefore time.Time) (pypipackage.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := pkgKey(tenantID, registryID, name)
	file, ok := f.files[key][filename]
	if !ok {
		return pypipackage.File{}, pypipackage.ErrNotFound
	}
	if err := checkRestorable(file.State, pypipackage.StateRemoved, pypipackage.StatePurged, file.RemovedAt, notBefore); err != nil {
		return pypipackage.File{}, err
	}
	for _, rel := range f.releases[key] {
		if rel.ID != file.ReleaseID {
			continue
		}
		if rel.State != pypipackage.ReleaseActive {
			return pypipackage.File{}, pypipackage.ErrReleaseNotActive
		}
	}
	if file.FileType == pypipackage.FileTypeSdist {
		for _, other := range f.files[key] {
			if other.ReleaseID == file.ReleaseID && other.FileType == pypipackage.FileTypeSdist &&
				(other.State == pypipackage.StatePending || other.State == pypipackage.StateReady) {
				return pypipackage.File{}, pypipackage.ErrSdistExists
			}
		}
	}
	file.State, file.RemovedAt = pypipackage.StateReady, nil
	f.packages[key].Revision++
	return *file, nil
}

// purgeBlobs deletes the content keys of files that no live file of the
// registry references. The caller holds the lock.
func (f *fakeStore) purgeBlobs(tenantID, registryID string, files []*pypipackage.File, deleteBlobs func(ctx context.Context, keys []string) error) error {
	var keys []string
	seen := map[string]bool{}
	for _, file := range files {
		for _, digest := range []string{file.SHA256, file.MetadataSHA256, file.ProvenanceSHA256} {
			if digest == "" || seen[digest] {
				continue
			}
			seen[digest] = true
			if !f.referenced(tenantID, registryID, digest) {
				keys = append(keys, pypipackage.BlobKey(registryID, digest))
			}
		}
	}
	if len(keys) == 0 || deleteBlobs == nil {
		return nil
	}
	sort.Strings(keys)
	return deleteBlobs(context.Background(), keys)
}

func (f *fakeStore) referenced(tenantID, registryID, digest string) bool {
	prefix := tenantID + "/" + registryID + "/"
	for key, files := range f.files {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		for _, file := range files {
			if file.State != pypipackage.StatePurged && (file.SHA256 == digest || file.MetadataSHA256 == digest || file.ProvenanceSHA256 == digest) {
				return true
			}
		}
	}
	return false
}

// purgeRelease marks rel purged and returns its purged files.
func (f *fakeStore) purgeRelease(key string, rel *pypipackage.Release) ([]*pypipackage.File, error) {
	switch rel.State {
	case pypipackage.ReleaseActive:
		return nil, pypipackage.ErrNotRemoved
	case pypipackage.ReleaseRemoved:
		for _, file := range f.files[key] {
			if file.ReleaseID == rel.ID && file.State == pypipackage.StatePending {
				return nil, pypipackage.ErrFilePending
			}
		}
		rel.State = pypipackage.ReleasePurged
		for _, file := range f.files[key] {
			if file.ReleaseID == rel.ID && file.State == pypipackage.StateRemoved {
				file.State = pypipackage.StatePurged
			}
		}
	}
	var out []*pypipackage.File
	for _, file := range f.files[key] {
		if file.ReleaseID == rel.ID && file.State == pypipackage.StatePurged {
			out = append(out, file)
		}
	}
	return out, nil
}

func (f *fakeStore) PurgeRelease(_ context.Context, tenantID, registryID, name, version, _ string, deleteBlobs func(context.Context, []string) error) (pypipackage.Release, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := pkgKey(tenantID, registryID, name)
	rel, err := f.release(key, version)
	if err != nil {
		return pypipackage.Release{}, 0, err
	}
	files, err := f.purgeRelease(key, rel)
	if err != nil {
		return pypipackage.Release{}, 0, err
	}
	return *rel, len(files), f.purgeBlobs(tenantID, registryID, files, deleteBlobs)
}

func (f *fakeStore) PurgePackage(_ context.Context, tenantID, registryID, name, _ string, deleteBlobs func(context.Context, []string) error) ([]pypipackage.Release, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := pkgKey(tenantID, registryID, name)
	if len(f.releases[key]) == 0 {
		return nil, 0, pypipackage.ErrNotFound
	}
	for _, rel := range f.releases[key] {
		if rel.State == pypipackage.ReleaseActive {
			return nil, 0, pypipackage.ErrNotRemoved
		}
	}
	var out []pypipackage.Release
	var all []*pypipackage.File
	for _, rel := range f.releases[key] {
		files, err := f.purgeRelease(key, rel)
		if err != nil {
			return nil, 0, err
		}
		all = append(all, files...)
		out = append(out, *rel)
	}
	return out, len(all), f.purgeBlobs(tenantID, registryID, all, deleteBlobs)
}

func (f *fakeStore) PurgeFile(_ context.Context, tenantID, registryID, name, filename, _ string, deleteBlobs func(context.Context, []string) error) (pypipackage.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := pkgKey(tenantID, registryID, name)
	file, ok := f.files[key][filename]
	if !ok {
		return pypipackage.File{}, pypipackage.ErrNotFound
	}
	switch file.State {
	case pypipackage.StatePurged:
	case pypipackage.StateRemoved:
		file.State = pypipackage.StatePurged
	default:
		return pypipackage.File{}, pypipackage.ErrNotRemoved
	}
	return *file, f.purgeBlobs(tenantID, registryID, []*pypipackage.File{file}, deleteBlobs)
}

func (f *fakeStore) ListStalePending(_ context.Context, cutoff time.Time, _ int) ([]pypipackage.PendingClaim, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []pypipackage.PendingClaim
	for _, files := range f.files {
		for _, file := range files {
			if file.State == pypipackage.StatePending && file.PendingSince != nil && file.PendingSince.Before(cutoff) {
				out = append(out, pypipackage.PendingClaim{ID: file.ID, Filename: file.Filename, Version: file.Version, Since: *file.PendingSince})
			}
		}
	}
	return out, nil
}

func (f *fakeStore) ReapPending(context.Context, pypipackage.PendingClaim, time.Time, func(context.Context, []string) error) (bool, error) {
	return false, nil
}

// FindHostedName treats every tenant of the fake as one organisation.
func (f *fakeStore) FindHostedName(_ context.Context, _ reservations.NameScope, _ string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for key, p := range f.packages {
		if p.RegistryID == excludeRegistryID {
			continue
		}
		held := false
		for _, file := range f.files[key] {
			held = held || file.State != pypipackage.StatePurged
		}
		if !held {
			continue
		}
		for _, g := range globs {
			if regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(g), `\*`, ".*") + "$").MatchString(p.NormalizedName) {
				return reservations.HostedName{TenantID: p.TenantID, RegistryID: p.RegistryID, Name: p.NormalizedName}, true, nil
			}
		}
	}
	return reservations.HostedName{}, false, nil
}

func (f *fakeStore) AllVersionsPurged(_ context.Context, tenantID, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for key, files := range f.files {
		if !strings.HasPrefix(key, tenantID+"/") || !strings.HasSuffix(key, "/"+name) {
			continue
		}
		for _, file := range files {
			if file.State != pypipackage.StatePurged {
				return false, nil
			}
		}
	}
	return true, nil
}

// backdate moves the removal of a project's releases and files back by d, to
// age them past a retention period.
func (f *fakeStore) backdate(tenantID, registryID, name string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := pkgKey(tenantID, registryID, name)
	shift := func(t **time.Time) {
		if *t != nil {
			v := (**t).Add(-d)
			*t = &v
		}
	}
	// Files share their release's removal time pointer value, so shift by
	// value to keep them equal.
	shifted := map[time.Time]time.Time{}
	move := func(t **time.Time) {
		if *t == nil {
			return
		}
		old := **t
		if to, ok := shifted[old]; ok {
			*t = &to
			return
		}
		shift(t)
		shifted[old] = **t
	}
	for _, rel := range f.releases[key] {
		move(&rel.RemovedAt)
	}
	for _, file := range f.files[key] {
		move(&file.RemovedAt)
	}
}
