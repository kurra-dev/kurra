package terraformhosted_test

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// The removal side of the fake stores, with the semantics of the real ones: a
// removal tombstones the canonical version, a purge keeps the tombstone, and
// the objects a purge deletes are the ones no live row of the same store still
// references.

// moduleRow returns the non-pending row of the version spelled version. The
// caller holds the lock.
func (f *fakeStore) moduleRow(k, version string) *terraformpackage.Version {
	versionKey, err := terraformpackage.VersionKey(version)
	if err != nil {
		return nil
	}
	if v, ok := f.versions[k][versionKey]; ok && v.State != terraformpackage.StatePending {
		return v
	}
	return nil
}

func (f *fakeStore) removeLocked(k string, v *terraformpackage.Version, by string) {
	now := time.Now()
	v.State, v.RemovedAt, v.RemovedBy = terraformpackage.StateRemoved, &now, by
	f.tombs[k+"|"+v.VersionKey] = tombstones.KindRemoved
}

func (f *fakeStore) RemoveVersion(_ context.Context, tenantID, registryID, ns, name, system, version, by, _ string) (terraformpackage.Package, terraformpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := pkgKey(tenantID, registryID, ns, name, system)
	pkg, ok := f.packages[k]
	if !ok {
		return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrNotFound
	}
	v := f.moduleRow(k, version)
	if v == nil || v.State != terraformpackage.StateReady {
		return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrNotFound
	}
	f.removeLocked(k, v, by)
	pkg.UpdatedAt = time.Now()
	return *pkg, *v, nil
}

func (f *fakeStore) RemovePackage(_ context.Context, tenantID, registryID, ns, name, system, by, _ string) (terraformpackage.Package, []terraformpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := pkgKey(tenantID, registryID, ns, name, system)
	pkg, ok := f.packages[k]
	if !ok {
		return terraformpackage.Package{}, nil, terraformpackage.ErrNotFound
	}
	var out []terraformpackage.Version
	for _, v := range f.versions[k] {
		if v.State == terraformpackage.StateReady {
			f.removeLocked(k, v, by)
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		return terraformpackage.Package{}, nil, terraformpackage.ErrNotFound
	}
	pkg.UpdatedAt = time.Now()
	return *pkg, out, nil
}

func (f *fakeStore) RestoreVersion(_ context.Context, tenantID, registryID, ns, name, system, version string, notBefore time.Time) (terraformpackage.Package, terraformpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := pkgKey(tenantID, registryID, ns, name, system)
	pkg, ok := f.packages[k]
	if !ok {
		return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrNotFound
	}
	v := f.moduleRow(k, version)
	switch {
	case v == nil:
		return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrNotFound
	case v.State == terraformpackage.StateReady:
		return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrNotRemoved
	case v.State == terraformpackage.StatePurged:
		return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrPurged
	case v.RemovedAt != nil && !v.RemovedAt.After(notBefore):
		return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrRetentionEnded
	}
	delete(f.tombs, k+"|"+v.VersionKey)
	v.State, v.RemovedAt, v.RemovedBy = terraformpackage.StateReady, nil, ""
	pkg.UpdatedAt = time.Now()
	return *pkg, *v, nil
}

// unreferenced returns the blob keys of vs that no live row of the registry
// references. The caller holds the lock.
func (f *fakeStore) unreferenced(registryID string, vs []terraformpackage.Version) []string {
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
				if other.ContentDigest == v.ContentDigest && other.State != terraformpackage.StatePurged {
					referenced = true
				}
			}
		}
		if !referenced {
			keys = append(keys, terraformpackage.BlobKey(registryID, v.ContentDigest))
		}
	}
	sort.Strings(keys)
	return keys
}

// purgeLocked purges the removed rows and returns the rows a purge acted on,
// or the error for a set it must refuse.
func (f *fakeStore) purgeLocked(k string, rows []*terraformpackage.Version) ([]terraformpackage.Version, error) {
	var out []terraformpackage.Version
	live := false
	for _, v := range rows {
		switch v.State {
		case terraformpackage.StateReady:
			live = true
		case terraformpackage.StateRemoved:
			v.State = terraformpackage.StatePurged
			f.tombs[k+"|"+v.VersionKey] = tombstones.KindPurged
			out = append(out, *v)
		case terraformpackage.StatePurged:
			out = append(out, *v)
		}
	}
	if live {
		return nil, terraformpackage.ErrNotRemoved
	}
	if len(out) == 0 {
		return nil, terraformpackage.ErrNotFound
	}
	return out, nil
}

