// attestation.go verifies a Terraform provider archive against the
// provider registry protocol's own SHA256SUMS + detached GPG signature —
// the same check `terraform init`/`tofu init` already do against the
// real origin registry. This is a second, independent check: it doesn't
// replace the CLI's own verification, it lets kurra itself record "yes,
// we verified this too," for the case where that check is disabled or
// bypassed, or a downstream consumer trusts kurra's record instead of
// re-verifying.
//
// Trust model: the download-metadata response's signing_keys.gpg_public_keys
// is per-response, not one fixed constant — a third-party (non-hashicorp
// namespace) provider ships its own key there. namespace "hashicorp" is
// pinned to HashiCorp's well-known published key (hashicorpPublicKey,
// fetched from https://www.hashicorp.com/.well-known/pgp-key.txt) instead
// of trusting whatever key that namespace's own response claims; every
// other namespace trusts the key(s) embedded in its own response —
// trust-on-first-use, the same trust upstream already gets today.
package terraform

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"

	"github.com/kurra-dev/kurra/internal/registry"
)

//go:embed hashicorp_pubkey.asc
var hashicorpPublicKeyASCII []byte

var (
	hashicorpKeyringOnce sync.Once
	hashicorpKeyring     openpgp.EntityList
	hashicorpKeyringErr  error
)

func loadHashicorpKeyring() (openpgp.EntityList, error) {
	hashicorpKeyringOnce.Do(func() {
		hashicorpKeyring, hashicorpKeyringErr = openpgp.ReadArmoredKeyRing(bytes.NewReader(hashicorpPublicKeyASCII))
	})
	return hashicorpKeyring, hashicorpKeyringErr
}

// AttestationRecorder persists a successful provider-archive signature
// verification. Optional — a nil Adapter.Attestations still verifies and
// still blocks a failed check (see Fetch), it just doesn't leave a
// record of a passing one for internal/api/artifacts.go's Attestations
// field to read back.
type AttestationRecorder interface {
	RecordVerification(ctx context.Context, tenantID, namespace, typ, version, platform string, key SigningKeyInfo, verifiedAt time.Time) error
}

// SigningKeyInfo is the public identity of the PGP key that verified a
// SHASUMS file — extracted from the verified openpgp.Entity itself
// (extractSigningKeyInfo), never from anything upstream merely claims,
// so a consumer can see who they're trusting, not just a bare
// fingerprint. Name/Email/ExpiresAt come from the key's primary user ID
// and its self-signature — a key with no user ID packet, or no
// expiration set, leaves those fields their zero value.
type SigningKeyInfo struct {
	KeyID       string // long-form hex key ID, e.g. "6C7EE1B8621CC013" (packet.PublicKey.KeyIdString())
	Fingerprint string
	Name        string
	Email       string
	CreatedAt   time.Time
	ExpiresAt   *time.Time // nil if the key's self-signature sets no expiration
}

// AttestationResult is one previously recorded, successful verification —
// AttestationReader's return shape.
type AttestationResult struct {
	Key        SigningKeyInfo
	VerifiedAt time.Time
}

// AttestationReader looks up a previously recorded verification — the
// read half of AttestationRecorder, kept as its own interface since only
// internal/api/artifacts.go needs it, not Adapter.Fetch.
// internal/registry/terraform/postgres.Store implements both.
type AttestationReader interface {
	GetVerification(ctx context.Context, tenantID, namespace, typ, version, platform string) (AttestationResult, bool, error)
}

// providerDownloadMeta decodes only the fields verification needs off the
// provider registry protocol's download-metadata document — the same
// document internal/api/terraform.go's terraformProviderDownloadMetaHandler
// already fetches once per request, at the HTTP layer; this package fetches
// it again itself (see Adapter.Fetch's doc) since Fetch has no way to
// receive the first fetch's parsed result.
type providerDownloadMeta struct {
	Filename            string `json:"filename"`
	ShasumsURL          string `json:"shasums_url"`
	ShasumsSignatureURL string `json:"shasums_signature_url"`
	SigningKeys         struct {
		GPGPublicKeys []struct {
			KeyID      string `json:"key_id"`
			ASCIIArmor string `json:"ascii_armor"`
		} `json:"gpg_public_keys"`
	} `json:"signing_keys"`
}

