package ociregistry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
)

// PutResult is what a manifest push produced.
type PutResult struct {
	Digest string
	// Subject is the digest the manifest refers to, for the OCI-Subject header.
	Subject string
}

func checkReference(ref string) *Error {
	if IsDigest(ref) {
		return checkDigest(ref)
	}
	if !ValidTag(ref) {
		return newError(http.StatusBadRequest, CodeTagInvalid, "invalid tag %q", ref)
	}
	return nil
}

func isForeign(mediaType string, d descriptor) bool {
	return len(d.URLs) > 0 || strings.Contains(mediaType, "foreign")
}

// PutManifest validates and stores a manifest pushed under ref, a tag or the
// manifest's own digest. Every blob and child it names must already be in the
// repository; the manifest, its link and its tag are written together.
func (e *Engine) PutManifest(ctx context.Context, repo, ref, contentType string, body []byte) (PutResult, error) {
	if err := e.checkRepo(repo); err != nil {
		return PutResult{}, err
	}
	if err := checkReference(ref); err != nil {
		return PutResult{}, err
	}
	if int64(len(body)) > e.cfg.MaxManifestBytes {
		return PutResult{}, errTooLarge("manifest", e.cfg.MaxManifestBytes)
	}
	sum := sha256.Sum256(body)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	if IsDigest(ref) && ref != digest {
		return PutResult{}, errDigestInvalid("the manifest hashes to %s, not the digest %s", digest, ref)
	}
	p, perr := parseManifest(contentType, body)
	if perr != nil {
		return PutResult{}, perr
	}
	refs, err := e.checkRefs(ctx, repo, p)
	if err != nil {
		return PutResult{}, err
	}

	tag := ""
	if !IsDigest(ref) {
		tag = ref
	}
	var push ManifestPush
	release := func() {}
	if e.cfg.Gate != nil {
		push = e.push(repo, tag, digest, p, body)
		if err := e.cfg.Gate.CheckManifest(ctx, push); err != nil {
			return PutResult{}, err
		}
		undo, err := e.cfg.Gate.ReserveManifest(ctx, push)
		if err != nil {
			return PutResult{}, err
		}
		if undo != nil {
			release = undo
		}
	}

	key := e.manifestKey(digest)
	if _, err := e.blobs.Put(ctx, key, bytes.NewReader(body)); err != nil {
		release()
		return PutResult{}, err
	}
	m := Manifest{
		Digest: digest, MediaType: p.mediaType, Size: int64(len(body)), StorageKey: key,
		ArtifactType: p.artifactType, SubjectDigest: p.subject, Annotations: p.annotations, Refs: refs,
	}
	stored, err := e.meta.PutManifest(ctx, e.scope, repo, m, tag)
	if err != nil {
		release()
		e.discard(key)
		var missing *MissingRefError
		var removed *ManifestRemovedError
		switch {
		case errors.As(err, &missing):
			return PutResult{}, errManifestBlobUnknown(missing.Digest, "a referenced "+string(missing.Kind)+" is not in the repository")
		case errors.As(err, &removed):
			return PutResult{}, errManifestRemoved(digest)
		}
		return PutResult{}, err
	}
	if stored != key {
		e.discard(key)
	}
	if e.cfg.Gate != nil {
		e.cfg.Gate.ManifestStored(ctx, push)
	}
	if tag != "" {
		e.tagsChanged(ctx, repo, tag)
		if e.cfg.TagPushed != nil {
			e.cfg.TagPushed(ctx, repo, tag, digest, p.mediaType)
		}
	}
	return PutResult{Digest: digest, Subject: p.subject}, nil
}

