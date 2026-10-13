package cache

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// withExpectedDigest returns art with the digest its registry's metadata
// states for it, for an adapter that publishes digests (registry.DigestAdapter)
// when the request carried none. The bytes fetched next are then held to it
// before they are stored, so a tampered or corrupted upstream response is
// refused rather than cached and served to every later client.
//
// It runs only on a miss: a cached object was verified when it was stored.
// The metadata comes from the copy the client's own metadata request left in
// memory when there is one, so a download costs no extra upstream request in
// the normal case. When the digest cannot be looked up the fetch fails: with
// no digest to check, storing the bytes would leave them unverified.
func (g *Gateway) withExpectedDigest(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (registry.Artifact, error) {
	if art.ExpectedSHA256 != "" || art.ExpectedSHA512 != "" {
		return art, nil
	}
	if dl, ok := adapter.(registry.DigestLookupAdapter); ok {
		return g.withLookedUpDigest(ctx, principal, art, adapter, dl)
	}
	da, ok := adapter.(registry.DigestAdapter)
	if !ok {
		return art, nil
	}
	metaArt, ok := da.DigestMetadata(art)
	if !ok {
		return art, nil
	}

	body, err := g.metadataBody(ctx, principal, metaArt, adapter)
	if err != nil {
		return art, fmt.Errorf("cache: look up expected digest: %w", err)
	}

	art.ExpectedSHA256, art.ExpectedSHA512 = da.ExpectedDigests(art, body)
	return art, nil
}

// withLookedUpDigest is withExpectedDigest for an adapter that finds the digest
// itself (registry.DigestLookupAdapter), with the request's credential, rate
// limit and backoff. A lookup that cannot be made fails the fetch; one the
// registry answers with no digest lets the file through without one.
func (g *Gateway) withLookedUpDigest(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, dl registry.DigestLookupAdapter) (registry.Artifact, error) {
	if !dl.LooksUpDigest(art) {
		return art, nil
	}
	type digests struct{ sha256, sha512 string }
	var (
		got digests
		err error
	)
	if _, self := dl.(registry.SelfThrottledLookup); self {
		got.sha256, got.sha512, err = dl.LookupDigests(ctx, art, nil)
	} else {
		call := UpstreamCall{Principal: principal, Artifact: art, Adapter: adapter, Throttled: true}
		got, err = CallUpstream(ctx, g, call, func(ctx context.Context, cred *registry.Credential) (digests, error) {
			s256, s512, err := dl.LookupDigests(ctx, art, cred)
			return digests{s256, s512}, err
		})
	}
	if err != nil {
		// A repository document that is missing is not the package being
		// missing, which a handler would answer with a 404 for the file.
		var status *registry.ErrUpstreamStatus
		if errors.As(err, &status) && (status.StatusCode == http.StatusNotFound || status.StatusCode == http.StatusGone) {
			err = fmt.Errorf("the repository's index answered %d", status.StatusCode)
		}
		return art, fmt.Errorf("cache: look up expected digest: %w", err)
	}
	art.ExpectedSHA256, art.ExpectedSHA512 = got.sha256, got.sha512
	return art, nil
}

// metadataBody returns the body of the metadata document metaArt names: the
// copy the client's own metadata request left in memory when there is one,
// else a live fetch.
func (g *Gateway) metadataBody(ctx context.Context, principal auth.Principal, metaArt registry.Artifact, adapter registry.Adapter) ([]byte, error) {
	if cached, found := g.metaCache.get(principal.TenantID + ":" + metaArt.CacheKey()); found {
		return cached.body, nil
	}
	// Throttled: the digest is read just before the fetch it guards, so it
	// stays away from an upstream that has asked to be left alone.
	res, err := g.FetchMetadataLiveThrottled(ctx, principal, metaArt, adapter)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("metadata for %s answered %d", metaArt.Name, res.StatusCode)
	}
	return res.Body, nil
}