// verifiedShasums is one version's parsed, signature-verified SHA256SUMS
// content, cached across every platform archive of that version — see
// shasumsCache's doc.
type verifiedShasums struct {
	sums map[string]string // filename -> lowercase hex sha256
	key  SigningKeyInfo
}

// A version's SHASUMS file and signature cover every platform archive it
// publishes, but Fetch is called once per platform independently, so the
// verified SHASUMS of a version is kept for a while instead of being fetched
// and verified again for each platform. The entries are per registry: two
// registries that serve the same address (a mirror of the HashiCorp registry
// and one of the OpenTofu registry, which rebuilds providers with its own
// SHA256SUMS) never share one. The cache is bounded and entries expire.
const (
	shasumsCacheMaxEntries = 1024
	shasumsCacheTTL        = time.Hour
)

type shasumsEntry struct {
	value   verifiedShasums
	expires time.Time
}

var shasumsCache = struct {
	sync.Mutex
	entries map[string]shasumsEntry
}{entries: map[string]shasumsEntry{}}

func shasumsCacheKey(registryID, namespace, typ, version string) string {
	return registryID + "|" + namespace + "/" + typ + "/" + version
}

func loadShasums(key string) (verifiedShasums, bool) {
	shasumsCache.Lock()
	defer shasumsCache.Unlock()
	e, ok := shasumsCache.entries[key]
	if !ok || time.Now().After(e.expires) {
		delete(shasumsCache.entries, key)
		return verifiedShasums{}, false
	}
	return e.value, true
}

func storeShasums(key string, v verifiedShasums) {
	shasumsCache.Lock()
	defer shasumsCache.Unlock()
	now := time.Now()
	if len(shasumsCache.entries) >= shasumsCacheMaxEntries {
		for k, e := range shasumsCache.entries {
			if now.After(e.expires) {
				delete(shasumsCache.entries, k)
			}
		}
		for k := range shasumsCache.entries {
			if len(shasumsCache.entries) < shasumsCacheMaxEntries {
				break
			}
			delete(shasumsCache.entries, k)
		}
	}
	shasumsCache.entries[key] = shasumsEntry{value: v, expires: now.Add(shasumsCacheTTL)}
}

// ParseProviderName reports whether name (a Fetch art.Name, or a
// catalog.Record's Name for a cached provider archive) is a provider
// archive's "providers/{namespace}/{type}" shape — see
// terraformMirrorArchiveHandler's construction of it — as opposed to a
// module archive's "modules/..." shape, which has no SHASUMS/signature
// scheme to verify. Exported so internal/api/artifacts.go can look up a
// recorded verification with the same identity Fetch verified it under.
func ParseProviderName(name string) (namespace, typ string, ok bool) {
	parts := strings.Split(name, "/")
	if len(parts) != 3 || parts[0] != "providers" {
		return "", "", false
	}
	return parts[1], parts[2], true
}

// Why a provider archive could not be verified, for VerifyContent to tell a file
// the registry's signature does not vouch for from a check that could not run.
var (
	errBadSignature  = errors.New("the SHA256SUMS signature does not verify")
	errNoSigningKeys = errors.New("no usable signing keys")
	errNotListed     = errors.New("the archive is not listed in the verified SHA256SUMS")
)

