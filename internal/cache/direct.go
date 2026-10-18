package cache

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"fmt"
	"io"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// fetchDirect streams adapter's response to the caller and to storage
// concurrently (io.Pipe + io.TeeReader), so the caller sees the first
// bytes immediately instead of waiting for the whole artifact to land on
// disk first. Deliberately does not go through inflight: fanning one
// upstream response out to N coalesced callers would need a broadcast
// reader, not just a wait/replay — a reasonable follow-up, not built here
// (see the architecture doc). Still rate-limited and credentialed exactly
// like populate. Never gated by Scanner/Policy — see FetchMode's doc
// comment: that gate needs the full artifact bytes before it can decide,
// which is the one tradeoff FetchModeDirect exists for.
//
// Reputation/Blocklist are a different story and are NOT skipped:
// checked here exactly like populate checks them, and for the same
// reason populate's own comment gives — neither depends on the
// artifact's content (a name/version lookup, not a scan), so there's no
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

	upstream, err := g.fetchUpstream(ctx, principal, art, adapter)
	if err != nil {
		return nil, fmt.Errorf("cache: fetch upstream: %w", err)
	}
	upstream = g.withIdleTimeout(upstream)

	pr, pw := io.Pipe()
	go func() {
		// Keeps ctx's values (the trace) but not its cancellation, like
		// populate: the request ends the moment the client has the last
		// byte, which is while the object store is still finishing this
		// write, and cancelling it then would leave nothing cached for the
		// next request. An incomplete download is still not stored — the
		// reader's Close hands the pipe the error that makes the Put fail.
		putCtx, span := g.tracer.Start(context.WithoutCancel(ctx), "cache.background_put", trace.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
		// Staged and promoted only once the whole body arrived intact, so an
		// aborted download never touches key (a late cleanup of it could
		// otherwise remove a good copy another request has stored since).
		staged := pendingKey(key)
		_, putErr := store.Put(putCtx, staged, pr)
		if putErr == nil {
			putErr = g.promote(putCtx, store, staged, key, art.Ecosystem)
		}
		if putErr != nil {
			span.RecordError(putErr)
			span.SetStatus(codes.Error, putErr.Error())
			_ = store.Delete(putCtx, staged)
		}
		span.End()
		_ = pr.CloseWithError(putErr) // unblock a writer stuck on a Put that returned early
	}()

	// Every check below is verified at EOF: a failure surfaces as the final
	// read's error, so the client's delivery is aborted (see streamFetched)
	// and the background Put aborts (Close passes the error to the pipe), so
	// nothing is cached.
	t := &teeReadCloser{upstream: upstream, pw: pw}
	writers := []io.Writer{pw}
	var checks []func() error

	if art.ExpectedSHA256 != "" || art.ExpectedSHA512 != "" {
		h256, h512 := sha256.New(), sha512.New()
		writers = append(writers, h256, h512)
		checks = append(checks, func() error {
			if err := checkSHA256(art, h256.Sum(nil)); err != nil {
				return err
			}
			return checkSHA512(art, h512.Sum(nil))
		})
	}

	// A content verifier (the Go checksum database) produces the one verdict
	// populate calls definitive and refuses before it promotes a cached copy.
	// Direct mode streams straight through, so without spooling the bytes and
	// running the same check at EOF that refusal would be skipped entirely and
	// a module the checksum database refutes would be served and cached. See
	// the 2026-10-18 security audit Finding 6.
	if _, ok := contentVerifierFor(adapter, art); ok && g.Signatures != nil {
		if spool := g.newSpoolFor(adapter, art); spool != nil {
			t.spool = spool
			writers = append(writers, spool)
			checks = append(checks, func() error {
				_, _, err := g.verifySignature(ctx, principal, art, adapter, spool)
				return err
			})
		}
	}

	if len(writers) == 1 {
		t.tee = io.TeeReader(upstream, pw)
	} else {
		t.tee = io.TeeReader(upstream, io.MultiWriter(writers...))
	}
	if len(checks) > 0 {
		t.verify = func() error {
			for _, check := range checks {
				if err := check(); err != nil {
					return err
				}
			}
			return nil
		}
	}
	return t, nil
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
