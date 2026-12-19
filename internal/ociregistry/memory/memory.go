// Package memory is an in-memory ociregistry.MetaStore for tests and for
// running the engine without a database.
package memory

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/ociregistry"
)

type repoKey struct {
	scope ociregistry.Scope
	repo  string
}
type digestKey struct {
	scope  ociregistry.Scope
	digest string
}
type linkKey struct {
	scope        ociregistry.Scope
	repo, digest string
}
type tagKey struct {
	scope     ociregistry.Scope
	repo, tag string
}

type upload struct {
	ociregistry.Upload
	scope      ociregistry.Scope
	leaseUntil time.Time
}

// link is a repository's link to a blob.
type link struct {
	touched time.Time
	hidden  bool
}

// manifestLink is a repository's link to a manifest.
type manifestLink struct {
	seq        int // orders referrers by push time
	pushed     time.Time
	removed    time.Time // zero while live
	tombstoned bool
}

func (m *manifestLink) live() bool { return m.removed.IsZero() }

// tag is a tag and the digest it points at.
type tag struct {
	digest  string
	removed time.Time // zero while live
}

// Store implements ociregistry.MetaStore.
type Store struct {
	mu          sync.Mutex
	repos       map[repoKey]bool
	blobs       map[digestKey]ociregistry.Blob
	blobTouched map[digestKey]time.Time
	blobLinks   map[linkKey]*link
	manifests   map[digestKey]ociregistry.Manifest
	repoMans    map[linkKey]*manifestLink
	tags        map[tagKey]*tag
	tombstones  map[linkKey]string // "removed" or "purged"
	pending     map[ociregistry.Scope]map[string]bool
	uploads     map[string]*upload
	seq         int
}

// New returns an empty store.
func New() *Store {
	return &Store{
		repos: map[repoKey]bool{}, blobs: map[digestKey]ociregistry.Blob{}, blobTouched: map[digestKey]time.Time{},
		blobLinks: map[linkKey]*link{}, manifests: map[digestKey]ociregistry.Manifest{}, repoMans: map[linkKey]*manifestLink{},
		tags: map[tagKey]*tag{}, tombstones: map[linkKey]string{}, pending: map[ociregistry.Scope]map[string]bool{},
		uploads: map[string]*upload{},
	}
}

var _ ociregistry.MetaStore = (*Store)(nil)

// withoutRefs drops Refs, which lookups never return.
func withoutRefs(m ociregistry.Manifest) ociregistry.Manifest {
	m.Refs = nil
	return m
}

func (s *Store) RepoExists(_ context.Context, sc ociregistry.Scope, repo string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.repos[repoKey{sc, repo}], nil
}

// visibleBlob reports whether repo links the blob and has not hidden it.
func (s *Store) visibleBlob(sc ociregistry.Scope, repo, digest string) bool {
	l, ok := s.blobLinks[linkKey{sc, repo, digest}]
	return ok && !l.hidden
}

func (s *Store) FindBlob(_ context.Context, sc ociregistry.Scope, repo, digest string) (ociregistry.Blob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.visibleBlob(sc, repo, digest) {
		return ociregistry.Blob{}, ociregistry.ErrNotFound
	}
	return s.blobs[digestKey{sc, digest}], nil
}

func (s *Store) FindBlobs(_ context.Context, sc ociregistry.Scope, repo string, digests []string) (map[string]ociregistry.Blob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]ociregistry.Blob{}
	for _, d := range digests {
		if s.visibleBlob(sc, repo, d) {
			out[d] = s.blobs[digestKey{sc, d}]
		}
	}
	return out, nil
}

func (s *Store) linkLocked(sc ociregistry.Scope, repo, digest string) {
	now := time.Now().UTC()
	s.blobTouched[digestKey{sc, digest}] = now
	if l, ok := s.blobLinks[linkKey{sc, repo, digest}]; ok {
		l.touched, l.hidden = now, false
		return
	}
	s.blobLinks[linkKey{sc, repo, digest}] = &link{touched: now}
}

