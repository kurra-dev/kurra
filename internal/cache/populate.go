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
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/registry/rubygems"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage"
)

// populate fetches art from adapter and writes it to storage under key.
// ctx is fetchMode's context.WithoutCancel(ctx) — deliberately not the
// triggering caller's own request context: populate may be serving
// several coalesced callers at once (see fetchMode), and one of them
// disconnecting shouldn't abort the fetch out from under the others —
// nor discard work that's about to warm the cache for the next request
// anyway. WithoutCancel keeps everything else ctx carries, though,
// trace context included, so populate's own span nests as a real child
// of the triggering request's span — same trace ID — rather than an
// independently-rooted trace merely linked back to it: an operator
// following the trace ID from an HTTP response now sees the fetch that
// filled the cache (and, transitively, whatever it triggered — SBOM
// generation included) as part of the very same trace. See
// the architecture doc.
func (g *Gateway) populate(ctx context.Context, store storage.Store, key string, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (err error) {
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

	// Re-check: a prior populate for this exact key may have completed
	// (and been evicted from inflight) between fetch's own Exists check
	// and this goroutine winning the singleflight race.
	exists, err := store.Exists(ctx, key)
	if err != nil {
		return fmt.Errorf("cache: check storage: %w", err)
	}
	if exists {
		return nil
	}

	// Checked before spending an upstream fetch on an artifact that's
	// just going to be rejected anyway — unlike the Scanner+Policy gate
	// below, neither of these depends on the artifact's content.
	// Reputation runs first: it's pure in-memory string comparison,
	// cheaper than any BlocklistChecker implementation.
	if err := g.checkNameGates(ctx, principal, art, adapter); err != nil {
		return err
	}
	art, err = g.withExpectedDigest(ctx, principal, art, adapter)
	if err != nil {
		return err
	}

	upstream, err := g.fetchUpstream(ctx, principal, art, adapter)
	if err != nil {
		return fmt.Errorf("cache: fetch upstream: %w", err)
	}
	upstream = g.withIdleTimeout(upstream)
	defer func() { _ = upstream.Close() }()

	// Hashed once, uniformly, regardless of ecosystem — every fetched
	// artifact already streams through here on its way to storage, so
	// there's nothing ecosystem-specific to key the hashing off of. Only
	// meaningful once store.Put has read tee to completion below.
	h256, h1, h512 := sha256.New(), sha1.New(), sha512.New() //nolint:gosec // see the crypto/sha1 import comment // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	hashes := io.MultiWriter(h256, h1, h512)
	// A file judged on its own bytes is also copied to a temp file as it passes.
	spool := g.newSpoolFor(adapter, art)
	defer spool.Close()
	if spool != nil {
		hashes = io.MultiWriter(hashes, spool)
	}
	tee := io.TeeReader(upstream, hashes)

	// The bytes are written under a name nothing serves from and only take
	// key once every check below has passed, so no request can be handed a
	// file that is about to be refused, and a refused file whose removal
	// fails is still never served.
	staged := pendingKey(key)
	promoted := false
	defer func() {
		if !promoted {
			if derr := store.Delete(ctx, staged); derr != nil {
				slog.ErrorContext(ctx, "could not remove a staged file", "ecosystem", art.Ecosystem, "tenant_id", principal.TenantID, "key", staged, "err", derr)
			}
		}
	}()

	size, err := store.Put(ctx, staged, tee)
	if err != nil {
		return fmt.Errorf("cache: write storage: %w", err)
	}

	err = checkSHA256(art, h256.Sum(nil))
	if err == nil {
		err = checkSHA512(art, h512.Sum(nil))
	}
	if err != nil {
		slog.ErrorContext(ctx, "upstream bytes failed integrity check, not cached", "ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", principal.TenantID, "upstream_id", art.UpstreamID, "err", err)
		return err
	}

	if g.Scanner != nil && g.Policy != nil {
		if err := g.gate(ctx, principal, store, staged, art); err != nil {
			return err
		}
		g.resolveRefusals(ctx, principal, art, policy.GateScan)
	}

	// The bytes now match the digest the upstream signed, so the signature
	// judged here covers exactly what was stored. A policy refusal removes
	// the file before it gets a catalog row.
	sig, judged := g.verifySignature(ctx, principal, art, adapter, spool)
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
	att, attJudged := g.verifyAttestation(ctx, art, adapter, spool)
	freshAtt := fresh
	if attJudged {
		freshAtt = &att
	}
	if err := g.checkAttestation(ctx, principal, art, key, adapter, freshAtt); err != nil {
		return err
	}

	// A package's own file can say what its name does not (an RPM's or
	// Alpine package's source package, a .deb's epoch), and advisories are
	// filed against that. The check made before the fetch had only the name,
	// so it is made again with what the file states, before the first client
	// is served; a refused package is not kept.
	facts := described(ctx, adapter, art, spool)
	if facts.CatalogSource != "" || facts.CatalogVersion != "" || facts.FactsUnreadable {
		if err := g.checkBlocklist(ctx, principal, facts); err != nil {
			return err
		}
	}
	if err := g.promote(ctx, store, staged, key, art.Ecosystem); err != nil {
		return fmt.Errorf("cache: write storage: %w", err)
	}
	promoted = true

	// Only docker/helm ever warrant an SBOM — every other ecosystem's
	// adapter never sets g.Jobs to anything but nil in the first place,
	// but the ecosystem check is cheap enough to keep here too rather
	// than trust that alone. See SBOMTrigger's doc for why art's own
	// content (a blob vs. a manifest) is enterprise/sbom's call, not
	// this package's.
	if g.Jobs != nil && (art.Ecosystem == "docker" || art.Ecosystem == "helm") {
		g.Jobs.Trigger(ctx, principal, art)
	}

	if g.Catalog != nil {
		sha256Hex := hex.EncodeToString(h256.Sum(nil))
		sha1Hex := hex.EncodeToString(h1.Sum(nil))
		sri := "sha512-" + base64.StdEncoding.EncodeToString(h512.Sum(nil))
		g.reportDigestChange(ctx, principal, art, key, sha256Hex)
		if err := g.Catalog.RecordCache(ctx, principal.TenantID, key, catalogArtifact(facts), size, sha256Hex, sha1Hex, sri); err != nil {
			recordBestEffortError(ctx, err)
		}
	}
	// After the catalog row exists: the record is kept on it.
	if judged {
		g.saveSignature(ctx, principal, key, sig)
	}
	if attJudged {
		g.saveAttestation(ctx, principal, key, att)
	}
	return nil
}

// PopulateFromBytes is populate's tail (store, hash, RecordCache) for a
// caller that already has art's full body in hand rather than an
// io.Reader to fetch from an adapter — the only caller today is
// internal/api's ociProxyGetAuthenticated, for its tag-addressed
// manifest branch. A tag-addressed OCI/Helm manifest has to be relayed
// to the client live as it's read from upstream, since the digest it
// resolves to (and therefore whether it's even cacheable, or blocked)
// isn't known until the body has already arrived — see that function's
// doc — so it can't go through Fetch/FetchWithMode the way every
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
	if art.Name == "" {
		art.Name = art.CatalogName
	}
	if art.CatalogVersion != "" {
		art.Version = art.CatalogVersion
	}
	if art.Version != "" {
		return art
	}
	switch art.Ecosystem {
	case "npm":
		if v, ok := npm.TarballVersion(art.Name, art.Path); ok {
			art.Version = v
		}
	case "pypi":
		// A .metadata or .asc sibling belongs to the same version as the
		// file it describes.
		p := strings.TrimSuffix(strings.TrimSuffix(art.Path, ".metadata"), ".asc")
		if v, ok := advisory.VersionFromPyPIFilename(art.Name, p); ok {
			art.Version = v
		}
	case "rubygems":
		if v, ok := (&rubygems.Adapter{}).ReleaseVersion(art); ok {
			// A platform gem's file name appends the platform after a hyphen,
			// which a gem version never contains.
			art.Version, _, _ = strings.Cut(v, "-")
		}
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
		return fmt.Errorf("cache: check storage: %w", err)
	}
	if !exists {
		if _, err := store.Put(ctx, key, r); err != nil {
			return fmt.Errorf("cache: write storage: %w", err)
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
			return fmt.Errorf("cache: check storage: %w", err)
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
		return fmt.Errorf("cache: write storage: %w", err)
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

// gate runs the just-written key back through Scanner+Policy, deleting it
// and returning ErrArtifactBlocked if the verdict isn't policy.Allow.
// Only reached when both Scanner and Policy are configured (see populate)
// — only Allow serves the artifact.
func (g *Gateway) gate(ctx context.Context, principal auth.Principal, store storage.Store, key string, art registry.Artifact) (err error) {
	ctx, span := g.tracer.Start(ctx, "cache.gate", trace.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}()

	rc, err := store.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("cache: read back for scan: %w", err)
	}
	defer func() { _ = rc.Close() }()

	report, err := g.Scanner.Scan(ctx, rc)
	if err != nil {
		return fmt.Errorf("cache: scan: %w", err)
	}
	span.SetAttributes(attribute.Int("gate.finding_count", len(report.Findings)))
	verdict, err := g.Policy.Evaluate(ctx, report)
	if err != nil {
		return fmt.Errorf("cache: policy evaluate: %w", err)
	}
	span.SetAttributes(attribute.String("gate.decision", verdict.Decision.String()))
	if verdict.Decision == policy.Block {
		g.recordRefusal(ctx, principal, art, verdict, policy.GateScan)
		return &ErrArtifactBlocked{Artifact: art, Verdict: verdict}
	}
	return nil
}