func (f *fakeStore) PurgeVersion(_ context.Context, tenantID, registryID, ns, name, system, version, _ string, deleteBlobs func(ctx context.Context, keys []string) error) (terraformpackage.Package, terraformpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := pkgKey(tenantID, registryID, ns, name, system)
	pkg, ok := f.packages[k]
	if !ok {
		return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrNotFound
	}
	v := f.moduleRow(k, version)
	if v == nil {
		return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrNotFound
	}
	out, err := f.purgeLocked(k, []*terraformpackage.Version{v})
	if err != nil {
		return terraformpackage.Package{}, terraformpackage.Version{}, err
	}
	if keys := f.unreferenced(registryID, out); len(keys) > 0 && deleteBlobs != nil {
		if err := deleteBlobs(context.Background(), keys); err != nil {
			return *pkg, out[0], err
		}
	}
	return *pkg, out[0], nil
}

func (f *fakeStore) PurgePackage(_ context.Context, tenantID, registryID, ns, name, system, _ string, deleteBlobs func(ctx context.Context, keys []string) error) (terraformpackage.Package, []terraformpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := pkgKey(tenantID, registryID, ns, name, system)
	pkg, ok := f.packages[k]
	if !ok {
		return terraformpackage.Package{}, nil, terraformpackage.ErrNotFound
	}
	var rows []*terraformpackage.Version
	for _, v := range f.versions[k] {
		if v.State != terraformpackage.StatePending {
			rows = append(rows, v)
		}
	}
	out, err := f.purgeLocked(k, rows)
	if err != nil {
		return terraformpackage.Package{}, nil, err
	}
	if keys := f.unreferenced(registryID, out); len(keys) > 0 && deleteBlobs != nil {
		if err := deleteBlobs(context.Background(), keys); err != nil {
			return *pkg, out, err
		}
	}
	return *pkg, out, nil
}