// checkRefs verifies everything the manifest names exists in repo with the
// size it declares, and returns the references to record. The two-byte empty
// config artifact manifests use is created on demand, since clients may skip
// pushing it.
func (e *Engine) checkRefs(ctx context.Context, repo string, p parsedManifest) ([]Ref, error) {
	var refs []Ref
	var blobDescs []descriptor
	seen := map[Ref]bool{}
	add := func(kind RefKind, d descriptor) {
		r := Ref{Kind: kind, Digest: d.Digest}
		if !seen[r] {
			seen[r] = true
			refs = append(refs, r)
		}
	}
	if p.config != nil {
		add(RefConfig, *p.config)
		blobDescs = append(blobDescs, *p.config)
	}
	for _, d := range p.layers {
		add(RefLayer, d)
		blobDescs = append(blobDescs, d)
	}
	for _, d := range p.children {
		add(RefChild, d)
	}

	if len(blobDescs) > 0 {
		digests := make([]string, len(blobDescs))
		for i, d := range blobDescs {
			digests[i] = d.Digest
		}
		found, err := e.meta.FindBlobs(ctx, e.scope, repo, digests)
		if err != nil {
			return nil, err
		}
		for _, d := range blobDescs {
			b, ok := found[d.Digest]
			if !ok && d.Digest == emptyBlobDigest && *d.Size == emptyBlobSize {
				if b, err = e.PutBlob(ctx, repo, d.Digest, strings.NewReader("{}")); err != nil {
					return nil, err
				}
				ok = true
			}
			if !ok {
				why := "a referenced blob is not in the repository"
				if isForeign(d.MediaType, d) {
					why = "foreign layers are not supported: the layer must be pushed to this registry"
				}
				return nil, errManifestBlobUnknown(d.Digest, why)
			}
			if b.Size != *d.Size {
				return nil, errManifestInvalid("blob %s is %d bytes but the manifest declares %d", d.Digest, b.Size, *d.Size)
			}
		}
	}

	if len(p.children) > 0 {
		digests := make([]string, len(p.children))
		for i, d := range p.children {
			digests[i] = d.Digest
		}
		found, err := e.meta.FindManifests(ctx, e.scope, repo, digests)
		if err != nil {
			return nil, err
		}
		for _, d := range p.children {
			if !found[d.Digest] {
				return nil, errManifestBlobUnknown(d.Digest, "an index child manifest is not in the repository")
			}
		}
	}
	return refs, nil
}

// StatManifest returns the manifest ref (a tag or digest) names in repo.
func (e *Engine) StatManifest(ctx context.Context, repo, ref string) (Manifest, error) {
	if err := e.checkRepo(repo); err != nil {
		return Manifest{}, err
	}
	if checkReference(ref) != nil {
		// Nothing can be stored under a malformed reference.
		return Manifest{}, errManifestUnknown(ref)
	}
	var m Manifest
	var err error
	if IsDigest(ref) {
		m, err = e.meta.FindManifest(ctx, e.scope, repo, ref)
		// A tag always names a manifest the gate accepted, so only digests are asked.
		if err == nil {
			err = e.readable(ctx, repo, m)
		}
	} else {
		m, err = e.meta.FindTag(ctx, e.scope, repo, ref)
	}
	if errors.Is(err, ErrNotFound) {
		exists, rerr := e.meta.RepoExists(ctx, e.scope, repo)
		if rerr != nil {
			return Manifest{}, rerr
		}
		if !exists {
			return Manifest{}, errNameUnknown(repo)
		}
		return Manifest{}, errManifestUnknown(ref)
	}
	return m, err
}

// DeleteManifest removes the manifest ref names from repo. A digest removes
// the manifest and the tags pointing at it: it stops being served at once,
// its digest can no longer be pushed to the repository and an administrator
// can restore it within the retention period. A tag removes only the tag,
// unless the registry is configured so that deleting a tag removes the
// manifest it points at (Config.TagDeleteRemoves). The bytes stay in storage
// until the content is purged or collected.
func (e *Engine) DeleteManifest(ctx context.Context, repo, ref string) error {
	if err := e.checkRepo(repo); err != nil {
		return err
	}
	if checkReference(ref) != nil {
		return errManifestUnknown(ref)
	}
	digest := ref
	var err error
	if !IsDigest(ref) && e.cfg.TagDeleteRemoves {
		digest, err = e.resolveReference(ctx, repo, ref)
	}
	if err == nil {
		if IsDigest(digest) {
			err = e.meta.RemoveManifest(ctx, e.scope, repo, digest, e.removal(actorFrom(ctx), "removed with a registry DELETE request"))
			if err == nil && e.cfg.Gate != nil {
				e.cfg.Gate.ManifestRemoved(ctx, repo, digest)
			}
			if err == nil {
				e.tagsChanged(ctx, repo, "")
			}
		} else {
			err = e.meta.DeleteTag(ctx, e.scope, repo, ref)
			if err == nil {
				e.tagsChanged(ctx, repo, ref)
			}
		}
	}
	if errors.Is(err, ErrNotFound) {
		exists, rerr := e.meta.RepoExists(ctx, e.scope, repo)
		if rerr != nil {
			return rerr
		}
		if !exists {
			return errNameUnknown(repo)
		}
		return errManifestUnknown(ref)
	}
	return err
}

