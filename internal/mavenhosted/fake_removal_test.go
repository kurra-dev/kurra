package mavenhosted_test

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// digests returns the distinct content digests of a version's files.
func (f *fakeStore) digests(v *fakeVersion) []string {
	var out []string
	seen := map[string]bool{}
	for _, file := range v.files {
		if d := file.f.ContentDigest; d != "" && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

// unreferenced returns the object keys of the digests no file of a live
// version of the registry references.
func (f *fakeStore) unreferenced(registryID string, digests []string) []string {
	var keys []string
	for _, d := range digests {
		referenced := false
		for _, p := range f.pkgs {
			if p.pkg.RegistryID != registryID {
				continue
			}
			for _, v := range p.versions {
				if v.v.State == mavenpackage.StatePurged {
					continue
				}
				for _, file := range v.files {
					if file.f.ContentDigest == d {
						referenced = true
					}
				}
			}
		}
		if !referenced {
			keys = append(keys, mavenpackage.BlobKey(registryID, d))
		}
	}
	return keys
}

func (f *fakeStore) RestoreVersion(_ context.Context, tenantID, registryID, groupID, artifactID, version string, notBefore time.Time) (mavenpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, v, ok := f.version(tenantID, registryID, groupID, artifactID, version)
	if !ok {
		return mavenpackage.Version{}, mavenpackage.ErrNotFound
	}
	switch v.v.State {
	case mavenpackage.StatePurged:
		return mavenpackage.Version{}, mavenpackage.ErrPurged
	case mavenpackage.StateRemoved:
	default:
		return mavenpackage.Version{}, mavenpackage.ErrNotRemoved
	}
	if v.v.RemovedAt != nil && !v.v.RemovedAt.After(notBefore) {
		return mavenpackage.Version{}, mavenpackage.ErrRetentionEnded
	}
	v.v.State, v.v.RemovedAt, v.v.RemovedBy = mavenpackage.StateReady, nil, ""
	delete(f.tombs, pkgKey(tenantID, registryID, groupID, artifactID)+"|"+v.v.VersionKey)
	f.bump(p)
	return v.v, nil
}

func (f *fakeStore) PurgeVersion(ctx context.Context, tenantID, registryID, groupID, artifactID, version, _ string, deleteBlobs mavenpackage.BlobDeleter) (mavenpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, v, ok := f.version(tenantID, registryID, groupID, artifactID, version)
	if !ok {
		return mavenpackage.Version{}, mavenpackage.ErrNotFound
	}
	switch v.v.State {
	case mavenpackage.StateRemoved:
		v.v.State = mavenpackage.StatePurged
	case mavenpackage.StatePurged:
	default:
		return mavenpackage.Version{}, mavenpackage.ErrNotRemoved
	}
	digests := f.digests(v)
	for path, file := range v.files {
		if file.f.State == mavenpackage.FileStatePending {
			delete(v.files, path)
		}
	}
	if deleteBlobs != nil {
		if err := deleteBlobs(ctx, f.unreferenced(registryID, digests)); err != nil {
			return v.v, err
		}
	}
	return v.v, nil
}

func (f *fakeStore) ListStalePending(_ context.Context, cutoff time.Time, limit int) ([]mavenpackage.PendingClaim, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []mavenpackage.PendingClaim
	for _, p := range f.pkgs {
		for _, v := range p.versions {
			for _, file := range v.files {
				if file.f.State == mavenpackage.FileStatePending && file.f.ClaimedAt.Before(cutoff) && len(out) < limit {
					out = append(out, mavenpackage.PendingClaim{
						ID: file.f.ID, TenantID: p.pkg.TenantID, RegistryID: p.pkg.RegistryID, GroupID: p.pkg.GroupID,
						ArtifactID: p.pkg.ArtifactID, Version: v.v.Version, Path: file.f.Path, Digest: file.f.ContentDigest, Since: file.f.ClaimedAt,
					})
				}
			}
		}
	}
	return out, nil
}

func (f *fakeStore) ReapPending(ctx context.Context, claim mavenpackage.PendingClaim, cutoff time.Time, deleteBlobs mavenpackage.BlobDeleter) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.pkgs {
		for _, v := range p.versions {
			for path, file := range v.files {
				if file.f.ID != claim.ID || p.pkg.TenantID != claim.TenantID {
					continue
				}
				if file.f.State != mavenpackage.FileStatePending || !file.f.ClaimedAt.Before(cutoff) {
					return false, nil
				}
				delete(v.files, path)
				if file.f.BuildID != "" {
					for k, b := range v.builds {
						if b.b.ID == file.f.BuildID && b.b.State == mavenpackage.BuildStaged && f.pending(v, b.b.ID) == 0 && !f.hasFiles(v, b.b.ID) {
							delete(v.builds, k)
						}
					}
				}
				if v.v.State == mavenpackage.StateStaged && len(v.files) == 0 && len(v.builds) == 0 {
					delete(p.versions, v.v.VersionKey)
				}
				if len(p.versions) == 0 {
					delete(f.pkgs, pkgKey(p.pkg.TenantID, p.pkg.RegistryID, p.pkg.GroupID, p.pkg.ArtifactID))
				}
				if deleteBlobs != nil {
					return true, deleteBlobs(ctx, f.unreferenced(claim.RegistryID, []string{file.f.ContentDigest}))
				}
				return true, nil
			}
		}
	}
	return false, nil
}

func (f *fakeStore) hasFiles(v *fakeVersion, buildID string) bool {
	for _, file := range v.files {
		if file.f.BuildID == buildID {
			return true
		}
	}
	return false
}

func (f *fakeStore) AllVersionsPurged(_ context.Context, tenantID, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	groupID, artifactID, _ := strings.Cut(name, ":")
	for _, p := range f.pkgs {
		if p.pkg.TenantID != tenantID || p.pkg.GroupID != groupID || p.pkg.ArtifactID != artifactID {
			continue
		}
		for _, v := range p.versions {
			if v.v.State != mavenpackage.StatePurged {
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
	for _, p := range f.pkgs {
		if p.pkg.RegistryID == excludeRegistryID {
			continue
		}
		held := false
		for _, v := range p.versions {
			held = held || v.v.State != mavenpackage.StatePurged
		}
		if !held {
			continue
		}
		for _, g := range globs {
			if regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(g), `\*`, ".*") + "$").MatchString(strings.ToLower(p.pkg.GroupID)) {
				return reservations.HostedName{TenantID: p.pkg.TenantID, RegistryID: p.pkg.RegistryID, Name: p.pkg.GroupID + ":" + p.pkg.ArtifactID}, true, nil
			}
		}
	}
	return reservations.HostedName{}, false, nil
}

// backdateRemovals moves the removal time of a package's removed versions back
// by d, to pass a retention period.
func (f *fakeStore) backdateRemovals(tenantID, registryID, groupID, artifactID string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pkgs[pkgKey(tenantID, registryID, groupID, artifactID)]
	if !ok {
		return
	}
	for _, v := range p.versions {
		if v.v.RemovedAt != nil {
			t := v.v.RemovedAt.Add(-d)
			v.v.RemovedAt = &t
		}
	}
}

// backdateClaims moves the claim time of every pending file of the registry
// back by d, as if the deploys had stalled that long.
func (f *fakeStore) backdateClaims(tenantID, registryID string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.pkgs {
		if p.pkg.TenantID != tenantID || p.pkg.RegistryID != registryID {
			continue
		}
		for _, v := range p.versions {
			for _, file := range v.files {
				if file.f.State == mavenpackage.FileStatePending {
					file.f.ClaimedAt = file.f.ClaimedAt.Add(-d)
				}
			}
		}
	}
}
