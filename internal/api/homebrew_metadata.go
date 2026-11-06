package api

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/singleflight"

	"github.com/kurra-dev/kurra/internal/homebrewpackage"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
)

// HomebrewMetadataOptions configures the unauthenticated /homebrew/api/ route
// that serves Homebrew's signed metadata files.
type HomebrewMetadataOptions struct {
	// Client fetches the files from formulae.brew.sh, through the gateway.
	Client *homebrewpackage.MetadataClient
	// Dir is where this replica keeps its copies, in a directory of its own
	// it creates there.
	Dir string
	// BudgetBytes is the disk the copies may take, gzip copies included.
	BudgetBytes int64
	// Rate and Burst limit requests per client address (an IPv6 /64).
	Rate, Burst float64
	// PrefetchInterval is how often the replica fetches the files it does not
	// hold yet but will be asked for (homebrewpackage.AlwaysPrefetched, and
	// the tagged files any replica was asked for lately), once a homebrew
	// registry exists. Zero fetches nothing before it is asked.
	PrefetchInterval time.Duration
	// Lifetime ends prefetching when it is done: the process's own context.
	Lifetime context.Context
}

const (
	// homebrewMetadataTTL is how long a replica serves a copy without asking
	// formulae.brew.sh whether it is still current.
	homebrewMetadataTTL = time.Minute
	// homebrewMetadataMissTTL is how long a file formulae.brew.sh answered
	// 404 for is answered 404 without asking again.
	homebrewMetadataMissTTL = 5 * time.Minute
	// homebrewMetadataTagsTTL is how long the bottle tags a tagged file may
	// name are read from the map before reading them again.
	homebrewMetadataTagsTTL = 10 * time.Minute
	// homebrewMetadataNoTagsTTL is how long the map holding no bottle tags is
	// believed: a deployment whose first homebrew registry is being seeded
	// serves the tagged files soon after the seed, not ten minutes later.
	homebrewMetadataNoTagsTTL = 30 * time.Second
	// homebrewMetadataFetchTimeout bounds one fetch of a file: formula.jws.json
	// is about 5 MB compressed.
	homebrewMetadataFetchTimeout = 2 * time.Minute
	// homebrewLegacySkew is how far a file's Last-Modified may lag the one
	// held, or the published one, and still count as the same generation:
	// formulae.brew.sh's origins give one file Last-Modified values a second
	// or so apart. A file without a signed generation time is ordered by it.
	homebrewLegacySkew = 10 * time.Minute
	// homebrewMetadataFailTTL is how long a file that could not be fetched,
	// with no copy held, is answered 502 without asking again.
	homebrewMetadataFailTTL = 30 * time.Second
	// homebrewMetadataConcurrentFetches caps the files fetched at once.
	homebrewMetadataConcurrentFetches = 4
)

// homebrewMetadata serves Homebrew's signed metadata files to brew pointed at
// kurra with HOMEBREW_API_DOMAIN. Each replica fetches a file from
// formulae.brew.sh when it is asked for, verifies its signature, keeps it on
// disk with a gzip copy, and answers it with its own validators.
//
// A replica never serves an older generation than it already holds, nor one
// older than the generation the seed job last published to the database: a
// packages file by the generation time its signed payload states, any other
// by its Last-Modified. When formulae.brew.sh answers with an error, an older
// generation or a file that fails verification, the copy held is served.
//
// With PrefetchInterval set, the replica also fetches the files it will be
// asked for before it is asked. The one write the route makes to the database
// is that hint: which platform-tagged files clients ask for, a file at most
// once an hour per replica, and only a file on the allowlist for a platform
// the map knows.
type homebrewMetadata struct {
	deps    Deps
	opts    HomebrewMetadataOptions
	limiter *ratelimit.TokenBucket
	flight  singleflight.Group
	now     func() time.Time
	// verify checks a file's signature and returns its payload.
	verify func([]byte) ([]byte, error)

	// refreshing holds a slot per file being fetched.
	refreshing chan struct{}
	// dir is this process's own directory under opts.Dir.
	dir string

	mu      sync.Mutex
	files   map[string]*metadataCopy
	used    int64
	missing map[string]time.Time
	failed  map[string]time.Time
	tags    map[string]bool
	tagsAt  time.Time
	seq     int
	// noted is when this replica last recorded a tagged file as asked for.
	noted map[string]time.Time
}