func (s *Store) recordLocked(sc ociregistry.Scope, repo string, b ociregistry.Blob) ociregistry.Blob {
	s.repos[repoKey{sc, repo}] = true
	stored, ok := s.blobs[digestKey{sc, b.Digest}]
	if !ok {
		stored = b
		s.blobs[digestKey{sc, b.Digest}] = b
	}
	s.linkLocked(sc, repo, b.Digest)
	return stored
}

func (s *Store) RecordBlob(_ context.Context, sc ociregistry.Scope, repo string, b ociregistry.Blob) (ociregistry.Blob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recordLocked(sc, repo, b), nil
}

func (s *Store) MountBlob(_ context.Context, sc ociregistry.Scope, repo, digest, from string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.blobs[digestKey{sc, digest}]; !ok {
		return false, nil
	}
	now := time.Now().UTC()
	visible := false
	if from != "" {
		if s.visibleBlob(sc, from, digest) {
			s.blobLinks[linkKey{sc, from, digest}].touched = now
			visible = true
		}
	} else {
		for k, l := range s.blobLinks {
			if k.scope == sc && k.digest == digest && !l.hidden {
				l.touched = now
				visible = true
			}
		}
	}
	if !visible {
		return false, nil
	}
	s.repos[repoKey{sc, repo}] = true
	s.linkLocked(sc, repo, digest)
	return true, nil
}

func (s *Store) BlobRefs(_ context.Context, sc ociregistry.Scope, digest string) (ociregistry.BlobRefs, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var r ociregistry.BlobRefs
	for k := range s.blobLinks {
		if k.scope == sc && k.digest == digest {
			r.Repos++
		}
	}
	for k, m := range s.manifests {
		if k.scope != sc {
			continue
		}
		for _, ref := range m.Refs {
			if ref.Digest == digest && ref.Kind != ociregistry.RefChild {
				r.Manifests++
				break
			}
		}
	}
	return r, nil
}

func (s *Store) CreateUpload(_ context.Context, sc ociregistry.Scope, u ociregistry.Upload) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.repos[repoKey{sc, u.Repo}] = true
	s.uploads[u.ID] = &upload{Upload: u, scope: sc}
	return nil
}

// liveUpload finds the unexpired session of repo that actor may use: one it
// started, or one with no recorded actor.
func (s *Store) liveUpload(sc ociregistry.Scope, repo, id string, now time.Time, actor string) (*upload, error) {
	u, ok := s.uploads[id]
	if !ok || u.scope != sc || u.Repo != repo || !u.ExpiresAt.After(now) || (u.Actor != "" && u.Actor != actor) {
		return nil, ociregistry.ErrUploadNotFound
	}
	return u, nil
}

func (s *Store) GetUpload(ctx context.Context, sc ociregistry.Scope, repo, id string, now time.Time) (ociregistry.Upload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, err := s.liveUpload(sc, repo, id, now, ociregistry.ActorFrom(ctx))
	if err != nil {
		return ociregistry.Upload{}, err
	}
	out := u.Upload
	out.LeaseToken = ""
	return out, nil
}

func (s *Store) LeaseUpload(ctx context.Context, sc ociregistry.Scope, repo, id string, now time.Time, ttl time.Duration) (ociregistry.Upload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, err := s.liveUpload(sc, repo, id, now, ociregistry.ActorFrom(ctx))
	if err != nil {
		return ociregistry.Upload{}, err
	}
	if u.LeaseToken != "" && u.leaseUntil.After(now) {
		busy := u.Upload
		busy.LeaseToken = ""
		return busy, ociregistry.ErrUploadBusy
	}
	u.LeaseToken = uuid.NewString()
	u.leaseUntil = now.Add(ttl)
	return u.Upload, nil
}

func (s *Store) CommitUpload(_ context.Context, sc ociregistry.Scope, next ociregistry.Upload, prevOffset int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.uploads[next.ID]
	if !ok || u.scope != sc || u.LeaseToken == "" || u.LeaseToken != next.LeaseToken || u.Offset != prevOffset {
		return ociregistry.ErrLeaseLost
	}
	u.Offset, u.Chunks, u.HashState, u.ChunkKeys = next.Offset, next.Chunks, next.HashState, next.ChunkKeys
	u.UpdatedAt, u.ExpiresAt = next.UpdatedAt, next.ExpiresAt
	u.LeaseToken = ""
	return nil
}

