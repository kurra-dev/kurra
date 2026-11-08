package cache

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // legacy checksum display alongside sha256/sri, not used for anything security-sensitive — see enterprise/npmpublish's identical justification
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage"
)

// populate fetches art from adapter and commits it to storage under key once
// every check has passed, leaving s what the commit returned and, where the
// file is still on local disk, its spool for s's subscribers to read.
// ctx is the coalesced fill's own context (see deliver) — deliberately not
// the triggering caller's own request context: populate may be serving
// several coalesced callers at once, and one of them
// disconnecting shouldn't abort the fetch out from under the others —
// nor discard work that's about to warm the cache for the next request
// anyway. It keeps everything else the request's context carries, though,
// trace context included, so populate's own span nests as a real child
// of the triggering request's span — same trace ID — rather than an
// independently-rooted trace merely linked back to it: an operator
// following the trace ID from an HTTP response now sees the fetch that
// filled the cache (and, transitively, whatever it triggered — SBOM
// generation included) as part of the very same trace. See
// the architecture doc.
func (g *Gateway) populate(ctx context.Context, store storage.Store, key string, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, s *fillSession) (err error) {
	// A fill started while serving a hit is a miss of its own: its checks
	// queue as a miss's do.
	ctx = withoutHitLane(ctx)
	ctx, span := g.tracer.Start(ctx, "cache.populate", trace.WithAttributes(
		attribute.String("ecosystem", art.Ecosystem),
		attribute.String("tenant_id", principal.TenantID),
	))
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}()
	g.enterFillState(s, fillQueued)

	// Checked before spending an upstream fetch on an artifact that's
	// just going to be rejected anyway — neither of these depends on the
	// artifact's content, unlike the checks made once it is stored.
	// Reputation runs first: it's pure in-memory string comparison,
	// cheaper than any BlocklistChecker implementation.
	if err := g.checkNameGates(ctx, principal, art, adapter); err != nil {
		return err
	}
	art, err = g.withExpectedDigest(ctx, principal, art, adapter)
	if err != nil {
		return err
	}

	upstream, err := g.fetchUpstream(ctx, principal, art, adapter, s.waitersCount())
	if err != nil {
		return fmt.Errorf("cache: fetch upstream: %w", err)
	}
	size := registry.BodySize(upstream)
	body := &bodyEnd{ReadCloser: g.withIdleTimeout(upstream)}
	defer func() { _ = body.Close() }()
	g.enterFillState(s, fillFilling)

	// Each byte is written once, to the spool, hashed as it is, and sent to
	// storage in parts that take key only at the commit below, once every
	// check has passed: no request can be handed a file that is about to be
	// refused, and a refused file leaves nothing readable.
	// The one exception: a file whose client checks it against a digest it
	// already holds may be tailed by the requests waiting on the fill (see
	// mayTail), and a fill that does not commit cuts them short.
	w, err := g.newFillWriter(ctx, store, key, principal.TenantID, adapter, art, size, g.mayTail(ctx, principal, key, art, adapter, size))
	if err != nil {
		s.noTail()
		return err
	}
	defer w.close()
	if w.pinned {
		tail := newFillTail(s, w.spool, size)
		w.spool.tail = tail
		// Before the upload is aborted, which can take a while: the tails stop
		// at once, and the next fill of the file has none.
		defer func() {
			if !w.committed {
				why := err
				if why == nil {
					why = errNotCommitted
				}
				tail.stop(why)
				g.turnTailOff(key)
			}
		}()
	} else {
		s.noTail()
	}
	err = w.copyFrom(body)
	g.observeBody(ctx, artifactCall(principal, art, adapter), body.err)
	if err != nil {
		return err
	}
	// The checks, the commit and the records after it run for a bounded
	// number of fills at once; the rest wait their turn with their bytes held.
	g.enterFillState(s, fillWaitingCheck)
	releaseCheck, err := g.takeCheckSlot(ctx, principal.TenantID)
	if err != nil {
		return err
	}
	defer releaseCheck()
	g.enterFillState(s, fillChecking)
	spool, digests := w.spooled(), w.digests()

	err = checkSHA256(art, digests.sha256)
	if err == nil {
		err = checkSHA512(art, digests.sha512)
	}
	if err != nil {
		slog.ErrorContext(ctx, "upstream bytes failed integrity check, not cached", "ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", principal.TenantID, "upstream_id", art.UpstreamID, "err", err)
		return err
	}

	// The bytes now match the digest the upstream signed, so the signature
	// judged here covers exactly what was stored. A policy refusal removes
	// the file before it gets a catalog row.
	sig, judged, err := g.verifySignature(ctx, principal, art, adapter, spool, digests)
	if err != nil {
		slog.ErrorContext(ctx, "upstream bytes refused: a definitive verification failed, not cached", "ecosystem", art.Ecosystem, "name", art.Name, "version", art.Version, "tenant_id", principal.TenantID, "upstream_id", art.UpstreamID, "err", err)
		return err
	}
	var fresh *signature.Record
	if judged {
		fresh = &sig
	}
	if err := g.checkSignature(ctx, principal, art, key, adapter, fresh); err != nil {
		return err
	}
	// The build attestation is a second record where the adapter also has a
	// registry signature; where it is the adapter's only verification it is the
	// record judged above.
	att, attJudged := g.verifyAttestation(ctx, principal, art, adapter, spool)
	freshAtt := fresh
	if attJudged {
		freshAtt = &att
	}
	if err := g.checkAttestation(ctx, principal, art, key, adapter, freshAtt); err != nil {
		return err
	}

	// A package's own file can say what its name does not (an RPM's or
	// Alpine package's source package, a .deb's epoch), and advisories are
	// filed against that; the license it states is the only place a
	// distribution package's license is written. The check made before the
	// fetch had only the name, so it is made again with what the file states,
	// before the first client is served; a refused package is not kept.
	facts := described(ctx, adapter, art, spool)
	if facts.CatalogSource != "" || facts.CatalogVersion != "" || facts.CatalogLicense != "" || facts.FactsUnreadable {
		if err := g.checkBlocklist(ctx, principal, facts); err != nil {
			return err
		}
	}
	// Every check has passed: the file takes its key.
	g.enterFillState(s, fillCommitting)
	info, err := w.commit()
	if err != nil {
		return err
	}

	// The records after the commit are best effort, and the requests waiting
	// on the fill wait for them, so together they get a deadline.
	recordCtx, cancelRecords := context.WithTimeout(ctx, durationOr(g.recordTimeout, fillRecordTimeout))
	defer cancelRecords()
	info.LastModified = committedLastModified(recordCtx, store, key, info)
	if g.Catalog != nil {
		sha256Hex := hex.EncodeToString(digests.sha256)
		sha1Hex := hex.EncodeToString(digests.sha1)
		sri := "sha512-" + base64.StdEncoding.EncodeToString(digests.sha512)
		g.reportDigestChange(recordCtx, principal, art, key, sha256Hex)
		if err := g.Catalog.RecordCache(recordCtx, principal.TenantID, key, catalogArtifact(facts), info.Size, sha256Hex, sha1Hex, sri); err != nil {
			recordBestEffortError(ctx, err)
		}
	}
	// After the catalog row exists: the record is kept on it.
	if judged {
		g.saveSignature(recordCtx, principal, key, sig)
	}
	if attJudged {
		g.saveAttestation(recordCtx, principal, key, att)
	}
	// Docker and helm images and charts get a generated SBOM, homebrew
	// bottles the one they embed. See SBOMTrigger's doc for why art's own
	// content (a blob vs. a manifest) is enterprise/sbom's call, not this
	// package's; a manifest that holds no image (an attestation a client
	// pulled, a signature) is the one exception, since only the bytes say so.
	if g.Jobs != nil && (art.Ecosystem == string(ecosystem.Docker) || art.Ecosystem == string(ecosystem.Helm) || art.Ecosystem == string(ecosystem.Homebrew)) &&
		!holdsNoImage(art, spool) {
		g.Jobs.Trigger(ctx, principal, art)
	}
	s.setStored(info, w.handOff(), g.spoolLeaveFor(ctx, store, key, info.ETag))
	return nil
}