func (f *fakeStore) ListStalePending(_ context.Context, cutoff time.Time, limit int) ([]terraformpackage.PendingClaim, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []terraformpackage.PendingClaim
	for k, rows := range f.versions {
		for _, v := range rows {
			if v.State == terraformpackage.StatePending && v.PendingSince != nil && v.PendingSince.Before(cutoff) {
				p := f.packages[k]
				out = append(out, terraformpackage.PendingClaim{ID: k + "|" + v.VersionKey, TenantID: p.TenantID, RegistryID: p.RegistryID,
					Name: terraformpackage.ModuleName(p.Namespace, p.Name, p.System), Version: v.Version, Since: *v.PendingSince})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeStore) ReapPending(_ context.Context, claim terraformpackage.PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k, versionKey, _ := strings.Cut(claim.ID, "|")
	v, ok := f.versions[k][versionKey]
	if !ok || v.State != terraformpackage.StatePending || v.PendingSince == nil || !v.PendingSince.Before(cutoff) {
		return false, nil
	}
	delete(f.versions[k], versionKey)
	if len(f.versions[k]) == 0 {
		delete(f.versions, k)
		delete(f.packages, k)
	}
	if deleteBlobs != nil {
		if keys := f.unreferenced(claim.RegistryID, []terraformpackage.Version{*v}); len(keys) > 0 {
			if err := deleteBlobs(context.Background(), keys); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

func (f *fakeStore) AllVersionsPurged(_ context.Context, tenantID, ns, name, system string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, rows := range f.versions {
		p := f.packages[k]
		if p.TenantID != tenantID || p.Namespace != ns || p.Name != name || p.System != system {
			continue
		}
		for _, v := range rows {
			if v.State != terraformpackage.StatePurged {
				return false, nil
			}
		}
	}
	return true, nil
}

// backdateRemovals moves the removal time of the registry's removed rows back
// by d.
func (f *fakeStore) backdateRemovals(tenantID, registryID string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, rows := range f.versions {
		if !strings.HasPrefix(k, tenantID+"/"+registryID+"/") {
			continue
		}
		for _, v := range rows {
			if v.State == terraformpackage.StateRemoved && v.RemovedAt != nil {
				t := v.RemovedAt.Add(-d)
				v.RemovedAt = &t
			}
		}
	}
}

// backdatePending moves the claim time of the registry's pending rows back by
// d.
func (f *fakeStore) backdatePending(tenantID, registryID string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, rows := range f.versions {
		if !strings.HasPrefix(k, tenantID+"/"+registryID+"/") {
			continue
		}
		for _, v := range rows {
			if v.State == terraformpackage.StatePending && v.PendingSince != nil {
				t := v.PendingSince.Add(-d)
				v.PendingSince = &t
			}
		}
	}
}

func (f *fakeStore) tombKind(tenantID, registryID, name, versionKey string) (tombstones.Kind, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	kind, ok := f.tombs[tenantID+"/"+registryID+"/"+name+"|"+versionKey]
	return kind, ok
}

// The same for the provider fake.

func (f *fakeProviders) providerRow(k, version string) *terraformpackage.ProviderVersion {
	versionKey, err := terraformpackage.VersionKey(version)
	if err != nil {
		return nil
	}
	if v, ok := f.versions[k][versionKey]; ok && v.State != terraformpackage.StatePending {
		return v
	}
	return nil
}

func (f *fakeProviders) removeLocked(k string, v *terraformpackage.ProviderVersion, by string) {
	now := time.Now()
	v.State, v.RemovedAt, v.RemovedBy = terraformpackage.StateRemoved, &now, by
	f.tombs[k+"|"+v.VersionKey] = tombstones.KindRemoved
}

func (f *fakeProviders) RemoveProviderVersion(_ context.Context, tenantID, registryID, ns, typ, version, by, _ string) (terraformpackage.Provider, terraformpackage.ProviderVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := pkgKey(tenantID, registryID, ns, typ, "")
	p, ok := f.providers[k]
	if !ok {
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, terraformpackage.ErrNotFound
	}
	v := f.providerRow(k, version)
	if v == nil || v.State != terraformpackage.StateReady {
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, terraformpackage.ErrNotFound
	}
	f.removeLocked(k, v, by)
	p.UpdatedAt = time.Now()
	return *p, *v, nil
}

func (f *fakeProviders) RemoveProvider(_ context.Context, tenantID, registryID, ns, typ, by, _ string) (terraformpackage.Provider, []terraformpackage.ProviderVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := pkgKey(tenantID, registryID, ns, typ, "")
	p, ok := f.providers[k]
	if !ok {
		return terraformpackage.Provider{}, nil, terraformpackage.ErrNotFound
	}
	var out []terraformpackage.ProviderVersion
	for _, v := range f.versions[k] {
		if v.State == terraformpackage.StateReady {
			f.removeLocked(k, v, by)
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		return terraformpackage.Provider{}, nil, terraformpackage.ErrNotFound
	}
	p.UpdatedAt = time.Now()
	return *p, out, nil
}

func (f *fakeProviders) RestoreProviderVersion(_ context.Context, tenantID, registryID, ns, typ, version string, notBefore time.Time) (terraformpackage.Provider, terraformpackage.ProviderVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := pkgKey(tenantID, registryID, ns, typ, "")
	p, ok := f.providers[k]
	if !ok {
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, terraformpackage.ErrNotFound
	}
	v := f.providerRow(k, version)
	switch {
	case v == nil:
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, terraformpackage.ErrNotFound
	case v.State == terraformpackage.StateReady:
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, terraformpackage.ErrNotRemoved
	case v.State == terraformpackage.StatePurged:
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, terraformpackage.ErrPurged
	case v.RemovedAt != nil && !v.RemovedAt.After(notBefore):
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, terraformpackage.ErrRetentionEnded
	}
	delete(f.tombs, k+"|"+v.VersionKey)
	v.State, v.RemovedAt, v.RemovedBy = terraformpackage.StateReady, nil, ""
	p.UpdatedAt = time.Now()
	return *p, *v, nil
}

func (f *fakeProviders) digests(vs []terraformpackage.ProviderVersion) []string {
	var out []string
	for _, v := range vs {
		out = append(out, v.ShasumsDigest, v.SignatureDigest)
		for _, p := range v.Packages {
			out = append(out, p.SHA256)
		}
	}
	return out
}

// unreferenced returns the blob keys of the digests that no live row of the
// registry references. The caller holds the lock.
func (f *fakeProviders) unreferenced(registryID string, vs []terraformpackage.ProviderVersion) []string {
	var keys []string
	seen := map[string]bool{}
	for _, d := range f.digests(vs) {
		if seen[d] {
			continue
		}
		seen[d] = true
		referenced := false
		for k, rows := range f.versions {
			if f.providers[k].RegistryID != registryID {
				continue
			}
			for _, other := range rows {
				if other.State == terraformpackage.StatePurged {
					continue
				}
				for _, od := range f.digests([]terraformpackage.ProviderVersion{*other}) {
					if od == d {
						referenced = true
					}
				}
			}
		}
		if !referenced {
			keys = append(keys, terraformpackage.BlobKey(registryID, d))
		}
	}
	sort.Strings(keys)
	return keys
}

func (f *fakeProviders) purgeLocked(k string, rows []*terraformpackage.ProviderVersion) ([]terraformpackage.ProviderVersion, error) {
	var out []terraformpackage.ProviderVersion
	live := false
	for _, v := range rows {
		switch v.State {
		case terraformpackage.StateReady:
			live = true
		case terraformpackage.StateRemoved:
			v.State = terraformpackage.StatePurged
			f.tombs[k+"|"+v.VersionKey] = tombstones.KindPurged
			out = append(out, *v)
		case terraformpackage.StatePurged:
			out = append(out, *v)
		}
	}
	if live {
		return nil, terraformpackage.ErrNotRemoved
	}
	if len(out) == 0 {
		return nil, terraformpackage.ErrNotFound
	}
	return out, nil
}

func (f *fakeProviders) PurgeProviderVersion(_ context.Context, tenantID, registryID, ns, typ, version, _ string, deleteBlobs func(ctx context.Context, keys []string) error) (terraformpackage.Provider, terraformpackage.ProviderVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := pkgKey(tenantID, registryID, ns, typ, "")
	p, ok := f.providers[k]
	if !ok {
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, terraformpackage.ErrNotFound
	}
	v := f.providerRow(k, version)
	if v == nil {
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, terraformpackage.ErrNotFound
	}
	out, err := f.purgeLocked(k, []*terraformpackage.ProviderVersion{v})
	if err != nil {
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, err
	}
	if keys := f.unreferenced(registryID, out); len(keys) > 0 && deleteBlobs != nil {
		if err := deleteBlobs(context.Background(), keys); err != nil {
			return *p, out[0], err
		}
	}
	return *p, out[0], nil
}

func (f *fakeProviders) PurgeProvider(_ context.Context, tenantID, registryID, ns, typ, _ string, deleteBlobs func(ctx context.Context, keys []string) error) (terraformpackage.Provider, []terraformpackage.ProviderVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := pkgKey(tenantID, registryID, ns, typ, "")
	p, ok := f.providers[k]
	if !ok {
		return terraformpackage.Provider{}, nil, terraformpackage.ErrNotFound
	}
	var rows []*terraformpackage.ProviderVersion
	for _, v := range f.versions[k] {
		if v.State != terraformpackage.StatePending {
			rows = append(rows, v)
		}
	}
	out, err := f.purgeLocked(k, rows)
	if err != nil {
		return terraformpackage.Provider{}, nil, err
	}
	if keys := f.unreferenced(registryID, out); len(keys) > 0 && deleteBlobs != nil {
		if err := deleteBlobs(context.Background(), keys); err != nil {
			return *p, out, err
		}
	}
	return *p, out, nil
}

func (f *fakeProviders) ListStalePending(_ context.Context, cutoff time.Time, limit int) ([]terraformpackage.PendingClaim, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []terraformpackage.PendingClaim
	for k, rows := range f.versions {
		for _, v := range rows {
			if v.State == terraformpackage.StatePending && v.PendingSince != nil && v.PendingSince.Before(cutoff) {
				p := f.providers[k]
				out = append(out, terraformpackage.PendingClaim{ID: k + "|" + v.VersionKey, TenantID: p.TenantID, RegistryID: p.RegistryID,
					Name: terraformpackage.ProviderName(p.Namespace, p.Type), Version: v.Version, Since: *v.PendingSince})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeProviders) ReapPending(_ context.Context, claim terraformpackage.PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k, versionKey, _ := strings.Cut(claim.ID, "|")
	v, ok := f.versions[k][versionKey]
	if !ok || v.State != terraformpackage.StatePending || v.PendingSince == nil || !v.PendingSince.Before(cutoff) {
		return false, nil
	}
	delete(f.versions[k], versionKey)
	if len(f.versions[k]) == 0 {
		delete(f.versions, k)
		delete(f.providers, k)
	}
	if deleteBlobs != nil {
		if keys := f.unreferenced(claim.RegistryID, []terraformpackage.ProviderVersion{*v}); len(keys) > 0 {
			if err := deleteBlobs(context.Background(), keys); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

// globMatches reports whether name matches glob, where "*" is any run of
// characters.
func globMatches(glob, name string) bool {
	return regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(glob), `\*`, ".*") + "$").MatchString(name)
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
			held = held || v.State != terraformpackage.StatePurged
		}
		if !held {
			continue
		}
		for _, g := range globs {
			if globMatches(g, strings.ToLower(p.Namespace)) {
				return reservations.HostedName{TenantID: p.TenantID, RegistryID: p.RegistryID, Name: p.Namespace + "/" + p.Name + "/" + p.System}, true, nil
			}
		}
	}
	return reservations.HostedName{}, false, nil
}

// FindHostedName treats every tenant of the fake as one organisation.
func (f *fakeProviders) FindHostedName(_ context.Context, _ reservations.NameScope, _ string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, p := range f.providers {
		if p.RegistryID == excludeRegistryID {
			continue
		}
		held := false
		for _, v := range f.versions[k] {
			held = held || v.State != terraformpackage.StatePurged
		}
		if !held {
			continue
		}
		for _, g := range globs {
			if globMatches(g, strings.ToLower(p.Namespace)) {
				return reservations.HostedName{TenantID: p.TenantID, RegistryID: p.RegistryID, Name: p.Namespace + "/" + p.Type}, true, nil
			}
		}
	}
	return reservations.HostedName{}, false, nil
}

func (f *fakeProviders) AllVersionsPurged(_ context.Context, tenantID, ns, typ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, rows := range f.versions {
		p := f.providers[k]
		if p.TenantID != tenantID || p.Namespace != ns || p.Type != typ {
			continue
		}
		for _, v := range rows {
			if v.State != terraformpackage.StatePurged {
				return false, nil
			}
		}
	}
	return true, nil
}

func (f *fakeProviders) backdateRemovals(tenantID, registryID string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, rows := range f.versions {
		if !strings.HasPrefix(k, tenantID+"/"+registryID+"/") {
			continue
		}
		for _, v := range rows {
			if v.State == terraformpackage.StateRemoved && v.RemovedAt != nil {
				t := v.RemovedAt.Add(-d)
				v.RemovedAt = &t
			}
		}
	}
}

func (f *fakeProviders) backdatePending(tenantID, registryID string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, rows := range f.versions {
		if !strings.HasPrefix(k, tenantID+"/"+registryID+"/") {
			continue
		}
		for _, v := range rows {
			if v.State == terraformpackage.StatePending && v.PendingSince != nil {
				t := v.PendingSince.Add(-d)
				v.PendingSince = &t
			}
		}
	}
}

func (f *fakeProviders) tombKind(tenantID, registryID, name, versionKey string) (tombstones.Kind, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	kind, ok := f.tombs[tenantID+"/"+registryID+"/"+name+"/|"+versionKey]
	return kind, ok
}
