package homebrewpackage

import (
	"context"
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