// committedLastModified is when storage says the object committed as info was
// last modified, for the Last-Modified the requests waiting on its fill are
// given: a client that resumes with If-Range on it (apt does) then matches the
// stored object. A commit does not say, so it costs one Stat per fill, not per
// request; zero when the store cannot say, or now holds another object.
func committedLastModified(ctx context.Context, store storage.Store, key string, info storage.ObjectInfo) time.Time {
	st, ok := store.(storage.Stater)
	if !ok {
		return time.Time{}
	}
	got, err := st.Stat(ctx, key)
	if err != nil || (info.ETag != "" && got.ETag != "" && got.ETag != info.ETag) {
		return time.Time{}
	}
	return got.LastModified
}

// PopulateFromBytes is populate's tail (store, hash, RecordCache) for a
// caller that already has art's full body in hand rather than an
// io.Reader to fetch from an adapter — the only caller today is
// internal/api's ociProxyGetAuthenticated, for its tag-addressed
// manifest branch. A tag-addressed OCI/Helm manifest has to be relayed
// to the client live as it's read from upstream, since the digest it
// resolves to (and therefore whether it's even cacheable, or blocked)
// isn't known until the body has already arrived — see that function's
// doc — so it can't go through FetchWithAdapter the way every
// digest-addressed manifest and every blob already does. Without this,
// a tag-only-resolved manifest never gets a catalog row at all, which
// silently starves everything keyed on one: the console's artifact
// detail lookup (checksums, Download, Governance, Vulnerabilities/
// Attestations placeholders) 404s for it even though the manifest is
// sitting right there in storage under its own digest.
//
// Idempotent — a no-op once key already exists, since a concurrent
// digest-addressed fetch of the very same manifest (or a second tag
// pointing at it) may have already populated it; re-hashing and
// re-writing an identical blob would be redundant work, not a
// correctness fix. Same graceful-degradation posture as populate's own
// Catalog.RecordCache call: a Catalog error here is recorded on the
// span, never returned to the caller, since a bookkeeping failure must
// never turn an already-relayed-to-the-client response into a visible
// error somewhere else. Does not itself check Blocklist — by the time
// body is in hand it has already been streamed to the client, so
// there's nothing left to refuse; the caller checks Blocklist before
// ever requesting it (see ociProxyGetAuthenticated).
func (g *Gateway) PopulateFromBytes(ctx context.Context, principal auth.Principal, art registry.Artifact, body []byte) error {
	return g.storeFromBytes(ctx, principal, art, body, false)
}

