package helmhosted

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/helmrepo"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// maxProvBytes bounds a provenance file, which holds a chart's metadata, a
// signature and a digest.
const maxProvBytes int64 = 1 << 20

// checkProvenance judges the provenance file of a push, nil when the push has
// none, under the registry's signature policy, and returns what to keep about
// it. The file is checked against the OpenPGP keys registered on the registry
// and must state the digest of the chart it came with. Under verify, a file
// that does not hold up refuses the push; a chart without one, or a registry
// without keys, is accepted and recorded as such. Under require, only a chart
// whose file verified is accepted.
func (g *gate) checkProvenance(ctx context.Context, p ociregistry.ManifestPush, md Metadata, chart descJSON, prov *descJSON) (signature.Record, error) {
	require := registries.SignaturePolicy(g.reg.Settings) == registries.SignaturePolicyRequire
	rec := signature.Record{Scheme: registry.SchemeSignature, VerifiedAt: time.Now().UTC()}

	if prov == nil {
		if require {
			return rec, invalidManifest("this registry requires signed charts: the push has no provenance file")
		}
		rec.State, rec.Reason = signature.StateUnsigned, "no provenance file was published with the chart"
		return rec, nil
	}
	keys, err := g.activeKeys(ctx)
	if err != nil {
		return rec, err
	}
	if len(keys) == 0 {
		if require {
			return rec, invalidManifest("this registry requires signed charts, but no signing key is registered on it to check the provenance file against")
		}
		rec.State, rec.Reason = signature.StateUnverifiable, "no signing key is registered on this registry to check the provenance file against"
		return rec, nil
	}
	body, err := readBounded(ctx, p, prov.Digest, maxProvBytes, "the provenance file")
	if err != nil {
		return rec, err
	}
	v := helmrepo.CheckProvenance(keys, body, []string{helmrepo.ChartFile(md.Name, md.Version)}, md.Name, md.Version, "registry", chartSHA256(ctx, p, chart.Digest))
	if v.State != signature.StateVerified {
		return rec, invalidManifest("the provenance file is not accepted: %s", v.Reason)
	}
	rec.State, rec.KeyID = signature.StateVerified, v.KeyID
	return rec, nil
}

// activeKeys returns the OpenPGP keys registered on the registry that are not
// revoked.
func (g *gate) activeKeys(ctx context.Context) ([]signingkeys.Key, error) {
	if g.h.cfg.SigningKeys == nil {
		return nil, nil
	}
	all, err := g.h.cfg.SigningKeys.List(ctx, g.reg.TenantID, g.reg.ID)
	if err != nil {
		return nil, err
	}
	return signingkeys.Active(all, signingkeys.KeyTypeOpenPGP), nil
}

// chartSHA256 returns the chart archive's SHA-256 as lower-case hex: the digest
// the push names when it is a SHA-256 one (the engine has already checked the
// blob against it), else the hash of the stored blob.
func chartSHA256(ctx context.Context, p ociregistry.ManifestPush, digest string) func() (string, error) {
	return func() (string, error) {
		if sum, ok := strings.CutPrefix(digest, "sha256:"); ok {
			return strings.ToLower(sum), nil
		}
		rc, err := p.OpenBlob(ctx, digest)
		if err != nil {
			return "", err
		}
		defer func() { _ = rc.Close() }()
		h := sha256.New()
		if _, err := io.Copy(h, rc); err != nil {
			return "", err
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	}
}
