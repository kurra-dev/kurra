package nuget

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
)

var _ registry.DigestLookupAdapter = (*Adapter)(nil)

// LooksUpDigest implements registry.DigestLookupAdapter: a .nupkg of a named
// package and version has a digest to look up. Every other document does not.
func (a *Adapter) LooksUpDigest(art registry.Artifact) bool {
	return art.Version != "" && ValidID(art.Name) && strings.HasSuffix(strings.ToLower(art.Path), ".nupkg")
}

// LookupDigests implements registry.DigestLookupAdapter. NuGet publishes a
// package's hash (base64 SHA-512, with the algorithm named) in its catalog
// entry, which the package's registration page links to as catalogEntry; the
// flat container has no hash beside the package. So the entry is found in the
// registration pages (which the age check reads too, and are kept briefly)
// and read.
//
// A feed that offers no registration, no catalog entry for the version, a
// catalog entry that states no hash (private feeds often have no catalog), or a
// hash in an algorithm the cache does not verify has no digest: the package is
// served as before. A lookup that could not be made (the feed is failing, or
// throttling) is an error, so a package is not stored unchecked because of an
// outage at the moment it was asked for.
func (a *Adapter) LookupDigests(ctx context.Context, art registry.Artifact, cred *registry.Credential) (sha256Hex, sha512Hex string, err error) {
	leaves, err := a.registrationLeaves(ctx, art, cred, art.Version)
	if err != nil {
		var status *registry.ErrUpstreamStatus
		if errors.Is(err, ErrNotOffered) || (errors.As(err, &status) && (status.StatusCode == http.StatusNotFound || status.StatusCode == http.StatusGone)) {
			return "", "", nil
		}
		return "", "", err
	}
	leaf, ok := leaves[normalizeVersion(art.Version)]
	if !ok || leaf.CatalogID == "" {
		return "", "", nil
	}

	res, err := a.get(ctx, leaf.CatalogID, a.catalogCredential(leaf.CatalogID, cred), "")
	if err != nil {
		return "", "", err
	}
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return "", "", nil
	case res.StatusCode != http.StatusOK:
		return "", "", &registry.ErrUpstreamStatus{Artifact: art, StatusCode: res.StatusCode}
	}
	var entry struct {
		PackageHash          string `json:"packageHash"`
		PackageHashAlgorithm string `json:"packageHashAlgorithm"`
	}
	if err := json.Unmarshal(res.Body, &entry); err != nil {
		return "", "", fmt.Errorf("nuget: invalid catalog entry: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(entry.PackageHash))
	if err != nil || len(raw) == 0 {
		return "", "", nil
	}
	switch strings.ToUpper(strings.TrimSpace(entry.PackageHashAlgorithm)) {
	case "SHA512":
		if len(raw) == 64 {
			return "", hex.EncodeToString(raw), nil
		}
	case "SHA256":
		if len(raw) == 32 {
			return hex.EncodeToString(raw), "", nil
		}
	}
	return "", "", nil
}

// catalogCredential is the credential a catalog entry may be fetched with: the
// same rule as every other document the registration names (only the service
// index's own origin, when the adapter discovers its resources from one).
func (a *Adapter) catalogCredential(target string, cred *registry.Credential) *registry.Credential {
	if a.Discover == nil && a.Upstream == "" {
		return a.indexOriginCredential(target, cred)
	}
	return cred
}
