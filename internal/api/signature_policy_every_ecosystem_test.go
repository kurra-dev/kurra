package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// requireSignature refuses a file whose kept record does not pass, as the
// enterprise registry signature policy does in `require` mode: it reads the
// record, verifies the file if there is none, and blocks on anything but a
// verified or not-applicable result.
type requireSignature struct{}

func (requireSignature) CheckSignature(ctx context.Context, _ auth.Principal, _ registry.Artifact, lookup cache.SignatureLookup) (cache.SignatureVerdict, error) {
	rec, found, err := lookup.Stored(ctx)
	if err != nil {
		return cache.SignatureVerdict{}, err
	}
	if !found || rec.State == signature.StateUnverifiable {
		rec = lookup.Verify(ctx)
	}
	if rec.Passes() {
		return cache.SignatureVerdict{}, nil
	}
	return cache.SignatureVerdict{Blocked: true, Reason: rec.Reason}, nil
}

// requireVerification puts the recorder and the `require` policy behind gw.
func requireVerification(gw *cache.Gateway) {
	gw.Signatures = signature.New(nil)
	gw.Signature = requireSignature{}
}

// storedRecords are the records kept for the files under a registry's prefix.
func storedRecords(t *testing.T, gw *cache.Gateway, tenantID string, keys []string) []signature.Record {
	t.Helper()
	var out []signature.Record
	for _, k := range keys {
		if rec, ok, _ := gw.Signatures.Stored(context.Background(), tenantID, k); ok {
			out = append(out, rec)
		}
	}
	return out
}

// Cargo and Composer publish nothing to verify a file against, so `require`
// has nothing to hold their files to: they are served, with no record, instead
// of being refused for lacking one.
func TestSignaturePolicy_RequireLeavesCargoAndComposerAlone(t *testing.T) {
	t.Run("cargo", func(t *testing.T) {
		env := newCargoMirrorEnv(t)
		requireVerification(env.deps.Gateway)
		if rec := env.get("/cargo/mirror-a/api/v1/crates/foo/1.0.0/download"); rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: there is nothing to require for a crate", rec.Code)
		}
	})
	t.Run("composer", func(t *testing.T) {
		env := newComposerMirrorEnv(t)
		requireVerification(env.deps.Gateway)
		urls := composerDistURLs(t, env.get("/composer/mirror-a/p2/psr/log.json").Body.Bytes(), "psr/log")
		if len(urls) == 0 {
			t.Fatal("the composer mirror lists no dist")
		}
		if rec := env.get(pathOnly(t, urls[0])); rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: there is nothing to require for a dist", rec.Code)
		}
	})
}

// A provider archive is held to its signed SHA256SUMS, and the verification is
// kept with the file; a module has nothing to be checked against and passes.
func TestSignaturePolicy_RequireOnTerraform(t *testing.T) {
	t.Run("a provider the signed checksums vouch for is served and recorded as verified", func(t *testing.T) {
		env := newTFMirrorEnv(t)
		requireVerification(env.deps.Gateway)
		zip, _, _ := env.providerLocations(t, tfHostA)
		if rec := env.archive(tfHostA, zip); rec.Code != http.StatusOK {
			t.Fatalf("zip: status = %d, body = %s", rec.Code, rec.Body.String())
		}
		page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.regA.ID), "", 0)
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, o := range page.Objects {
			keys = append(keys, o.Key)
		}
		recs := storedRecords(t, env.deps.Gateway, tfHostTenant, keys)
		if len(recs) != 1 || recs[0].State != signature.StateVerified || recs[0].KeyID == "" {
			t.Fatalf("records = %+v, want one verified record naming the key", recs)
		}
	})

	t.Run("a provider that is not what the checksums say is never served or stored", func(t *testing.T) {
		env := newTFMirrorEnv(t)
		requireVerification(env.deps.Gateway)
		zip, _, _ := env.providerLocations(t, tfHostA)
		env.a.setHooks(nil, func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path == "/zip" {
				_, _ = w.Write([]byte("a different archive"))
				return true
			}
			return false
		})
		if rec := env.archive(tfHostA, zip); rec.Code == http.StatusOK {
			t.Fatalf("status = %d: an archive that does not match its signed checksums was served", rec.Code)
		}
		if env.storage.Len() != 0 {
			t.Errorf("%d objects stored, want none: the archive must not be cached", env.storage.Len())
		}
	})

	t.Run("a module has nothing to be checked against and is served", func(t *testing.T) {
		env := newTFMirrorEnv(t)
		requireVerification(env.deps.Gateway)
		module := env.moduleLocation(t, tfHostA)
		if rec := env.archive(tfHostA, module); rec.Code != http.StatusOK {
			t.Fatalf("module: status = %d, want 200: the module protocol publishes nothing to require", rec.Code)
		}
	})
}