func (s *Store) ReserveObject(_ context.Context, sc ociregistry.Scope, id, token, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.uploads[id]
	if !ok || u.scope != sc || u.LeaseToken == "" || u.LeaseToken != token {
		return ociregistry.ErrLeaseLost
	}
	u.ObjectKeys = append(slices.Clone(u.ObjectKeys), key)
	return nil
}

func (s *Store) ReleaseUpload(_ context.Context, sc ociregistry.Scope, id, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u, ok := s.uploads[id]; ok && u.scope == sc && u.LeaseToken == token {
		u.LeaseToken = ""
	}
	return nil
}

func (s *Store) FinishUpload(_ context.Context, sc ociregistry.Scope, repo string, b ociregistry.Blob, id, token string) (ociregistry.Blob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.uploads[id]
	if !ok || u.scope != sc || u.LeaseToken == "" || u.LeaseToken != token {
		return ociregistry.Blob{}, ociregistry.ErrLeaseLost
	}
	stored := s.recordLocked(sc, repo, b)
	delete(s.uploads, id)
	return stored, nil
}

func (s *Store) DeleteUpload(_ context.Context, sc ociregistry.Scope, id string) (ociregistry.Upload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.uploads[id]
	if !ok || u.scope != sc {
		return ociregistry.Upload{}, ociregistry.ErrUploadNotFound
	}
	delete(s.uploads, id)
	out := u.Upload
	out.LeaseToken = ""
	return out, nil
}

