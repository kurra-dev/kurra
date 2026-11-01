package cache

import (
	"context"
	"crypto/sha1" //nolint:gosec // the catalog records sha1 as clients address it
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage"
)

// errBackgroundPutIncomplete is what the pipe's writer sees when the background
// write ended without finishing, which only a panic in it can cause.
var errBackgroundPutIncomplete = errors.New("cache: background put did not complete")

// fetchDirect streams adapter's response to the caller and to storage
// concurrently (io.Pipe + io.TeeReader), so the caller sees the first
// bytes immediately instead of waiting for the whole artifact to land on
// disk first. Deliberately does not go through inflight: fanning one
// upstream response out to N coalesced callers would need a broadcast
// reader, not just a wait/replay — a reasonable follow-up, not built here
// (see the architecture doc). Still rate-limited and credentialed exactly
// like populate. The checks that need the full artifact bytes run at the end
// of the stream — see FetchMode's doc comment — which is the one tradeoff
// FetchModeDirect exists for.
//
// Reputation/Blocklist are a different story and are NOT skipped:
// checked here exactly like populate checks them, and for the same
// reason populate's own comment gives — neither depends on the
// artifact's content (a name/version lookup), so there's no
// "caller already has the bytes" tradeoff excusing skipping them, and an
// isolated/denylisted artifact must not stream straight
// through just because this tenant's fetch_mode is "direct". Checked
// before spending rate-limit budget or an upstream credential on a
// fetch that's about to be rejected anyway, same ordering as populate.
func (g *Gateway) fetchDirect(ctx context.Context, principal auth.Principal, store storage.Store, key string, art registry.Artifact, adapter registry.Adapter) (io.ReadCloser, error) {
	if err := g.clearToServe(ctx, principal, art, "", adapter); err != nil {
		return nil, err
	}
	art, err := g.withExpectedDigest(ctx, principal, art, adapter)
	if err != nil {
		return nil, err
	}

	upstream, err := g.fetchUpstream(ctx, principal, art, adapter, nil)
	if err != nil {
		return nil, fmt.Errorf("cache: fetch upstream: %w", err)
	}
	upstream = g.withIdleTimeout(upstream)

	// What the stream turned out to be, set by the end-of-stream check and
	// read by the background write once the stream has ended cleanly.
	var tail directTail

	pr, pw := io.Pipe()
	// Keeps ctx's values (the trace) but not its cancellation, like
	// populate: the request ends the moment the client has the last
	// byte, which is while the object store is still finishing this
	// write, and cancelling it then would leave nothing cached for the
	// next request. An incomplete download is still not stored — the
	// reader's Close hands the pipe the error that makes the Put fail.
	g.goroutines.Go(context.WithoutCancel(ctx), "cache.background_put", func(bgCtx context.Context) {
		var putErr error
		completed := false
		// Registered first, so it runs last. A panic unwinds this function's
		// deferred calls before safego's recover runs, so this cannot see the
		// panic and must not wait for it: completed says whether the body ran
		// to its end. Without it a panic would leave the writer blocked on a
		// pipe nobody reads, and the client's download would hang.
		defer func() {
			err := putErr
			if !completed && err == nil {
				err = errBackgroundPutIncomplete
			}
			_ = pr.CloseWithError(err) // unblock a writer stuck on a Put that returned early
		}()
		putCtx, span := g.tracer.Start(bgCtx, "cache.background_put", trace.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
		defer span.End()
		// Staged and promoted only once the whole body arrived intact, so an
		// aborted download never touches key (a late cleanup of it could
		// otherwise remove a good copy another request has stored since).
		staged := pendingKey(key)
		var size int64
		// A stalled write fails the client's stream too: its reads feed pr.
		size, putErr = g.watchedPut(putCtx, store, staged, pr)
		if putErr == nil {
			putErr = g.promote(putCtx, store, staged, key, art.Ecosystem)
		}
		if putErr != nil {
			span.RecordError(putErr)
			span.SetStatus(codes.Error, putErr.Error())
			_ = store.Delete(putCtx, staged)
		} else {
			g.recordDirect(putCtx, principal, art, key, size, &tail)
		}
		completed = true
	})

	// Every check below is verified at EOF: a failure surfaces as the final
	// read's error, so the client's delivery is aborted (see streamFetched)
	// and the background Put aborts (Close passes the error to the pipe), so
	// nothing is cached. They are the checks populate makes before it
	// promotes a file: the expected digest, the definitive content verdict
	// (the Go checksum database) and the blocklist on what the package's own
	// file states.
	t := &teeReadCloser{upstream: upstream, pw: pw}
	h256, h1, h512 := sha256.New(), sha1.New(), sha512.New() //nolint:gosec // the catalog records sha1 as clients address it // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	writers := []io.Writer{pw, h256, h1, h512}
	spool := g.newSpoolFor(adapter, art)
	if spool != nil {
		t.spool = spool
		writers = append(writers, spool)
	}
	t.tee = io.TeeReader(upstream, io.MultiWriter(writers...))
	t.verify = func() error {
		if err := checkSHA256(art, h256.Sum(nil)); err != nil {
			return err
		}
		if err := checkSHA512(art, h512.Sum(nil)); err != nil {
			return err
		}
		sig, judged, err := g.verifySignature(ctx, principal, art, adapter, spool, &fileDigests{sha1: h1.Sum(nil), sha256: h256.Sum(nil), sha512: h512.Sum(nil)})
		if err != nil {
			return err
		}
		// The registry-signature and build-attestation policies are enforced
		// here exactly as populate enforces them (populate.go), so a `require`
		// policy refuses an unsigned or invalid file on a direct-mode pull
		// instead of only recording the verdict. key is "" because the blob is
		// not yet promoted when this runs; fresh carries the verdict judged
		// above, so no second upstream read happens.
		var fresh *signature.Record
		if judged {
			fresh = &sig
		}
		if err := g.checkSignature(ctx, principal, art, "", adapter, fresh); err != nil {
			return err
		}
		att, attJudged := g.verifyAttestation(ctx, principal, art, adapter, spool)
		freshAtt := fresh
		if attJudged {
			freshAtt = &att
		}
		if err := g.checkAttestation(ctx, principal, art, "", adapter, freshAtt); err != nil {
			return err
		}
		facts := described(ctx, adapter, art, spool)
		if facts.CatalogSource != "" || facts.CatalogVersion != "" || facts.CatalogLicense != "" || facts.FactsUnreadable {
			if err := g.checkBlocklist(ctx, principal, facts); err != nil {
				return err
			}
		}
		tail.set(facts, sig, judged, h256.Sum(nil), h1.Sum(nil), h512.Sum(nil))
		return nil
	}
	return t, nil
}

// directTail is what fetchDirect's end-of-stream check found, kept for the
// background write to record once the file is promoted.
type directTail struct {
	mu                            sync.Mutex
	ok                            bool
	facts                         registry.Artifact
	sig                           signature.Record
	judged                        bool
	sha256Sum, sha1Sum, sha512Sum []byte
}

func (d *directTail) set(facts registry.Artifact, sig signature.Record, judged bool, s256, s1, s512 []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ok, d.facts, d.sig, d.judged = true, facts, sig, judged
	d.sha256Sum, d.sha1Sum, d.sha512Sum = s256, s1, s512
}

// recordDirect is populate's bookkeeping after a promotion: the catalog row
// the advisory sweep, license and source-package checks read, the SBOM
// trigger, and the signature record, which is kept on the catalog row.
func (g *Gateway) recordDirect(ctx context.Context, principal auth.Principal, art registry.Artifact, key string, size int64, d *directTail) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.ok {
		return
	}
	if g.Jobs != nil && (art.Ecosystem == string(ecosystem.Docker) || art.Ecosystem == string(ecosystem.Helm)) {
		g.Jobs.Trigger(ctx, principal, art)
	}
	if g.Catalog != nil {
		sha256Hex := hex.EncodeToString(d.sha256Sum)
		g.reportDigestChange(ctx, principal, art, key, sha256Hex)
		sri := "sha512-" + base64.StdEncoding.EncodeToString(d.sha512Sum)
		if err := g.Catalog.RecordCache(ctx, principal.TenantID, key, catalogArtifact(d.facts), size, sha256Hex, hex.EncodeToString(d.sha1Sum), sri); err != nil {
			recordBestEffortError(ctx, err)
		}
	}
	if d.judged {
		g.saveSignature(ctx, principal, key, d.sig)
	}
}