// verifyProviderArchive fetches (or reuses a cached) verified SHASUMS for
// namespace/typ/version, and returns the expected filename and sha256 for
// the requested platform plus the identity of the key that verified the
// SHASUMS file. It never returns the archive's bytes itself — that's
// still Fetch's own upstream request, checked against the sha256
// returned here.
func (a *Adapter) verifyProviderArchive(ctx context.Context, namespace, typ, version, platform string, cred *registry.Credential) (filename, expectedSHA256 string, key SigningKeyInfo, err error) {
	os_, arch, ok := strings.Cut(platform, "_")
	if !ok {
		return "", "", SigningKeyInfo{}, fmt.Errorf("terraform: malformed platform %q", platform)
	}
	if a.ProvidersURL == "" {
		return "", "", SigningKeyInfo{}, ErrNoService
	}

	metaURL := fmt.Sprintf("%s/%s/%s/%s/download/%s/%s", a.ProvidersURL, namespace, typ, version, os_, arch)
	meta, err := a.fetchProviderDownloadMeta(ctx, metaURL, cred)
	if err != nil {
		return "", "", SigningKeyInfo{}, fmt.Errorf("terraform: fetch download metadata: %w", err)
	}

	// For the pinned-key namespace the canonical archive name is guaranteed by
	// the public protocol, so require it: the SHASUMS entry and the fetched zip
	// are both selected by this filename, and a SHASUMS replayed from another
	// version lists a different filename, so an unchecked name lets a request
	// for one version resolve to another. A third-party namespace's key is
	// trust-on-first-use from the upstream, which controls the filename too, so
	// the check adds nothing there and could refuse a legitimate non-canonical
	// name.
	if namespace == "hashicorp" {
		want := fmt.Sprintf("terraform-provider-%s_%s_%s_%s.zip", typ, version, os_, arch)
		if meta.Filename != want {
			return "", "", SigningKeyInfo{}, fmt.Errorf("terraform: download names %q, not %q: %w", meta.Filename, want, errNotListed)
		}
	}

	cacheKey := shasumsCacheKey(a.RegistryID, namespace, typ, version)
	entry, ok := loadShasums(cacheKey)
	if !ok {
		entry, err = a.fetchAndVerifyShasums(ctx, namespace, meta, cred)
		if err != nil {
			return "", "", SigningKeyInfo{}, err
		}
		storeShasums(cacheKey, entry)
	}

	sha256Hex, ok := entry.sums[meta.Filename]
	if !ok {
		return "", "", SigningKeyInfo{}, fmt.Errorf("terraform: %s for %s/%s %s: %w", meta.Filename, namespace, typ, version, errNotListed)
	}
	return meta.Filename, sha256Hex, entry.key, nil
}

func (a *Adapter) fetchProviderDownloadMeta(ctx context.Context, metaURL string, cred *registry.Credential) (providerDownloadMeta, error) {
	var meta providerDownloadMeta
	body, err := a.get(ctx, metaURL, cred)
	if err != nil {
		return meta, err
	}
	if err := json.Unmarshal(body, &meta); err != nil {
		return meta, fmt.Errorf("decode: %w", err)
	}
	if meta.Filename == "" || meta.ShasumsURL == "" || meta.ShasumsSignatureURL == "" {
		return meta, errors.New("download metadata missing filename/shasums_url/shasums_signature_url")
	}
	// The registry may name them relative to the document, as it may name the
	// download itself.
	base, err := url.Parse(metaURL)
	if err != nil {
		return meta, fmt.Errorf("metadata url: %w", err)
	}
	for _, field := range []*string{&meta.ShasumsURL, &meta.ShasumsSignatureURL} {
		ref, err := base.Parse(*field)
		if err != nil {
			return meta, fmt.Errorf("download metadata url %q: %w", *field, err)
		}
		*field = ref.String()
	}
	return meta, nil
}

