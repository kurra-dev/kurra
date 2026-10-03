// Package memory is an in-memory ociregistry.MetaStore for tests and for
// running the engine without a database.
package memory

import (
	"context"
	"sort"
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

// Store implements ociregistry.MetaStore.
type Store struct {
	mu        sync.Mutex
	repos     map[repoKey]bool
	blobs     map[digestKey]ociregistry.Blob
	blobLinks map[linkKey]bool
	manifests map[digestKey]ociregistry.Manifest
	repoMans  map[linkKey]int // value orders referrers by push time
	tags      map[tagKey]string
	uploads   map[string]*upload
	seq       int
}

// New returns an empty store.
func New() *Store {
	return &Store{
		repos: map[repoKey]bool{}, blobs: map[digestKey]ociregistry.Blob{}, blobLinks: map[linkKey]bool{},
		manifests: map[digestKey]ociregistry.Manifest{}, repoMans: map[linkKey]int{},
		tags: map[tagKey]string{}, uploads: map[string]*upload{},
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

func (s *Store) FindBlob(_ context.Context, sc ociregistry.Scope, repo, digest string) (ociregistry.Blob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.blobLinks[linkKey{sc, repo, digest}] {
		return ociregistry.Blob{}, ociregistry.ErrNotFound
	}
	return s.blobs[digestKey{sc, digest}], nil
}

func (s *Store) FindBlobs(_ context.Context, sc ociregistry.Scope, repo string, digests []string) (map[string]ociregistry.Blob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]ociregistry.Blob{}
	for _, d := range digests {
		if s.blobLinks[linkKey{sc, repo, d}] {
			out[d] = s.blobs[digestKey{sc, d}]
		}
	}
	return out, nil
}

func (s *Store) recordLocked(sc ociregistry.Scope, repo string, b ociregistry.Blob) ociregistry.Blob {
	s.repos[repoKey{sc, repo}] = true
	stored, ok := s.blobs[digestKey{sc, b.Digest}]
	if !ok {
		stored = b
		s.blobs[digestKey{sc, b.Digest}] = b
	}
	s.blobLinks[linkKey{sc, repo, b.Digest}] = true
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
	visible := false
	if from != "" {
		visible = s.blobLinks[linkKey{sc, from, digest}]
	} else {
		for k := range s.blobLinks {
			if k.scope == sc && k.digest == digest {
				visible = true
				break
			}
		}
	}
	if !visible {
		return false, nil
	}
	s.repos[repoKey{sc, repo}] = true
	s.blobLinks[linkKey{sc, repo, digest}] = true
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

func (s *Store) liveUpload(sc ociregistry.Scope, repo, id string, now time.Time) (*upload, error) {
	u, ok := s.uploads[id]
	if !ok || u.scope != sc || u.Repo != repo || !u.ExpiresAt.After(now) {
		return nil, ociregistry.ErrUploadNotFound
	}
	return u, nil
}

func (s *Store) GetUpload(_ context.Context, sc ociregistry.Scope, repo, id string, now time.Time) (ociregistry.Upload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, err := s.liveUpload(sc, repo, id, now)
	if err != nil {
		return ociregistry.Upload{}, err
	}
	out := u.Upload
	out.LeaseToken = ""
	return out, nil
}

func (s *Store) LeaseUpload(_ context.Context, sc ociregistry.Scope, repo, id string, now time.Time, ttl time.Duration) (ociregistry.Upload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, err := s.liveUpload(sc, repo, id, now)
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
	u.Offset, u.Chunks, u.HashState = next.Offset, next.Chunks, next.HashState
	u.UpdatedAt, u.ExpiresAt = next.UpdatedAt, next.ExpiresAt
	u.LeaseToken = ""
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

func (s *Store) DeleteUpload(_ context.Context, sc ociregistry.Scope, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u, ok := s.uploads[id]; ok && u.scope == sc {
		delete(s.uploads, id)
	}
	return nil
}

func (s *Store) ExpiredUploads(_ context.Context, sc ociregistry.Scope, now time.Time, limit int) ([]ociregistry.Upload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []ociregistry.Upload
	for _, u := range s.uploads {
		if u.scope == sc && !u.ExpiresAt.After(now) {
			out = append(out, u.Upload)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Store) FindManifest(_ context.Context, sc ociregistry.Scope, repo, digest string) (ociregistry.Manifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.repoMans[linkKey{sc, repo, digest}]; !ok {
		return ociregistry.Manifest{}, ociregistry.ErrNotFound
	}
	return withoutRefs(s.manifests[digestKey{sc, digest}]), nil
}

func (s *Store) FindTag(_ context.Context, sc ociregistry.Scope, repo, tag string) (ociregistry.Manifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.tags[tagKey{sc, repo, tag}]
	if !ok {
		return ociregistry.Manifest{}, ociregistry.ErrNotFound
	}
	return withoutRefs(s.manifests[digestKey{sc, d}]), nil
}

func (s *Store) FindManifests(_ context.Context, sc ociregistry.Scope, repo string, digests []string) (map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]bool{}
	for _, d := range digests {
		if _, ok := s.repoMans[linkKey{sc, repo, d}]; ok {
			out[d] = true
		}
	}
	return out, nil
}

func (s *Store) PutManifest(_ context.Context, sc ociregistry.Scope, repo string, m ociregistry.Manifest, tag string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range m.Refs {
		var ok bool
		if r.Kind == ociregistry.RefChild {
			_, ok = s.repoMans[linkKey{sc, repo, r.Digest}]
		} else {
			ok = s.blobLinks[linkKey{sc, repo, r.Digest}]
		}
		if !ok {
			return &ociregistry.MissingRefError{Kind: r.Kind, Digest: r.Digest}
		}
	}
	s.repos[repoKey{sc, repo}] = true
	if _, ok := s.manifests[digestKey{sc, m.Digest}]; !ok {
		m.CreatedAt = time.Now().UTC()
		s.manifests[digestKey{sc, m.Digest}] = m
	}
	if _, ok := s.repoMans[linkKey{sc, repo, m.Digest}]; !ok {
		s.seq++
		s.repoMans[linkKey{sc, repo, m.Digest}] = s.seq
	}
	if tag != "" {
		s.tags[tagKey{sc, repo, tag}] = m.Digest
	}
	return nil
}

func (s *Store) ListTags(_ context.Context, sc ociregistry.Scope, repo, last string, limit int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for k := range s.tags {
		if k.scope == sc && k.repo == repo && k.tag > last {
			out = append(out, k.tag)
		}
	}
	sort.Strings(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Store) DeleteTag(_ context.Context, sc ociregistry.Scope, repo, tag string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tags[tagKey{sc, repo, tag}]; !ok {
		return ociregistry.ErrNotFound
	}
	delete(s.tags, tagKey{sc, repo, tag})
	return nil
}

func (s *Store) DeleteManifest(_ context.Context, sc ociregistry.Scope, repo, digest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.repoMans[linkKey{sc, repo, digest}]; !ok {
		return ociregistry.ErrNotFound
	}
	delete(s.repoMans, linkKey{sc, repo, digest})
	for k, d := range s.tags {
		if k.scope == sc && k.repo == repo && d == digest {
			delete(s.tags, k)
		}
	}
	return nil
}

func (s *Store) UnlinkBlob(_ context.Context, sc ociregistry.Scope, repo, digest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.blobLinks[linkKey{sc, repo, digest}] {
		return ociregistry.ErrNotFound
	}
	var holders []string
	for k := range s.repoMans {
		if k.scope != sc || k.repo != repo {
			continue
		}
		for _, ref := range s.manifests[digestKey{sc, k.digest}].Refs {
			if ref.Digest == digest && ref.Kind != ociregistry.RefChild {
				holders = append(holders, k.digest)
				break
			}
		}
	}
	if len(holders) > 0 {
		sort.Strings(holders)
		return &ociregistry.BlobReferencedError{Manifest: holders[0]}
	}
	delete(s.blobLinks, linkKey{sc, repo, digest})
	return nil
}

func (s *Store) Referrers(_ context.Context, sc ociregistry.Scope, repo, subject, artifactType string) ([]ociregistry.Manifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	type entry struct {
		seq int
		m   ociregistry.Manifest
	}
	var found []entry
	for k, seq := range s.repoMans {
		if k.scope != sc || k.repo != repo {
			continue
		}
		m := withoutRefs(s.manifests[digestKey{sc, k.digest}])
		if m.SubjectDigest == subject && (artifactType == "" || m.ArtifactType == artifactType) {
			found = append(found, entry{seq, m})
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].seq < found[j].seq })
	if len(found) > ociregistry.MaxReferrers {
		found = found[:ociregistry.MaxReferrers]
	}
	out := make([]ociregistry.Manifest, len(found))
	for i, f := range found {
		out[i] = f.m
	}
	return out, nil
}
