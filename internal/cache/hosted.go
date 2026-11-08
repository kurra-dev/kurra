package cache

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage"
)

// DeliveryConfig is how redirect delivery behaves deployment-wide.
type DeliveryConfig struct {
	// RedirectMinBytes is the smallest object sent to storage with a 307.
	RedirectMinBytes int64
	// PresignTTL is how long a presigned URL stays valid.
	PresignTTL time.Duration
}

// OpenRange opens art in principal's tenant's storage from offset to its
// end: a ranged read where the store supports one, else a full read with the
// first offset bytes skipped. Returns storage.ErrNotFound on a miss.
func (g *Gateway) OpenRange(ctx context.Context, principal auth.Principal, art registry.Artifact, offset int64) (io.ReadCloser, error) {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return nil, err
	}
	key := storageKey(principal, art)
	if rg, ok := store.(storage.RangeGetter); ok {
		return rg.GetRange(ctx, key, offset)
	}
	rc, err := store.Get(ctx, key)
	if err != nil || offset <= 0 {
		return rc, err
	}
	if _, err := io.CopyN(io.Discard, rc, offset); err != nil {
		_ = rc.Close()
		return nil, fmt.Errorf("cache: skip to %d: %w", offset, err)
	}
	return rc, nil
}

// RecordHostedFile catalogues a file a hosted registry stored at key itself,
// so it is listed with every other package. sha256Hex is the file's SHA-256;
// the SRI is derived from it. Best-effort, like a mirror's catalog row: the
// publish does not fail for it.
func (g *Gateway) RecordHostedFile(ctx context.Context, tenantID, key string, art registry.Artifact, size int64, sha256Hex string) {
	if g.Catalog == nil {
		return
	}
	var sri string
	if raw, err := hex.DecodeString(sha256Hex); err == nil {
		sri = "sha256-" + base64.StdEncoding.EncodeToString(raw)
	}
	if err := g.Catalog.RecordCache(ctx, tenantID, key, art, size, sha256Hex, "", sri); err != nil {
		recordBestEffortError(ctx, err)
	}
}

// ForgetHostedFile drops the catalog row of a file of the hosted registry
// registryID that was removed, so it is no longer listed. Best-effort.
func (g *Gateway) ForgetHostedFile(ctx context.Context, tenantID, registryID string, art registry.Artifact) {
	forgetter, ok := g.Catalog.(catalog.FileForgetter)
	if !ok {
		return
	}
	if err := forgetter.ForgetFile(ctx, tenantID, registryID+"/", art); err != nil {
		recordBestEffortError(ctx, err)
	}
}

// ForgetHostedKey drops the catalog row of the object stored at key, which was
// deleted or taken out of the registry. Best-effort.
func (g *Gateway) ForgetHostedKey(ctx context.Context, tenantID, key string) {
	forgetter, ok := g.Catalog.(catalog.FileForgetter)
	if !ok {
		return
	}
	if err := forgetter.ForgetKey(ctx, tenantID, key); err != nil {
		recordBestEffortError(ctx, err)
	}
}

// ForgetHostedFilesExcept drops the catalog rows of the package ecosystem/name
// of the hosted registry registryID whose version is not in keepVersions.
// Best-effort.
func (g *Gateway) ForgetHostedFilesExcept(ctx context.Context, tenantID, registryID, ecosystem, name string, keepVersions []string) {
	forgetter, ok := g.Catalog.(catalog.FileForgetter)
	if !ok {
		return
	}
	if err := forgetter.ForgetFilesExcept(ctx, tenantID, registryID+"/", ecosystem, name, keepVersions); err != nil {
		recordBestEffortError(ctx, err)
	}
}

// RecordHostedVerification keeps what a hosted registry's publish-time check
// found about the stored file at key, as the record a mirror keeps for a
// cached file, so package detail shows both the same way. keyID is the
// registered key that vouched for the file, empty unless state is verified.
// Best-effort: the publish has already been judged, and a record that cannot
// be kept leaves the file reading as not recorded.
func (g *Gateway) RecordHostedVerification(ctx context.Context, tenantID, key string, state signature.State, keyID, reason string) {
	if g.Signatures == nil {
		return
	}
	rec := signature.Record{State: state, Scheme: registry.SchemeSignature, KeyID: keyID, Reason: reason, VerifiedAt: time.Now()}
	if err := g.Signatures.Save(ctx, tenantID, key, rec); err != nil {
		recordBestEffortError(ctx, err)
	}
}