func (s *Store) ExpiredUploads(_ context.Context, sc ociregistry.Scope, now time.Time, limit int) ([]ociregistry.Upload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []ociregistry.Upload
	for _, u := range s.uploads {
		if u.scope == sc && !u.ExpiresAt.After(now) && (u.LeaseToken == "" || !u.leaseUntil.After(now)) {
			out = append(out, u.Upload)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// liveManifest returns repo's link to the digest while it is live.
func (s *Store) liveManifest(sc ociregistry.Scope, repo, digest string) (*manifestLink, bool) {
	m, ok := s.repoMans[linkKey{sc, repo, digest}]
	return m, ok && m.live()
}

func (s *Store) FindManifest(_ context.Context, sc ociregistry.Scope, repo, digest string) (ociregistry.Manifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.liveManifest(sc, repo, digest); !ok {
		return ociregistry.Manifest{}, ociregistry.ErrNotFound
	}
	return withoutRefs(s.manifests[digestKey{sc, digest}]), nil
}

func (s *Store) FindTag(_ context.Context, sc ociregistry.Scope, repo, name string) (ociregistry.Manifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tags[tagKey{sc, repo, name}]
	if !ok || !t.removed.IsZero() {
		return ociregistry.Manifest{}, ociregistry.ErrNotFound
	}
	if _, ok := s.liveManifest(sc, repo, t.digest); !ok {
		return ociregistry.Manifest{}, ociregistry.ErrNotFound
	}
	return withoutRefs(s.manifests[digestKey{sc, t.digest}]), nil
}

func (s *Store) FindManifests(_ context.Context, sc ociregistry.Scope, repo string, digests []string) (map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]bool{}
	for _, d := range digests {
		if _, ok := s.liveManifest(sc, repo, d); ok {
			out[d] = true
		}
	}
	return out, nil
}

func (s *Store) PutManifest(_ context.Context, sc ociregistry.Scope, repo string, m ociregistry.Manifest, tagName string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lk := linkKey{sc, repo, m.Digest}
	existing, held := s.repoMans[lk]
	if held && !existing.live() && existing.tombstoned || !held && s.tombstones[lk] != "" {
		return "", &ociregistry.ManifestRemovedError{Digest: m.Digest}
	}
	if m.SubjectDigest != "" {
		sk := linkKey{sc, repo, m.SubjectDigest}
		if p, ok := s.repoMans[sk]; ok && !p.live() || !ok && s.tombstones[sk] != "" {
			return "", &ociregistry.ManifestRemovedError{Digest: m.Digest}
		}
	}
	for _, r := range m.Refs {
		var ok bool
		if r.Kind == ociregistry.RefChild {
			_, ok = s.liveManifest(sc, repo, r.Digest)
		} else {
			ok = s.visibleBlob(sc, repo, r.Digest)
		}
		if !ok {
			return "", &ociregistry.MissingRefError{Kind: r.Kind, Digest: r.Digest}
		}
	}
	s.repos[repoKey{sc, repo}] = true
	stored, ok := s.manifests[digestKey{sc, m.Digest}]
	if !ok {
		m.CreatedAt = time.Now().UTC()
		s.manifests[digestKey{sc, m.Digest}] = m
		stored = m
	}
	now := time.Now().UTC()
	for _, r := range m.Refs {
		if r.Kind != ociregistry.RefChild {
			s.blobLinks[linkKey{sc, repo, r.Digest}].touched = now
		}
	}
	switch {
	case !held:
		s.seq++
		s.repoMans[lk] = &manifestLink{seq: s.seq, pushed: now}
	case !existing.live():
		existing.removed = time.Time{}
	}
	if tagName != "" {
		s.tags[tagKey{sc, repo, tagName}] = &tag{digest: m.Digest}
	}
	return stored.StorageKey, nil
}

func (s *Store) ListTags(_ context.Context, sc ociregistry.Scope, repo, last string, limit int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for k, t := range s.tags {
		if k.scope == sc && k.repo == repo && k.tag > last && t.removed.IsZero() {
			out = append(out, k.tag)
		}
	}
	sort.Strings(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Store) DeleteTag(_ context.Context, sc ociregistry.Scope, repo, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tags[tagKey{sc, repo, name}]; !ok || !t.removed.IsZero() {
		return ociregistry.ErrNotFound
	}
	delete(s.tags, tagKey{sc, repo, name})
	return nil
}

// namesBlob reports whether a live manifest of repo, other than skip, names
// the blob as its config or a layer.
func (s *Store) namesBlob(sc ociregistry.Scope, repo, digest, skip string) (string, bool) {
	var holders []string
	for k, ml := range s.repoMans {
		if k.scope != sc || k.repo != repo || !ml.live() || k.digest == skip {
			continue
		}
		for _, ref := range s.manifests[digestKey{sc, k.digest}].Refs {
			if ref.Digest == digest && ref.Kind != ociregistry.RefChild {
				holders = append(holders, k.digest)
				break
			}
		}
	}
	if len(holders) == 0 {
		return "", false
	}
	sort.Strings(holders)
	return holders[0], true
}

func (s *Store) blobRefs(sc ociregistry.Scope, digest string) []ociregistry.Ref {
	var refs []ociregistry.Ref
	for _, r := range s.manifests[digestKey{sc, digest}].Refs {
		if r.Kind != ociregistry.RefChild {
			refs = append(refs, r)
		}
	}
	return refs
}

func (s *Store) RemoveManifest(_ context.Context, sc ociregistry.Scope, repo, digest string, r ociregistry.Removal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ml, ok := s.liveManifest(sc, repo, digest)
	if !ok {
		return ociregistry.ErrNotFound
	}
	// Referrers go with the subject, without a tombstone: restoring the
	// subject brings them back.
	referrers := s.referrerChain(sc, repo, digest, func(ml *manifestLink) bool { return ml.live() })
	s.removeLink(sc, repo, digest, ml, r.Now, !r.Cleanup)
	if !r.Cleanup && s.tombstones[linkKey{sc, repo, digest}] == "" {
		s.tombstones[linkKey{sc, repo, digest}] = "removed"
	}
	for _, d := range referrers {
		s.removeLink(sc, repo, d, s.repoMans[linkKey{sc, repo, d}], r.Now, false)
	}
	return nil
}

// referrerChain returns the digests of the manifests of repo that have the
// digest, or a referrer of it, as their subject and whose link keep accepts.
func (s *Store) referrerChain(sc ociregistry.Scope, repo, digest string, keep func(*manifestLink) bool) []string {
	var out []string
	seen := map[string]bool{digest: true}
	queue := []string{digest}
	for len(queue) > 0 {
		subject := queue[0]
		queue = queue[1:]
		var next []string
		for k, ml := range s.repoMans {
			if k.scope == sc && k.repo == repo && !seen[k.digest] && keep(ml) &&
				s.manifests[digestKey{sc, k.digest}].SubjectDigest == subject {
				next = append(next, k.digest)
			}
		}
		sort.Strings(next)
		for _, d := range next {
			seen[d] = true
			out = append(out, d)
			queue = append(queue, d)
		}
	}
	return out
}

// removeLink marks the link removed, with its tags, and hides the blobs no
// live manifest of repo names any more.
func (s *Store) removeLink(sc ociregistry.Scope, repo, digest string, ml *manifestLink, now time.Time, tombstoned bool) {
	ml.removed, ml.tombstoned = now, tombstoned
	for k, t := range s.tags {
		if k.scope == sc && k.repo == repo && t.digest == digest && t.removed.IsZero() {
			t.removed = now
		}
	}
	for _, ref := range s.blobRefs(sc, digest) {
		if _, held := s.namesBlob(sc, repo, ref.Digest, digest); held {
			continue
		}
		if l, ok := s.blobLinks[linkKey{sc, repo, ref.Digest}]; ok {
			l.hidden = true
		}
	}
}

func (s *Store) RestoreManifest(_ context.Context, sc ociregistry.Scope, repo, digest string, cutoff time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	lk := linkKey{sc, repo, digest}
	ml, ok := s.repoMans[lk]
	switch {
	case !ok && s.tombstones[lk] == "purged":
		return ociregistry.ErrPurged
	case !ok:
		return ociregistry.ErrNotFound
	case ml.live():
		return ociregistry.ErrNotRemoved
	case !ml.removed.After(cutoff):
		return ociregistry.ErrRetentionEnded
	}
	if !s.restorable(sc, repo, digest, true) {
		return ociregistry.ErrIncomplete
	}
	removedAt := ml.removed
	if ml.tombstoned && s.tombstones[lk] == "removed" {
		delete(s.tombstones, lk)
	}
	s.restoreLink(sc, repo, digest, ml)
	// Bring back the referrers the removal took with it; one whose content is
	// gone stays removed.
	for _, d := range s.referrerChain(sc, repo, digest, func(l *manifestLink) bool { return l.removed.Equal(removedAt) && !l.tombstoned }) {
		if s.restorable(sc, repo, d, false) {
			s.restoreLink(sc, repo, d, s.repoMans[linkKey{sc, repo, d}])
		}
	}
	return nil
}

// restorable reports whether everything the removed manifest names is still in
// repo and, when checkSubject is set, its subject is live if it has one.
func (s *Store) restorable(sc ociregistry.Scope, repo, digest string, checkSubject bool) bool {
	m := s.manifests[digestKey{sc, digest}]
	for _, ref := range m.Refs {
		if ref.Kind == ociregistry.RefChild {
			if _, ok := s.liveManifest(sc, repo, ref.Digest); !ok {
				return false
			}
		} else if _, ok := s.blobLinks[linkKey{sc, repo, ref.Digest}]; !ok {
			return false
		}
	}
	if checkSubject && m.SubjectDigest != "" {
		if p, ok := s.repoMans[linkKey{sc, repo, m.SubjectDigest}]; ok && !p.live() {
			return false
		}
	}
	return true
}

// restoreLink brings the link back with the tags and blob links the removal
// took.
func (s *Store) restoreLink(sc ociregistry.Scope, repo, digest string, ml *manifestLink) {
	for k, t := range s.tags {
		if k.scope == sc && k.repo == repo && t.digest == digest && t.removed.Equal(ml.removed) {
			t.removed = time.Time{}
		}
	}
	for _, ref := range s.blobRefs(sc, digest) {
		if l, ok := s.blobLinks[linkKey{sc, repo, ref.Digest}]; ok {
			l.hidden = false
		}
	}
	ml.removed, ml.tombstoned = time.Time{}, false
}

func (s *Store) PurgeManifest(_ context.Context, sc ociregistry.Scope, repo, digest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	lk := linkKey{sc, repo, digest}
	ml, ok := s.repoMans[lk]
	switch {
	case !ok:
		return ociregistry.ErrNotFound
	case ml.live():
		return ociregistry.ErrNotRemoved
	}
	for k, t := range s.tags {
		if k.scope == sc && k.repo == repo && t.digest == digest {
			delete(s.tags, k)
		}
	}
	delete(s.repoMans, lk)
	if ml.tombstoned {
		s.tombstones[lk] = "purged"
	}
	for k := range s.repoMans {
		if k.scope == sc && k.digest == digest {
			return nil
		}
	}
	m := s.manifests[digestKey{sc, digest}]
	delete(s.manifests, digestKey{sc, digest})
	s.queue(sc, m.StorageKey)
	return nil
}

func (s *Store) queue(sc ociregistry.Scope, key string) {
	if s.pending[sc] == nil {
		s.pending[sc] = map[string]bool{}
	}
	s.pending[sc][key] = true
}

func (s *Store) repoManifests(sc ociregistry.Scope, keep func(k linkKey, ml *manifestLink) bool) []ociregistry.RepoManifest {
	var out []ociregistry.RepoManifest
	for k, ml := range s.repoMans {
		if k.scope == sc && keep(k, ml) {
			out = append(out, ociregistry.RepoManifest{Repo: k.repo, Digest: k.digest, PushedAt: ml.pushed, RemovedAt: ml.removed, Tombstoned: ml.tombstoned})
		}
	}
	return out
}

func limited(list []ociregistry.RepoManifest, limit int) []ociregistry.RepoManifest {
	if limit > 0 && len(list) > limit {
		return list[:limit]
	}
	return list
}

func (s *Store) ListManifests(_ context.Context, sc ociregistry.Scope, repo string, removed bool) ([]ociregistry.RepoManifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.repoManifests(sc, func(k linkKey, ml *manifestLink) bool { return k.repo == repo && ml.live() != removed })
	sort.Slice(out, func(i, j int) bool { return out[i].Digest < out[j].Digest })
	return out, nil
}

func (s *Store) ExpiredRemovals(_ context.Context, sc ociregistry.Scope, cutoff time.Time, limit int) ([]ociregistry.RepoManifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.repoManifests(sc, func(_ linkKey, ml *manifestLink) bool { return !ml.live() && !ml.removed.After(cutoff) })
	sort.Slice(out, func(i, j int) bool {
		if !out[i].RemovedAt.Equal(out[j].RemovedAt) {
			return out[i].RemovedAt.Before(out[j].RemovedAt)
		}
		return out[i].Repo+out[i].Digest < out[j].Repo+out[j].Digest
	})
	return limited(out, limit), nil
}

func (s *Store) UntaggedManifests(_ context.Context, sc ociregistry.Scope, pushedBefore time.Time, limit int) ([]ociregistry.RepoManifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tagged := func(repo, digest string) bool {
		for k, t := range s.tags {
			if k.scope == sc && k.repo == repo && t.digest == digest && t.removed.IsZero() {
				return true
			}
		}
		return false
	}
	child := func(repo, digest string) bool {
		for k, ml := range s.repoMans {
			if k.scope != sc || k.repo != repo || !ml.live() {
				continue
			}
			for _, r := range s.manifests[digestKey{sc, k.digest}].Refs {
				if r.Kind == ociregistry.RefChild && r.Digest == digest {
					return true
				}
			}
		}
		return false
	}
	out := s.repoManifests(sc, func(k linkKey, ml *manifestLink) bool {
		if !ml.live() || !ml.pushed.Before(pushedBefore) || tagged(k.repo, k.digest) || child(k.repo, k.digest) {
			return false
		}
		if subject := s.manifests[digestKey{sc, k.digest}].SubjectDigest; subject != "" {
			if _, ok := s.liveManifest(sc, k.repo, subject); ok {
				return false
			}
		}
		return true
	})
	sort.Slice(out, func(i, j int) bool {
		if !out[i].PushedAt.Equal(out[j].PushedAt) {
			return out[i].PushedAt.Before(out[j].PushedAt)
		}
		return out[i].Repo+out[i].Digest < out[j].Repo+out[j].Digest
	})
	return limited(out, limit), nil
}

func (s *Store) UnlinkBlob(_ context.Context, sc ociregistry.Scope, repo, digest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A hidden link, left by the removal of the only manifest naming it, can
	// still be deleted, as a client cleaning up after the manifest does.
	if _, ok := s.blobLinks[linkKey{sc, repo, digest}]; !ok {
		return ociregistry.ErrNotFound
	}
	if holder, held := s.namesBlob(sc, repo, digest, ""); held {
		return &ociregistry.BlobReferencedError{Manifest: holder}
	}
	delete(s.blobLinks, linkKey{sc, repo, digest})
	return nil
}

func (s *Store) TouchBlob(_ context.Context, sc ociregistry.Scope, repo, digest string, olderThan time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l, ok := s.blobLinks[linkKey{sc, repo, digest}]; ok && l.touched.Before(olderThan) {
		now := time.Now().UTC()
		l.touched = now
		s.blobTouched[digestKey{sc, digest}] = now
	}
	return nil
}

func (s *Store) SweepBlobs(_ context.Context, sc ociregistry.Scope, cutoff time.Time, limit int) (ociregistry.SweepResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var res ociregistry.SweepResult
	named := func(repo, digest string) bool {
		for k := range s.repoMans {
			if k.scope != sc || k.repo != repo {
				continue
			}
			for _, ref := range s.manifests[digestKey{sc, k.digest}].Refs {
				if ref.Digest == digest && ref.Kind != ociregistry.RefChild {
					return true
				}
			}
		}
		return false
	}
	for k, l := range s.blobLinks {
		if res.Links >= limit {
			break
		}
		if k.scope == sc && l.touched.Before(cutoff) && !named(k.repo, k.digest) {
			delete(s.blobLinks, k)
			res.Links++
		}
	}
	linked := map[string]bool{}
	for k := range s.blobLinks {
		if k.scope == sc {
			linked[k.digest] = true
		}
	}
	for k, b := range s.blobs {
		if res.Blobs >= limit {
			break
		}
		if k.scope == sc && !linked[k.digest] && s.blobTouched[k].Before(cutoff) {
			delete(s.blobs, k)
			delete(s.blobTouched, k)
			s.queue(sc, b.StorageKey)
			res.Blobs++
		}
	}
	return res, nil
}

func (s *Store) PendingDeletes(_ context.Context, sc ociregistry.Scope, limit int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for k := range s.pending[sc] {
		out = append(out, k)
	}
	sort.Strings(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Store) ForgetDeletes(_ context.Context, sc ociregistry.Scope, keys []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keys {
		delete(s.pending[sc], k)
	}
	return nil
}

// Referrers pages by push sequence: a page token is the sequence number of
// the last referrer of the page.
func (s *Store) Referrers(_ context.Context, sc ociregistry.Scope, repo, subject, artifactType, after string, limit int) ([]ociregistry.Manifest, string, error) {
	afterSeq := 0
	if after != "" {
		n, err := strconv.Atoi(after)
		if err != nil || n < 1 {
			return nil, "", ociregistry.ErrInvalidPage
		}
		afterSeq = n
	}
	limit = max(limit, 1)
	s.mu.Lock()
	defer s.mu.Unlock()
	if ml, ok := s.repoMans[linkKey{sc, repo, subject}]; ok && !ml.live() {
		return nil, "", nil
	}
	type entry struct {
		seq int
		m   ociregistry.Manifest
	}
	var found []entry
	for k, ml := range s.repoMans {
		if k.scope != sc || k.repo != repo || !ml.live() || ml.seq <= afterSeq {
			continue
		}
		m := withoutRefs(s.manifests[digestKey{sc, k.digest}])
		if m.SubjectDigest == subject && (artifactType == "" || m.ArtifactType == artifactType) {
			found = append(found, entry{ml.seq, m})
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].seq < found[j].seq })
	next := ""
	if len(found) > limit {
		found = found[:limit]
		next = strconv.Itoa(found[limit-1].seq)
	}
	out := make([]ociregistry.Manifest, len(found))
	for i, f := range found {
		out[i] = f.m
	}
	return out, next, nil
}