// metadataCopy is one file as this replica holds it.
type metadataCopy struct {
	// digest is sha256:<hex> of the file's bytes, which kurra's ETag names.
	digest string
	// order is the generation time the file is ordered by.
	order        time.Time
	lastModified time.Time
	upstreamETag string
	checked      time.Time
	path, gzPath string
	size         int64
	lastUsed     time.Time
}

// homebrewMetadataDirPrefix names the directories this route creates under
// the configured one: it only ever removes its own.
const homebrewMetadataDirPrefix = "kurra-homebrew-metadata-"

func newHomebrewMetadata(deps Deps, opts HomebrewMetadataOptions) (*homebrewMetadata, error) {
	if err := os.MkdirAll(opts.Dir, 0o700); err != nil {
		return nil, fmt.Errorf("homebrew metadata directory: %w", err)
	}
	removeStaleMetadataDirs(opts.Dir)
	dir, err := os.MkdirTemp(opts.Dir, homebrewMetadataDirPrefix)
	if err != nil {
		return nil, fmt.Errorf("homebrew metadata directory: %w", err)
	}
	return &homebrewMetadata{
		deps: deps, opts: opts, limiter: ratelimit.NewTokenBucket(), now: homebrewMetadataClock, verify: homebrewMetadataVerify,
		refreshing: make(chan struct{}, homebrewMetadataConcurrentFetches), dir: dir,
		files: map[string]*metadataCopy{}, missing: map[string]time.Time{}, failed: map[string]time.Time{},
		noted: map[string]time.Time{},
	}, nil
}

const (
	// homebrewMetadataNoteInterval is how often a replica records a tagged
	// file as asked for: the record is a hint for prefetching, and a request
	// writes to the database at most this often per file, whatever the
	// traffic.
	homebrewMetadataNoteInterval = time.Hour
	// homebrewMetadataRequestedFor is how long a tagged file stays in the
	// prefetch set after it was last asked for.
	homebrewMetadataRequestedFor = 30 * 24 * time.Hour
	// homebrewMetadataPrefetchedTagged caps the tagged files prefetched, most
	// recently asked for first, so the set stays within the disk budget.
	homebrewMetadataPrefetchedTagged = 16
	// homebrewMetadataPrefetchRetry is how soon prefetching looks again while
	// no homebrew registry exists yet (the map holds no bottle tags).
	homebrewMetadataPrefetchRetry = time.Minute
)

// noteRequest records a tagged file as asked for, at most once per
// homebrewMetadataNoteInterval per file on this replica. A failure is logged:
// the record only saves a later client a slow first fetch.
func (h *homebrewMetadata) noteRequest(ctx context.Context, file string) {
	if !homebrewpackage.IsTaggedMetadataFile(file) {
		return
	}
	now := h.now()
	h.mu.Lock()
	last, seen := h.noted[file]
	due := !seen || now.Sub(last) >= homebrewMetadataNoteInterval
	if due {
		h.noted[file] = now
	}
	h.mu.Unlock()
	if !due {
		return
	}
	nctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := h.deps.HomebrewMap.NoteMetadataRequest(nctx, file, now); err != nil {
		slog.WarnContext(ctx, "homebrew: recording a metadata request failed", "file", file, "err", err)
	}
}