// HostedVerification returns what RecordHostedVerification kept for the file at
// key. ok is false when nothing was kept, or the file was replaced since.
func (g *Gateway) HostedVerification(ctx context.Context, tenantID, key string) (rec signature.Record, ok bool, err error) {
	if g.Signatures == nil {
		return signature.Record{}, false, nil
	}
	return g.Signatures.Stored(ctx, tenantID, key)
}

// CheckBlocklist runs art through the manual governance override (deny,
// isolate), returning *ErrArtifactBlocked when it refuses art.
// Hosted reads call it themselves, since they don't go through FetchWithAdapter.
func (g *Gateway) CheckBlocklist(ctx context.Context, principal auth.Principal, art registry.Artifact) error {
	return g.checkBlocklist(ctx, principal, art)
}

// BlockedVersions returns the verdict of each of versions of art's package
// that the manual governance override blocks, for a listing that marks them.
// It asks the blocklist itself, live, so a listing shows a block as soon as
// it is set, and records no refusal, since nothing was refused. A blocklist
// that can judge a package's versions together is asked once.
func (g *Gateway) BlockedVersions(ctx context.Context, principal auth.Principal, art registry.Artifact, versions []string) (map[string]policy.Verdict, error) {
	if g.Blocklist == nil || len(versions) == 0 {
		return nil, nil
	}
	verdicts, err := checkVersions(ctx, g.Blocklist, principal, art, versions)
	if err != nil {
		return nil, err
	}
	var blocked map[string]policy.Verdict
	for v, verdict := range verdicts {
		if verdict.Decision == policy.Block {
			if blocked == nil {
				blocked = make(map[string]policy.Verdict)
			}
			blocked[v] = verdict
		}
	}
	return blocked, nil
}

// HostedBlocks returns what the manual blocks refuse among ecosystem's hosted
// packages (hosted) or its mirrors' packages for principal's tenant. It is nil
// when nothing can be refused: no blocklist, or one that cannot answer for a
// whole ecosystem, whose refusals the downloads still apply.
func (g *Gateway) HostedBlocks(ctx context.Context, principal auth.Principal, ecosystem string, hosted bool) (HostedBlocks, error) {
	if g == nil || g.Blocklist == nil {
		return nil, nil
	}
	b, ok := g.Blocklist.(BlocklistEcosystemChecker)
	if !ok {
		return nil, nil
	}
	return b.HostedBlocks(ctx, principal, ecosystem, hosted)
}

// HasBlocklist reports whether a manual governance blocklist is configured,
// so a listing knows whether it can have anything to mark.
func (g *Gateway) HasBlocklist() bool { return g != nil && g.Blocklist != nil }

// checkVersions asks b about versions of art's package together when it can,
// and one version at a time otherwise, returning the verdicts other than
// Allow.
func checkVersions(ctx context.Context, b BlocklistChecker, principal auth.Principal, art registry.Artifact, versions []string) (map[string]policy.Verdict, error) {
	if batch, ok := b.(BlocklistVersionsChecker); ok {
		return batch.CheckVersions(ctx, principal, art, versions)
	}
	return checkEachVersion(ctx, b, principal, art, versions)
}

// checkEachVersion is checkVersions through Check alone.
func checkEachVersion(ctx context.Context, b BlocklistChecker, principal auth.Principal, art registry.Artifact, versions []string) (map[string]policy.Verdict, error) {
	var out map[string]policy.Verdict
	for _, v := range versions {
		a := art
		a.Version, a.Path = v, ""
		verdict, err := b.Check(ctx, principal, a)
		if err != nil {
			return nil, err
		}
		if verdict.Decision != policy.Allow {
			if out == nil {
				out = make(map[string]policy.Verdict)
			}
			out[v] = verdict
		}
	}
	return out, nil
}