// signedProvenance is a provenance file as `helm package --sign` writes it.
func signedProvenance(t *testing.T, signer *openpgp.Entity, file, digest string) []byte {
	t.Helper()
	text := fmt.Sprintf("apiVersion: v2\nname: nginx\nversion: 1.2.0\n\n...\nfiles:\n  %s: sha256:%s\n", file, digest)
	var out bytes.Buffer
	w, err := clearsign.Encode(&out, signer.PrivateKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(text))
	_ = w.Close()
	return out.Bytes()
}

func registeredKey(t *testing.T, signer *openpgp.Entity) signingkeys.Key {
	t.Helper()
	var pub bytes.Buffer
	aw, _ := armor.Encode(&pub, openpgp.PublicKeyType, nil)
	if err := signer.Serialize(aw); err != nil {
		t.Fatal(err)
	}
	_ = aw.Close()
	parsed, err := signingkeys.Parse(pub.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return signingkeys.Key{KeyType: signingkeys.KeyTypeOpenPGP, PublicKey: parsed[0].PublicKey, Fingerprint: parsed[0].Fingerprint, KeyID: parsed[0].KeyID}
}

// helmChartEnv is a classic Helm mirror of a repository that lists nginx 1.2.0
// and, when prov is not nil, serves that provenance file for it. keys are the
// keys registered on the mirror. `require` is on.
func helmChartEnv(t *testing.T, chart, prov []byte, keys []signingkeys.Key) *helmMirrorEnv {
	t.Helper()
	deps := newHelmMirrorDeps(t)
	requireVerification(deps.Gateway)
	deps.SigningKeys = staticKeyStore{keys: keys}
	env := newHelmMirrorEnv(t, deps, nil)
	env.repo.set(func() {
		sum := sha256.Sum256(chart)
		env.repo.index = helmIndexOf(helmIndexEntry("nginx", "1.2.0", "charts/nginx-1.2.0.tgz", hex.EncodeToString(sum[:])))
		env.repo.files["/stable/charts/nginx-1.2.0.tgz"] = chart
		if prov != nil {
			env.repo.files["/stable/charts/nginx-1.2.0.tgz.prov"] = prov
		}
	})
	return env
}

func chartDigest(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }

// A classic Helm chart is held to its signed provenance file.
func TestSignaturePolicy_RequireOnClassicHelm(t *testing.T) {
	chart := []byte("the chart archive")
	signer, stranger := mustSigner(t), mustSigner(t)

	t.Run("a chart its provenance vouches for is served and recorded as verified", func(t *testing.T) {
		env := helmChartEnv(t, chart, signedProvenance(t, signer, "nginx-1.2.0.tgz", chartDigest(chart)), []signingkeys.Key{registeredKey(t, signer)})
		if rec := env.get("up", helmChartPath("nginx", "1.2.0")); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), chart) {
			t.Fatalf("status = %d", rec.Code)
		}
		recs := storedRecords(t, env.deps.Gateway, "t1", env.storedKeys(env.reg))
		if len(recs) != 1 || recs[0].State != signature.StateVerified || recs[0].KeyID == "" {
			t.Fatalf("records = %+v, want one verified record naming the key", recs)
		}
	})

	for name, tc := range map[string]struct {
		prov []byte
		keys []signingkeys.Key
		want signature.State
	}{
		"a chart with no provenance file is unsigned, and refused": {nil, []signingkeys.Key{registeredKey(t, signer)}, signature.StateUnsigned},
		"a chart that is not what its provenance signs is refused": {
			signedProvenance(t, signer, "nginx-1.2.0.tgz", chartDigest([]byte("another chart"))), []signingkeys.Key{registeredKey(t, signer)}, signature.StateInvalid,
		},
		"a provenance signed by a key the mirror does not hold is refused": {
			signedProvenance(t, stranger, "nginx-1.2.0.tgz", chartDigest(chart)), []signingkeys.Key{registeredKey(t, signer)}, signature.StateUnverifiable,
		},
		"a mirror with no keys registered cannot check a chart, and refuses it": {
			signedProvenance(t, signer, "nginx-1.2.0.tgz", chartDigest(chart)), nil, signature.StateUnverifiable,
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := helmChartEnv(t, chart, tc.prov, tc.keys)
			rec := env.get("up", helmChartPath("nginx", "1.2.0"))
			if rec.Code != http.StatusUnavailableForLegalReasons {
				t.Fatalf("status = %d, want 451", rec.Code)
			}
			// The refused file never takes its real name, but what was found about
			// it is kept for the console.
			for _, r := range storedRecords(t, env.deps.Gateway, "t1", env.storedKeys(env.reg)) {
				if r.State != tc.want {
					t.Errorf("record state = %s, want %s", r.State, tc.want)
				}
			}
		})
	}
}

func mustSigner(t *testing.T) *openpgp.Entity {
	t.Helper()
	e, err := openpgp.NewEntity("Chart Signer", "", "signer@example.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	return e
}