// prefetch fetches, one at a time, the files this replica will be asked for
// and does not hold, every PrefetchInterval: brew gives up on a slow first
// fetch and reads formulae.brew.sh instead, which a client that cannot reach
// it cannot. A copy held is refreshed on demand, as any other. Nothing is
// fetched while no homebrew registry exists.
func (h *homebrewMetadata) prefetch(ctx context.Context) {
	for {
		wait := h.opts.PrefetchInterval
		if !h.prefetchOnce(ctx) {
			wait = homebrewMetadataPrefetchRetry
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// prefetchOnce runs one prefetch pass, false when nothing is in use yet.
func (h *homebrewMetadata) prefetchOnce(ctx context.Context) bool {
	tags, err := h.deps.HomebrewMap.BottleTags(ctx)
	if err != nil || len(tags) == 0 {
		return false
	}
	files := slices.Clone(homebrewpackage.AlwaysPrefetched)
	requested, err := h.deps.HomebrewMap.RequestedMetadata(ctx, h.now().Add(-homebrewMetadataRequestedFor), homebrewMetadataPrefetchedTagged)
	if err != nil {
		slog.WarnContext(ctx, "homebrew: reading the requested metadata files failed", "err", err)
	}
	files = append(files, requested...)
	known := h.knownTag(ctx)
	for _, file := range files {
		if ctx.Err() != nil {
			return true
		}
		if _, ok := homebrewpackage.MetadataFile(file, known); !ok {
			continue
		}
		h.mu.Lock()
		held := h.files[file] != nil
		h.mu.Unlock()
		if !held {
			h.current(ctx, file)
		}
	}
	return true
}

// removeStaleMetadataDirs removes what earlier processes left in dir: their
// own directories, untouched for a day. Anything else in dir is left alone,
// and so is a directory another process running now still writes to.
func removeStaleMetadataDirs(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), homebrewMetadataDirPrefix) {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

// The clock and signature check the route uses; package vars so tests can
// run time forward and sign files with a key of their own.
var (
	homebrewMetadataClock  = time.Now
	homebrewMetadataVerify = homebrewpackage.VerifyJWS
)

// registerHomebrewMetadataRoute mounts /homebrew/api/<file>, without
// authentication: brew reads these files before it has any credential to
// send, and they are public and signed. Nothing is registered without
// Deps.HomebrewMetadata.
func registerHomebrewMetadataRoute(engine *gin.Engine, deps Deps) {
	if deps.HomebrewMetadata == nil || deps.HomebrewMap == nil {
		return
	}
	h, err := newHomebrewMetadata(deps, *deps.HomebrewMetadata)
	if err != nil {
		slog.Error("homebrew: metadata route not served", "err", err)
		return
	}
	engine.GET("/homebrew/api/*file", h.serve)
	engine.HEAD("/homebrew/api/*file", h.serve)
	if h.opts.PrefetchInterval > 0 && h.opts.Lifetime != nil {
		go h.prefetch(h.opts.Lifetime)
	}
}

// clientAddressKey is the rate limit key of a client address: the address,
// or its /64 for IPv6, where one host usually holds the whole prefix.
func clientAddressKey(addr string) string {
	ip := net.ParseIP(addr)
	if ip == nil {
		return addr
	}
	if ip.To4() == nil {
		return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
	}
	return ip.String()
}

// serve answers one of Homebrew's signed metadata files, once its signature
// verifies, without authentication: brew fetches them before it sends any
// credential.
//
// @Summary		Homebrew's signed formula metadata (HOMEBREW_API_DOMAIN)
// @Tags			homebrew
// @Param			file	path	string	true	"A signed metadata file brew reads, such as formula.jws.json or internal/packages.arm64_sequoia.jws.json"
// @Success		200	{object}	object	"the file"
// @Success		304	{string}	string	"not modified"
// @Failure		404	{string}	string	"not a file brew reads, or not one kurra holds"
// @Failure		429	{string}	string	"rate limited; retry"
// @Failure		502	{string}	string	"formulae.brew.sh answered with no verifiable copy, and none is held"
// @Failure		503	{string}	string	"formulae.brew.sh cannot be reached now, and no copy is held; retry"
// @Router			/homebrew/api/{file} [get]
// @Router			/homebrew/api/{file} [head]
func (h *homebrewMetadata) serve(c *gin.Context) {
	if ok, retry, _ := h.limiter.Allow("homebrew-metadata:"+clientAddressKey(c.ClientIP()), h.opts.Rate, h.opts.Burst); !ok {
		c.Header("Retry-After", strconv.Itoa(max(1, int(retry.Seconds()+0.5))))
		c.String(http.StatusTooManyRequests, "too many requests")
		return
	}
	ctx := c.Request.Context()
	file := strings.TrimPrefix(c.Param("file"), "/")
	if _, ok := homebrewpackage.MetadataFile(file, h.knownTag(ctx)); !ok {
		c.String(http.StatusNotFound, "not found")
		return
	}
	h.mu.Lock()
	missed, isMissing := h.missing[file]
	h.mu.Unlock()
	if isMissing && h.now().Sub(missed) < homebrewMetadataMissTTL {
		c.String(http.StatusNotFound, "not found")
		return
	}
	cp, status := h.current(ctx, file)
	if cp == nil {
		c.String(status, http.StatusText(status))
		return
	}
	h.noteRequest(ctx, file)
	h.write(c, cp)
}

// knownTag is whether tag is a platform the map holds bottles for: a tagged
// file for any other is a 404 without asking formulae.brew.sh.
func (h *homebrewMetadata) knownTag(ctx context.Context) func(string) bool {
	return func(tag string) bool {
		h.mu.Lock()
		ttl := homebrewMetadataTagsTTL
		if len(h.tags) == 0 {
			ttl = homebrewMetadataNoTagsTTL
		}
		stale := h.now().Sub(h.tagsAt) >= ttl
		h.mu.Unlock()
		if stale {
			// One read for every request waiting on it. A failed read keeps
			// the tags known until the next TTL, so a database outage is not
			// asked again on every request.
			_, _, _ = h.flight.Do("\x00bottle tags", func() (any, error) {
				tags, err := h.deps.HomebrewMap.BottleTags(context.WithoutCancel(ctx))
				h.mu.Lock()
				defer h.mu.Unlock()
				h.tagsAt = h.now()
				if err != nil {
					slog.WarnContext(ctx, "homebrew: reading bottle tags failed", "err", err)
					return nil, nil
				}
				known := make(map[string]bool, len(tags))
				for _, t := range tags {
					known[t] = true
				}
				h.tags = known
				return nil, nil
			})
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.tags[tag]
	}
}

// homebrewMetadataHeldWait is how long a request for a file a copy is held of
// waits for its refresh before the copy held is served, the refresh going on
// for the next request. brew gives up on a download that sends under 100
// bytes a second for 5 seconds and reads the file from formulae.brew.sh
// instead, so a slow formulae.brew.sh must not hold the client that long. A
// var for tests.
var homebrewMetadataHeldWait = 2 * time.Second

// current is the copy to serve for file, refreshed when it is older than
// homebrewMetadataTTL: one refresh per file at a time, on a context of its own
// so a client going away does not fail the others waiting on it. With a copy
// held, a request waits for the refresh for homebrewMetadataHeldWait at most.
// nil comes with the status to answer.
func (h *homebrewMetadata) current(ctx context.Context, file string) (*metadataCopy, int) {
	h.mu.Lock()
	cp := h.files[file]
	fresh := cp != nil && h.now().Sub(cp.checked) < homebrewMetadataTTL
	if cp != nil {
		cp.lastUsed = h.now()
	}
	failed, hasFailed := h.failed[file]
	h.mu.Unlock()
	if fresh {
		return cp, http.StatusOK
	}
	if cp == nil && hasFailed && h.now().Sub(failed) < homebrewMetadataFailTTL {
		return nil, http.StatusBadGateway
	}
	type result struct {
		cp     *metadataCopy
		status int
	}
	ch := h.flight.DoChan(file, func() (any, error) {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), homebrewMetadataFetchTimeout)
		defer cancel()
		// Few files are fetched at once, whichever they are: each is read
		// whole and verified in memory.
		select {
		case h.refreshing <- struct{}{}:
			defer func() { <-h.refreshing }()
		case <-fctx.Done():
			if cp != nil {
				return result{cp, http.StatusOK}, nil
			}
			return result{nil, http.StatusServiceUnavailable}, nil
		}
		got, status := h.refresh(fctx, file, cp)
		return result{got, status}, nil
	})
	// A copy below the published generation is never served, so it is no
	// copy to fall back on: the request waits for the refresh. (The refresh
	// drops such a copy, but only once it has a fetch slot.)
	if cp == nil || cp.order.Before(h.floor(ctx, file)) {
		r := (<-ch).Val.(result)
		return r.cp, r.status
	}
	wait := time.NewTimer(homebrewMetadataHeldWait)
	defer wait.Stop()
	select {
	case res := <-ch:
		r := res.Val.(result)
		return r.cp, r.status
	case <-wait.C:
	case <-ctx.Done():
	}
	h.mu.Lock()
	held := h.files[file] == cp
	h.mu.Unlock()
	if !held {
		// The refresh replaced or dropped it, and its files with it.
		r := (<-ch).Val.(result)
		return r.cp, r.status
	}
	return cp, http.StatusOK
}

// floor is the oldest generation of file any replica may serve, from what the
// seed job published.
func (h *homebrewMetadata) floor(ctx context.Context, file string) time.Time {
	key, skew := homebrewpackage.FormulaFile, homebrewLegacySkew
	switch {
	case homebrewpackage.IsPackagesFile(file):
		key, skew = homebrewpackage.PackagesGeneration, 0
	case file != homebrewpackage.FormulaFile:
		return time.Time{}
	}
	g, ok, err := h.deps.HomebrewMap.Generation(ctx, key)
	if err != nil || !ok {
		if err != nil {
			slog.WarnContext(ctx, "homebrew: reading the published generation failed", "file", file, "err", err)
		}
		return time.Time{}
	}
	if key == homebrewpackage.PackagesGeneration {
		// The floor is one platform's file of the latest run; the others of
		// that run are generated within minutes of it.
		return g.LastModified.Add(-time.Hour)
	}
	return g.LastModified.Add(-skew)
}

// refresh asks formulae.brew.sh for file, conditionally when a copy is held,
// and returns the copy to serve.
func (h *homebrewMetadata) refresh(ctx context.Context, file string, held *metadataCopy) (*metadataCopy, int) {
	floor := h.floor(ctx, file)
	// A copy below the published generation is not served again, so it is
	// not revalidated either: a 304 from an origin as far behind would keep
	// it.
	if held != nil && held.order.Before(floor) {
		h.drop(file)
		held = nil
	}
	// A failure keeps what is held until the TTL runs out again, and with
	// nothing held is answered from memory for a while: a misbehaving
	// upstream is not asked once per client request.
	keep := func(reason string, err error) (*metadataCopy, int) {
		if held != nil {
			slog.InfoContext(ctx, "homebrew: serving the metadata copy held", "file", file, "reason", reason, "err", err)
			h.touch(held, "")
			return held, http.StatusOK
		}
		slog.WarnContext(ctx, "homebrew: no metadata copy to serve", "file", file, "reason", reason, "err", err)
		h.mu.Lock()
		h.failed[file] = h.now()
		h.mu.Unlock()
		return nil, http.StatusBadGateway
	}
	etag := ""
	if held != nil {
		etag = held.upstreamETag
	}
	f, err := h.opts.Client.Fetch(ctx, file, etag)
	var st *registry.ErrUpstreamStatus
	switch {
	case errors.As(err, &st) && st.StatusCode == http.StatusNotFound && held != nil:
		// A copy is held: one 404 does not take it away.
		return keep("404", err)
	case errors.As(err, &st) && st.StatusCode == http.StatusNotFound:
		h.mu.Lock()
		h.missing[file] = h.now()
		h.mu.Unlock()
		return nil, http.StatusNotFound
	case err != nil:
		return keep("fetch failed", err)
	case f.NotModified:
		h.touch(held, "")
		return held, http.StatusOK
	}
	payload, err := h.verify(f.Body)
	if err != nil {
		return keep("verification failed", err)
	}
	order := f.LastModified
	skew := homebrewLegacySkew
	if homebrewpackage.IsPackagesFile(file) {
		at, ok := homebrewpackage.GeneratedAt(payload)
		if !ok {
			return keep("no generation time", nil)
		}
		order, skew = at, 0
	}
	sum := sha256.Sum256(f.Body)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	switch {
	case held != nil && digest == held.digest:
		h.touch(held, f.ETag)
		return held, http.StatusOK
	case held != nil && order.Before(held.order.Add(-skew)):
		// An older generation than the one held: an origin behind the rest.
		return keep("older generation", nil)
	case order.Before(floor):
		return keep("older than the published generation", nil)
	}
	// Within the skew of the copy held, the new copy takes its order, so
	// small steps back never add up.
	if held != nil && order.Before(held.order) {
		order = held.order
	}
	cp, err := h.store(file, f.Body, digest, order, f.LastModified, f.ETag)
	if err != nil {
		return keep("storing failed", err)
	}
	return cp, http.StatusOK
}

// touch records that held was confirmed now, with upstream's ETag for it when
// one is given.
func (h *homebrewMetadata) touch(held *metadataCopy, etag string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	held.checked = h.now()
	if etag != "" {
		held.upstreamETag = etag
	}
}

// store writes body and its gzip copy to disk and makes them file's copy,
// removing the one they replace and, while over budget, the least recently
// used others.
func (h *homebrewMetadata) store(file string, body []byte, digest string, order, lastModified time.Time, etag string) (*metadataCopy, error) {
	h.mu.Lock()
	h.seq++
	base := filepath.Join(h.dir, strconv.Itoa(h.seq))
	h.mu.Unlock()
	if err := writeFileAtomic(base+".json", func(w io.Writer) error { _, err := w.Write(body); return err }); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(base+".json.gz", func(w io.Writer) error {
		zw := gzip.NewWriter(w)
		if _, err := zw.Write(body); err != nil {
			return err
		}
		return zw.Close()
	}); err != nil {
		_ = os.Remove(base + ".json")
		return nil, err
	}
	gzInfo, err := os.Stat(base + ".json.gz")
	if err != nil {
		return nil, err
	}
	now := h.now()
	cp := &metadataCopy{
		digest: digest, order: order, lastModified: lastModified, upstreamETag: etag, checked: now, lastUsed: now,
		path: base + ".json", gzPath: base + ".json.gz", size: int64(len(body)) + gzInfo.Size(),
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if old := h.files[file]; old != nil {
		h.removeLocked(old)
	}
	h.files[file] = cp
	delete(h.failed, file)
	h.used += cp.size
	h.evictLocked(file)
	return cp, nil
}

func (h *homebrewMetadata) drop(file string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if cp := h.files[file]; cp != nil {
		h.removeLocked(cp)
		delete(h.files, file)
	}
}

// removeLocked deletes cp's files. A request already reading them keeps its
// open handle.
func (h *homebrewMetadata) removeLocked(cp *metadataCopy) {
	_ = os.Remove(cp.path)
	_ = os.Remove(cp.gzPath)
	h.used -= cp.size
}

// evictLocked removes the least recently used copies other than keep while
// the copies are over budget.
func (h *homebrewMetadata) evictLocked(keep string) {
	if h.used <= h.opts.BudgetBytes {
		return
	}
	names := make([]string, 0, len(h.files))
	for name := range h.files {
		if name != keep {
			names = append(names, name)
		}
	}
	sort.Slice(names, func(i, j int) bool { return h.files[names[i]].lastUsed.Before(h.files[names[j]].lastUsed) })
	for _, name := range names {
		if h.used <= h.opts.BudgetBytes {
			return
		}
		h.removeLocked(h.files[name])
		delete(h.files, name)
	}
}

func writeFileAtomic(path string, write func(io.Writer) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := write(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// write answers with cp: gzip when the client takes it and asked for no
// range, else the file as it is. Each has its own ETag, the file's digest, so
// a client sees one validator whichever origin kurra fetched it from;
// If-None-Match, If-Modified-Since and Range are answered by
// http.ServeContent.
func (h *homebrewMetadata) write(c *gin.Context, cp *metadataCopy) {
	path, etag := cp.path, `"`+cp.digest+`"`
	gz := acceptsGzip(c.GetHeader("Accept-Encoding")) && c.GetHeader("Range") == ""
	if gz {
		path, etag = cp.gzPath, `W/"`+cp.digest+`-gzip"`
		c.Header("Content-Encoding", "gzip")
	}
	f, err := os.Open(path)
	if err != nil {
		// Evicted while being chosen; the next request fetches it again.
		c.Writer.Header().Del("Content-Encoding")
		c.Header("Retry-After", "1")
		c.String(http.StatusServiceUnavailable, "retry")
		return
	}
	defer func() { _ = f.Close() }()
	c.Header("Vary", "Accept-Encoding")
	c.Header("Cache-Control", "public, max-age=60")
	c.Header("Content-Type", "application/json")
	c.Header("ETag", etag)
	http.ServeContent(c.Writer, c.Request, "", cp.lastModified, f)
}