// teeReadCloser is fetchDirect's returned io.ReadCloser: reads come from
// upstream, tee'd into pw (the background Storage.Put's source) as they
// go. Close must tell pw whether the read side finished cleanly (a real
// io.EOF) or not (an early Close, or a real read/write error) — reusing
// pw.Close's ordinary EOF for an incomplete read would let the background
// Put treat a truncated stream as a complete, validly-cached artifact.
type teeReadCloser struct {
	tee      io.Reader
	upstream io.Closer
	pw       *io.PipeWriter
	doneErr  error
	verify   func() error  // optional end-of-stream integrity check
	spool    *contentSpool // optional temp copy a content verifier reads at EOF
}

func (t *teeReadCloser) Read(p []byte) (int, error) {
	n, err := t.tee.Read(p)
	if err == io.EOF && t.verify != nil {
		if verr := t.verify(); verr != nil {
			err = verr
		}
	}
	if err != nil {
		t.doneErr = err
	}
	return n, err
}

func (t *teeReadCloser) Close() error {
	if t.spool != nil {
		t.spool.Close()
	}
	upstreamErr := t.upstream.Close()

	var pipeErr error
	if t.doneErr == io.EOF {
		pipeErr = t.pw.Close() // a clean, complete read — let the background Put see a normal EOF too
	} else {
		err := t.doneErr
		if err == nil {
			err = io.ErrClosedPipe // Close was called before the read ever finished (e.g. the caller gave up early)
		}
		pipeErr = t.pw.CloseWithError(err)
	}

	if upstreamErr != nil {
		return upstreamErr
	}
	return pipeErr
}