// ReadManifest returns a manifest's stored bytes.
func (e *Engine) ReadManifest(ctx context.Context, m Manifest) ([]byte, error) {
	rc, err := e.blobs.Get(ctx, m.StorageKey, 0, -1)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	return io.ReadAll(io.LimitReader(rc, e.cfg.MaxManifestBytes+1))
}

// TagPage is one page of a tag listing; Next is the last tag of the page when
// more follow.
type TagPage struct {
	Tags []string
	Next string
}

// Tags lists repo's tags in byte order after last. n < 0 means the client set
// no limit; n == 0 returns an empty page.
func (e *Engine) Tags(ctx context.Context, repo, last string, n int) (TagPage, error) {
	if err := e.checkRepo(repo); err != nil {
		return TagPage{}, err
	}
	exists, err := e.meta.RepoExists(ctx, e.scope, repo)
	if err != nil {
		return TagPage{}, err
	}
	if !exists {
		return TagPage{}, errNameUnknown(repo)
	}
	if n == 0 {
		return TagPage{Tags: []string{}}, nil
	}
	limit := n
	if limit < 0 {
		limit = DefaultTagPage
	}
	if limit > MaxTagPage {
		limit = MaxTagPage
	}
	tags, err := e.meta.ListTags(ctx, e.scope, repo, last, limit+1)
	if err != nil {
		return TagPage{}, err
	}
	page := TagPage{Tags: tags}
	if len(tags) > limit {
		page.Tags = tags[:limit]
		page.Next = page.Tags[limit-1]
	}
	// Next stays the last tag read, so a page the gate shortens does not
	// end the listing.
	if tg, ok := e.cfg.Gate.(TagListGate); ok && len(page.Tags) > 0 {
		if page.Tags, err = tg.FilterTags(ctx, repo, page.Tags); err != nil {
			return TagPage{}, err
		}
	}
	if page.Tags == nil {
		page.Tags = []string{}
	}
	return page, nil
}

// Descriptor is one entry of a referrers index.
type Descriptor struct {
	MediaType    string            `json:"mediaType"`
	Digest       string            `json:"digest"`
	Size         int64             `json:"size"`
	ArtifactType string            `json:"artifactType,omitempty"`
	Annotations  map[string]string `json:"annotations,omitempty"`
}

// ReferrerList is one page of a subject's referrers. Next is the page token
// of the following page, "" on the last.
type ReferrerList struct {
	Referrers []Descriptor
	Next      string
}

// Referrers lists the manifests of repo whose subject is digest, optionally
// only those of one artifact type, oldest first, one page of at most
// ReferrersPage after the page token after ("" for the first). The subject
// need not exist, and an unknown repository answers with an empty list, as
// the spec requires of a registry that supports the API.
func (e *Engine) Referrers(ctx context.Context, repo, digest, artifactType, after string) (ReferrerList, error) {
	if err := e.checkRepo(repo); err != nil {
		return ReferrerList{}, err
	}
	if err := checkDigest(digest); err != nil {
		return ReferrerList{}, err
	}
	ms, next, err := e.meta.Referrers(ctx, e.scope, repo, digest, artifactType, after, ReferrersPage)
	if errors.Is(err, ErrInvalidPage) {
		return ReferrerList{}, newError(http.StatusBadRequest, CodePaginationInvalid, "invalid referrers page token")
	}
	if err != nil {
		return ReferrerList{}, err
	}
	out := make([]Descriptor, 0, len(ms))
	for _, m := range ms {
		if err := e.readable(ctx, repo, m); err != nil {
			if errors.Is(err, ErrNotFound) {
				continue
			}
			return ReferrerList{}, err
		}
		out = append(out, Descriptor{MediaType: m.MediaType, Digest: m.Digest, Size: m.Size, ArtifactType: m.ArtifactType, Annotations: m.Annotations})
	}
	return ReferrerList{Referrers: out, Next: next}, nil
}

// BlobRefs counts what still refers to a blob across the registry.
func (e *Engine) BlobRefs(ctx context.Context, digest string) (BlobRefs, error) {
	if err := checkDigest(digest); err != nil {
		return BlobRefs{}, err
	}
	return e.meta.BlobRefs(ctx, e.scope, digest)
}