// fetchAndVerifyShasums fetches meta's SHASUMS file and detached
// signature, verifies the signature against the trust-model key(s) (see
// package doc), and parses the verified content into a filename->sha256
// map.
func (a *Adapter) fetchAndVerifyShasums(ctx context.Context, namespace string, meta providerDownloadMeta, cred *registry.Credential) (verifiedShasums, error) {
	var out verifiedShasums

	sums, err := a.get(ctx, meta.ShasumsURL, cred)
	if err != nil {
		return out, fmt.Errorf("terraform: fetch shasums: %w", err)
	}
	sig, err := a.get(ctx, meta.ShasumsSignatureURL, cred)
	if err != nil {
		return out, fmt.Errorf("terraform: fetch shasums signature: %w", err)
	}

	keyring, err := a.trustedKeyring(namespace, meta)
	if err != nil {
		return out, err
	}

	signer, err := checkDetachedSignature(keyring, sums, sig)
	if err != nil {
		return out, fmt.Errorf("terraform: signature verification failed for %s: %w (%w)", meta.ShasumsURL, errBadSignature, err)
	}

	out.sums = parseShasums(sums)
	out.key = extractSigningKeyInfo(signer)
	return out, nil
}

// extractSigningKeyInfo reads the public identity fields off signer — the
// openpgp.Entity checkDetachedSignature already proved signed the SHASUMS
// file — for display alongside the verification result. Name/Email come
// from the entity's best user ID (PrimaryIdentity, the same one gpg
// would show); ExpiresAt is nil unless that identity's self-signature
// sets a key lifetime.
func extractSigningKeyInfo(signer *openpgp.Entity) SigningKeyInfo {
	info := SigningKeyInfo{
		KeyID:       signer.PrimaryKey.KeyIdString(),
		Fingerprint: strings.ToUpper(hex.EncodeToString(signer.PrimaryKey.Fingerprint)),
		CreatedAt:   signer.PrimaryKey.CreationTime,
	}
	ident := signer.PrimaryIdentity()
	if ident == nil {
		return info
	}
	if ident.UserId != nil {
		info.Name = ident.UserId.Name
		info.Email = ident.UserId.Email
	}
	if sig := ident.SelfSignature; sig != nil && sig.KeyLifetimeSecs != nil && *sig.KeyLifetimeSecs > 0 {
		expiresAt := info.CreatedAt.Add(time.Duration(*sig.KeyLifetimeSecs) * time.Second)
		info.ExpiresAt = &expiresAt
	}
	return info
}

// trustedKeyring returns the key(s) a SHASUMS signature must verify
// against for namespace — HashiCorp's pinned key for the "hashicorp"
// namespace, or whatever key(s) meta's own response embeds for any other
// namespace. See package doc.
func (a *Adapter) trustedKeyring(namespace string, meta providerDownloadMeta) (openpgp.EntityList, error) {
	if namespace == "hashicorp" {
		keyring, err := loadHashicorpKeyring()
		if err != nil {
			return nil, fmt.Errorf("terraform: load pinned HashiCorp key: %w", err)
		}
		return keyring, nil
	}

	var keyring openpgp.EntityList
	for _, k := range meta.SigningKeys.GPGPublicKeys {
		entities, err := openpgp.ReadArmoredKeyRing(strings.NewReader(k.ASCIIArmor))
		if err != nil {
			continue // skip a key this package can't parse rather than fail verification entirely
		}
		keyring = append(keyring, entities...)
	}
	if len(keyring) == 0 {
		return nil, fmt.Errorf("terraform: %w for namespace %q", errNoSigningKeys, namespace)
	}
	return keyring, nil
}

// checkDetachedSignature verifies sig against signed, trying both the
// binary and ASCII-armored detached-signature formats — the registry
// protocol doesn't guarantee which one shasums_signature_url serves.
func checkDetachedSignature(keyring openpgp.EntityList, signed, sig []byte) (*openpgp.Entity, error) {
	if bytes.Contains(sig[:min(len(sig), 64)], []byte("-----BEGIN PGP SIGNATURE-----")) {
		return openpgp.CheckArmoredDetachedSignature(keyring, bytes.NewReader(signed), bytes.NewReader(sig), nil)
	}
	return openpgp.CheckDetachedSignature(keyring, bytes.NewReader(signed), bytes.NewReader(sig), nil)
}