// PutFromBytes is PopulateFromBytes that overwrites an existing key. For a
// hosted publish that already holds its database claim on art:
// anything already at the key is an orphan of
// an earlier failed attempt, not a copy of body, and must not be served.
func (g *Gateway) PutFromBytes(ctx context.Context, principal auth.Principal, art registry.Artifact, body []byte) error {
	return g.storeFromBytes(ctx, principal, art, body, true)
}

// BlobInfo describes a blob the caller already checksummed while streaming it.
type BlobInfo struct {
	Size   int64
	SHA256 string // hex
	SHA1   string // hex
	SRI    string // "sha512-<base64>"
}

// catalogArtifact is art as its catalog row records it: an npm, PyPI or
// RubyGems file's version lives only in its file name, so it is filled in
// here rather than on art itself, whose empty Version keeps the storage
// key unchanged.
func catalogArtifact(art registry.Artifact) registry.Artifact {
	if art.CatalogVersion != "" {
		art.Version = art.CatalogVersion
	}
	if art.Version != "" {
		return art
	}
	if v, ok := fileversion.Of(art.Ecosystem, art.Name, art.Path); ok {
		art.Version = v
	}
	return art
}

// PutBlob streams r to art's key, for content-addressed keys where the key
// names the bytes. An object already at the key is taken to be the same
// bytes and left alone, and a failed write never deletes the key, because
// another upload of identical content may rely on it. The catalog row is
// recorded either way.
func (g *Gateway) PutBlob(ctx context.Context, principal auth.Principal, art registry.Artifact, r io.Reader, info BlobInfo) error {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return err
	}
	key := storageKey(principal, art)

	exists, err := store.Exists(ctx, key)
	if err != nil {
		return storageFailure("check", err)
	}
	if !exists {
		if _, err := store.Put(ctx, key, r); err != nil {
			return storageFailure("write", err)
		}
	}
	if g.Catalog != nil {
		if err := g.Catalog.RecordCache(ctx, principal.TenantID, key, catalogArtifact(art), info.Size, info.SHA256, info.SHA1, info.SRI); err != nil {
			recordBestEffortError(ctx, err)
		}
	}
	return nil
}

func (g *Gateway) storeFromBytes(ctx context.Context, principal auth.Principal, art registry.Artifact, body []byte, overwrite bool) error {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return err
	}
	key := storageKey(principal, art)

	if !overwrite {
		exists, err := store.Exists(ctx, key)
		if err != nil {
			return storageFailure("check", err)
		}
		if exists {
			return nil
		}
	}

	sum256 := sha256.Sum256(body)
	if err := checkSHA256(art, sum256[:]); err != nil {
		return err
	}

	size, err := store.Put(ctx, key, bytes.NewReader(body))
	if err != nil {
		_ = store.Delete(ctx, key) // best-effort: don't leave a truncated entry behind, masquerading as a valid hit
		return storageFailure("write", err)
	}

	if g.Catalog != nil {
		sum1 := sha1.Sum(body) //nolint:gosec // same posture as populate's own sha1 use above — checksum display parity, not a security boundary // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
		sum512 := sha512.Sum512(body)
		sha256Hex := hex.EncodeToString(sum256[:])
		sha1Hex := hex.EncodeToString(sum1[:])
		sri := "sha512-" + base64.StdEncoding.EncodeToString(sum512[:])
		if err := g.Catalog.RecordCache(ctx, principal.TenantID, key, catalogArtifact(art), size, sha256Hex, sha1Hex, sri); err != nil {
			recordBestEffortError(ctx, err)
		}
	}
	return nil
}

// recordBestEffortError attaches err to ctx's current span, if any, without
// changing the span's status — for a failure (Catalog/Blocklist) that
// should be visible in tracing but must never fail the request it
// happened alongside. See recordCacheResult for the same
// "trace.SpanFromContext, tolerate a no-op span" pattern.
func recordBestEffortError(ctx context.Context, err error) {
	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.RecordError(err)
	}
}
