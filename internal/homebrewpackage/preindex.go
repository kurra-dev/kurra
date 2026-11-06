package homebrewpackage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sync"
)

// PortableRubyRepositories are where brew fetches its own Ruby from: brew 5.1
// and later from homebrew/core, earlier versions from the portable-ruby tap.
// brew fetches the bottle by digest without its index, so no index request
// ever adds it to the map; the seed job reads every tag's index itself.
var PortableRubyRepositories = []string{CorePrefix + PortableRuby, LegacyPortableRubyRepository}

// IndexFetcher reads bottle indexes from ghcr.io for the seed job.
type IndexFetcher interface {
	// Tags lists repository's tags.
	Tags(ctx context.Context, repository string) ([]string, error)
	// Index is the index at repository's tag, whose bytes hash to the digest
	// ghcr.io named.
	Index(ctx context.Context, repository, tag string) ([]byte, error)
}

// preindexed remembers the indexes this process has added to the map, so a
// run fetches only new tags.
type preindexed struct {
	mu   sync.Mutex
	seen map[string]bool
}

func (p *preindexed) has(key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen[key]
}

func (p *preindexed) add(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.seen == nil {
		p.seen = map[string]bool{}
	}
	p.seen[key] = true
}

// packagesFloor publishes the generation time of one current packages file,
// below which no replica serves a packages file: each replica fetches the
// files itself, and formulae.brew.sh can answer one replica with an older
// generation than another. It only moves forward. A failure is logged and
// left to the next run.
func (w *SeedWorker) packagesFloor(ctx context.Context) {
	file := "internal/packages." + PackagesFloorTag + ".jws.json"
	prev, ok, err := w.Store.Generation(ctx, PackagesGeneration)
	if err != nil {
		w.logger().WarnContext(ctx, "homebrew: reading the packages generation failed", "err", err)
		return
	}
	etag := ""
	if ok {
		etag = prev.ETag
	}
	f, err := w.Client.Fetch(ctx, file, etag)
	if err != nil {
		w.logger().WarnContext(ctx, "homebrew: fetching the packages generation failed", "file", file, "err", err)
		return
	}
	next := prev
	next.VerifiedAt = w.now()
	if !f.NotModified {
		payload, err := VerifyJWS(f.Body)
		if err != nil {
			w.logger().WarnContext(ctx, "homebrew: packages file failed verification", "file", file, "err", err)
			return
		}
		at, found := GeneratedAt(payload)
		if !found {
			w.logger().WarnContext(ctx, "homebrew: packages file states no generation time", "file", file)
			return
		}
		sum := sha256.Sum256(payload)
		next.ETag = f.ETag
		if !ok || at.After(prev.LastModified) {
			next.ContentDigest, next.LastModified = "sha256:"+hex.EncodeToString(sum[:]), at
		}
	}
	if next.ContentDigest == "" {
		return
	}
	if err := w.Store.PublishGeneration(ctx, PackagesGeneration, next); err != nil {
		w.logger().WarnContext(ctx, "homebrew: publishing the packages generation failed", "err", err)
	}
}

// preindex adds every portable Ruby index's bottles to the map. A failure is
// logged and left to the next run.
func (w *SeedWorker) preindex(ctx context.Context) {
	if w.Indexes == nil {
		return
	}
	for _, repo := range PortableRubyRepositories {
		tags, err := w.Indexes.Tags(ctx, repo)
		if err != nil {
			w.logger().WarnContext(ctx, "homebrew: listing portable Ruby tags failed", "repository", repo, "err", err)
			continue
		}
		added := 0
		for _, tag := range tags {
			key := repo + ":" + tag
			if w.indexed.has(key) {
				continue
			}
			body, err := w.Indexes.Index(ctx, repo, tag)
			if err != nil {
				w.logger().WarnContext(ctx, "homebrew: reading a portable Ruby index failed", "repository", repo, "tag", tag, "err", err)
				continue
			}
			ix, err := ParseIndex(repo, body)
			if err != nil {
				// Not a bottle index brew could use either; not asked again.
				w.logger().WarnContext(ctx, "homebrew: unusable portable Ruby index", "repository", repo, "tag", tag, "err", err)
				w.indexed.add(key)
				continue
			}
			res, err := w.Store.PutBottles(ctx, ix.Rows(repo))
			if err != nil {
				w.logger().WarnContext(ctx, "homebrew: adding portable Ruby bottles failed", "repository", repo, "tag", tag, "err", err)
				continue
			}
			w.logConflicts(ctx, res.Conflicts)
			w.indexed.add(key)
			added += res.Inserted
		}
		if added > 0 {
			w.logger().InfoContext(ctx, "homebrew: portable Ruby bottles indexed", "repository", repo, "bottles", added)
		}
	}
}