// parseShasums parses a SHA256SUMS file's "<hex>  <filename>" lines into
// a filename->lowercase-hex-sha256 map. Malformed lines are skipped
// rather than failing the whole file — matches the "best-effort, never
// crash on a schema surprise" posture the rest of this package's JSON
// decoding already has.
func parseShasums(body []byte) map[string]string {
	sums := make(map[string]string)
	for line := range strings.SplitSeq(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		sums[fields[1]] = strings.ToLower(fields[0])
	}
	return sums
}

// get is a bounded GET of one small file (download-metadata, SHASUMS, its
// signature). cred is attached only when the URL is on the registry's origin.
func (a *Adapter) get(ctx context.Context, url string, cred *registry.Credential) ([]byte, error) {
	resp, err := a.do(ctx, url, cred)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: status %d", url, resp.StatusCode)
	}
	return registry.ReadAllBounded(resp.Body, resp.ContentLength, a.fetchLimit())
}

// fetchVerifiedProviderArchive is Fetch's provider-archive path: verify
// against the registry protocol's SHASUMS+signature before returning
// anything, then stream the already-verified bytes back from a temp
// file (buffered here, rather than the plain pass-through every other
// Fetch does, specifically so a failed check never reaches storage or
// the client — see this package's doc and cache.Gateway.populate, which
// treats any Fetch error as fatal before writing anything).
func (a *Adapter) fetchVerifiedProviderArchive(ctx context.Context, art registry.Artifact, namespace, typ string, cred *registry.Credential) (io.ReadCloser, error) {
	filename, expectedSHA256, key, err := a.verifyProviderArchive(ctx, namespace, typ, art.Version, art.Platform, cred)
	if err != nil {
		return nil, err
	}

	resp, err := a.do(ctx, art.Path, cred)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, registry.NewErrUpstreamStatus(art, resp)
	}

	tmp, err := os.CreateTemp("", "kurra-tf-provider-*.zip")
	if err != nil {
		return nil, fmt.Errorf("terraform: buffer archive for verification: %w", err)
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), resp.Body); err != nil {
		cleanup()
		return nil, fmt.Errorf("terraform: read archive for verification: %w", err)
	}
	gotSHA256 := hex.EncodeToString(h.Sum(nil))
	if gotSHA256 != expectedSHA256 {
		cleanup()
		return nil, fmt.Errorf("terraform: %s sha256 mismatch: got %s, verified SHASUMS says %s", filename, gotSHA256, expectedSHA256)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, fmt.Errorf("terraform: rewind verified archive: %w", err)
	}

	if a.Attestations != nil {
		tenantID, _ := registry.TenantIDFromContext(ctx)
		if err := a.Attestations.RecordVerification(ctx, tenantID, namespace, typ, art.Version, art.Platform, key, time.Now()); err != nil {
			recordBestEffortAttestationError(ctx, err)
		}
	}

	return tempFileReadCloser{File: tmp}, nil
}

// tempFileReadCloser deletes its backing file on Close, so a verified
// archive's buffer never outlives the request that fetched it.
type tempFileReadCloser struct{ *os.File }

func (t tempFileReadCloser) Close() error {
	name := t.Name()
	closeErr := t.File.Close()
	_ = os.Remove(name)
	return closeErr
}

// recordBestEffortAttestationError logs a failed AttestationRecorder
// write — never fails the request over it, same posture
// internal/api/oci_image_history.go's bookkeeping already has: the
// archive itself already verified successfully by the time this runs,
// only the record of that verification is at risk.
func recordBestEffortAttestationError(ctx context.Context, err error) {
	slog.WarnContext(ctx, "record terraform provider attestation failed", "err", err)
}
