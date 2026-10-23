package cargohosted

import (
	"context"
	"crypto/sha1" //nolint:gosec // catalog checksum display parity, not a security boundary // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registry"
)

// cargoMaxMetadataBytes bounds the publish metadata JSON, which carries the
// crate's README text.
const cargoMaxMetadataBytes int64 = 8 << 20

// cargoPublishRetryAfter is the Retry-After (seconds) of a publish that found
// another publish of the same version in flight.
const cargoPublishRetryAfter = "5"

// publishBody reads the length-prefixed frames of a publish request.
type publishBody struct {
	r io.Reader
	// left is the number of body bytes not yet read, or -1 when the request
	// does not say how long its body is.
	left int64
}

// length reads one <u32 LE> prefix and checks it against limit and, when the
// body's size is known, against the bytes that remain, so a forged prefix is
// refused before anything is allocated or spooled.
func (p *publishBody) length(what string, limit int64) (int64, error) {
	var prefix [4]byte
	if _, err := io.ReadFull(p.r, prefix[:]); err != nil {
		return 0, fmt.Errorf("read %s length: %w", what, unexpectedEOF(err))
	}
	if p.left >= 0 {
		p.left -= 4
	}
	n := int64(binary.LittleEndian.Uint32(prefix[:]))
	if n > limit {
		return 0, fmt.Errorf("%w: %s length %d exceeds %d", registry.ErrTooLarge, what, n, limit)
	}
	if p.left >= 0 && n > p.left {
		return 0, fmt.Errorf("%s length %d but %d bytes remain: %w", what, n, p.left, io.ErrUnexpectedEOF)
	}
	return n, nil
}

func unexpectedEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// metadata reads the n-byte metadata frame; it grows with what arrives, so a
// forged length within the limit costs only the bytes actually sent.
func (p *publishBody) metadata(n int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(p.r, n))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != n {
		return nil, fmt.Errorf("read metadata: length %d but %d bytes arrived: %w", n, len(data), io.ErrUnexpectedEOF)
	}
	if p.left >= 0 {
		p.left -= n
	}
	return data, nil
}

// crateFile is the .crate of a publish, spooled to a temporary file while it
// was hashed.
type crateFile struct {
	file *os.File
	size int64

	sha256, sha1 string // hex digests of the crate
	sri          string // sha512 as "sha512-<base64>"
}

// close removes the temporary file.
func (f *crateFile) close() {
	if f.file != nil {
		_ = f.file.Close()
		_ = os.Remove(f.file.Name())
	}
}

// spool copies exactly n bytes of the body into a temporary file, hashing as
// it goes. The caller closes the crateFile, also after an error.
func (f *crateFile) spool(p *publishBody, n int64) error {
	tmp, err := os.CreateTemp("", "kurra-cargo-publish-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	f.file = tmp

	h256, h1, h512 := sha256.New(), sha1.New(), sha512.New() //nolint:gosec // see the sha1 import // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	sinks := []io.Writer{tmp}
	for _, h := range []hash.Hash{h256, h1, h512} {
		sinks = append(sinks, h)
	}
	copied, err := io.Copy(io.MultiWriter(sinks...), io.LimitReader(p.r, n))
	if err != nil {
		return err
	}
	if copied != n {
		return fmt.Errorf("read crate: length %d but %d bytes arrived: %w", n, copied, io.ErrUnexpectedEOF)
	}
	if p.left >= 0 {
		p.left -= n
	}
	f.size = n
	f.sha256, f.sha1 = hex.EncodeToString(h256.Sum(nil)), hex.EncodeToString(h1.Sum(nil))
	f.sri = "sha512-" + base64.StdEncoding.EncodeToString(h512.Sum(nil))
	return nil
}

// noTrailingData reports an error if anything follows the crate frame.
func (p *publishBody) noTrailingData() error {
	var one [1]byte
	for {
		n, err := p.r.Read(one[:])
		switch {
		case n > 0 || errors.Is(err, registry.ErrTooLarge):
			return errors.New("unexpected data after the crate")
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return err
		}
	}
}

// publishFailure is a rejected publish: the status and message of the
// response.
type publishFailure struct {
	status  int
	message string
}

// auditText is a metadata string as an audit line may carry it: what a refused
// publish named, cut to a length that cannot flood the log.
func auditText(v any) string {
	s, _ := v.(string)
	if len(s) > 128 {
		s = s[:128]
	}
	return s
}

// validateMetadata checks the publish metadata and returns its crate name and
// version key. raw is the metadata object; only the shapes the sparse index is
// built from are checked.
func validateMetadata(raw map[string]any) (name, version, versionKey string, f *publishFailure) {
	bad := func(format string, args ...any) (string, string, string, *publishFailure) {
		return "", "", "", &publishFailure{http.StatusBadRequest, fmt.Sprintf(format, args...)}
	}
	name, _ = raw["name"].(string)
	version, _ = raw["vers"].(string)
	if name == "" || version == "" {
		return bad("metadata missing name or vers")
	}
	if err := cargopackage.ValidateName(name); err != nil {
		return bad("invalid crate name: %v", err)
	}
	key, err := cargopackage.ParseVersion(version)
	if err != nil {
		return bad("invalid version: %v", err)
	}
	if deps, present := raw["deps"]; present && deps != nil {
		list, ok := deps.([]any)
		if !ok {
			return bad("deps must be a list")
		}
		for i, d := range list {
			dep, ok := d.(map[string]any)
			if !ok {
				return bad("dependency %d is not an object", i)
			}
			if n, _ := dep["name"].(string); n == "" {
				return bad("dependency %d has no name", i)
			}
			if req, _ := dep["version_req"].(string); req == "" {
				return bad("dependency %d has no version_req", i)
			}
			if alias, present := dep["explicit_name_in_toml"]; present && alias != nil {
				if s, ok := alias.(string); !ok || s == "" {
					return bad("dependency %d has an invalid explicit_name_in_toml", i)
				}
			}
		}
	}
	if features, present := raw["features"]; present && features != nil {
		if _, ok := features.(map[string]any); !ok {
			return bad("features must be an object")
		}
	}
	return name, version, key, nil
}

// HandlePublish serves `cargo publish` — PUT /cargo/{slug}/api/v1/crates/new,
// body: <u32 LE metadata length><metadata JSON><u32 LE .crate length><.crate
// bytes>. Both lengths are checked against their limit and the bytes the
// request says it has before anything is read, the crate is streamed to a
// temporary file while it is hashed, and cksum is always computed from those
// bytes: a client can never assert its own checksum. The crate is stored
// content-addressed under the registry's storage prefix, after a pending
// claim on the name and version is held.
//
// @Summary		cargo publish
// @Description	<u32 LE metadata length><metadata JSON><u32 LE .crate length><.crate bytes>.
// @Description	The crate name must be one crates.io accepts (ASCII letters, digits, '-' and
// @Description	'_', a letter first, at most 64 characters, not reserved) and the version a
// @Description	semantic version. '-' and '_' are the same character and case is folded when
// @Description	comparing names, so Foo_Bar and foo-bar are one crate. Publishing a version again,
// @Description	in any spelling that differs only by build metadata, answers 409. The hosted-registry
// @Description	license is required; a mirror answers 405. With strict mode on (the default) the
// @Description	crate name must be covered by one of the registry's reservations, or the publish is a
// @Description	403. The first publish of a name the tenant's hosted registries have not recorded is
// @Description	checked against the tenant's Cargo mirrors: when one serves the crate the publish is a
// @Description	409, unless a `registries:admin` user recorded an override for the name. Once the
// @Description	version is stored the name is recorded as hosted, and the tenant's mirrors stop serving
// @Description	it. A dependency on crates.io whose name the mirrors refuse for that reason is reported
// @Description	in `warnings.other`; the publish still succeeds.
// @Tags			cargo
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Success		200	{object}	object	"{warnings: {...}}"
// @Failure		400	{object}	object	"{errors: [{detail}]}: invalid payload, name or version"
// @Failure		403	{object}	object	"{errors: [{detail}]}: not licensed, missing the cargo:publish permission, or strict mode is on and no reservation covers the name"
// @Failure		404	{object}	object	"{errors: [{detail}]}: unknown registry"
// @Failure		405	{object}	object	"{errors: [{detail}]}: the registry is a mirror"
// @Failure		409	{object}	object	"{errors: [{detail}]}: version already published, or removed earlier, or being published, or the name is already served by a mirror of the tenant and has no override"
// @Failure		413	{object}	object	"{errors: [{detail}]}: crate or metadata too large"
// @Router			/cargo/{slug}/api/v1/crates/new [put]
func (e *Handler) HandlePublish(c *gin.Context) {
	w := e.newWrite(c, opPublish, "", "")
	reg, principal := w.reg, w.principal
	if !w.requirePermission(rbac.PermissionCargoPublish) || !e.requireHostedLicensed(c, w) {
		return
	}

	maxCrate := e.maxCrateBytes()
	tooLarge := func() {
		w.fail(http.StatusRequestEntityTooLarge, hosted.OutcomeRefused, fmt.Sprintf("max upload size is: %d", maxCrate))
	}
	// Two u32 length prefixes frame the metadata and the .crate.
	bodyLimit := 8 + cargoMaxMetadataBytes + maxCrate
	if c.Request.ContentLength > bodyLimit {
		tooLarge()
		return
	}
	body := &publishBody{r: registry.NewBoundedReader(c.Request.Body, bodyLimit), left: c.Request.ContentLength}
	invalid := func(err error) {
		if errors.Is(err, registry.ErrTooLarge) {
			tooLarge()
			return
		}
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, fmt.Sprintf("invalid publish payload: %v", err))
	}

	metaLen, err := body.length("metadata", cargoMaxMetadataBytes)
	if err != nil {
		invalid(err)
		return
	}
	metaJSON, err := body.metadata(metaLen)
	if err != nil {
		invalid(err)
		return
	}
	crateLen, err := body.length("crate", maxCrate)
	if err != nil {
		invalid(err)
		return
	}

	var raw map[string]any
	if err := json.Unmarshal(metaJSON, &raw); err != nil {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, fmt.Sprintf("invalid metadata JSON: %v", err))
		return
	}
	name, version, versionKey, fail := validateMetadata(raw)
	w.name, w.version = auditText(raw["name"]), auditText(raw["vers"])
	if fail != nil {
		w.fail(fail.status, hosted.OutcomeRefused, fail.message)
		return
	}
	if crateLen == 0 {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "the crate file is empty")
		return
	}
	delete(raw, "cksum") // not part of the publish payload; never trusted either way

	var crate crateFile
	defer crate.close()
	if err := crate.spool(body, crateLen); err != nil {
		invalid(err)
		return
	}
	if err := body.noTrailingData(); err != nil {
		invalid(err)
		return
	}

	// Checked once the whole body has been read, so cargo is still
	// listening when the refusal arrives.
	if !w.checkReserved(name) || !w.checkGuardrail(name) || !w.checkGovernance(name, version, crate.size, crate.sha256) {
		return
	}

	v := cargopackage.Version{
		Version:       version,
		VersionKey:    versionKey,
		Metadata:      raw,
		ContentDigest: crate.sha256,
		SizeBytes:     crate.size,
		PublishedBy:   principal.UserID,
	}
	art := registry.Artifact{
		Ecosystem:  cargoPublishedEcosystem,
		Name:       name,
		Version:    version,
		Path:       name + "-" + version + ".crate",
		StorageKey: cargopackage.BlobKey(reg.ID, crate.sha256),
	}
	// The pending version row is the claim: the .crate is written only once it
	// is held, so a duplicate is refused before touching storage. The write
	// holds no transaction or lock. PutBlob leaves an existing object at the
	// content-addressed key alone and never deletes it on failure, because
	// another version with the same bytes may rely on it.
	storeCrate := func(ctx context.Context) error {
		if _, err := crate.file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		info := cache.BlobInfo{Size: crate.size, SHA256: crate.sha256, SHA1: crate.sha1, SRI: crate.sri}
		return e.Gateway.PutBlob(ctx, principal, art, crate.file, info)
	}
	_, _, err = e.Store.PublishVersion(c.Request.Context(), reg.TenantID, reg.ID, name, v, storeCrate)
	switch {
	case err == nil:
	case errors.Is(err, cargopackage.ErrVersionExists):
		// A re-run of a publish heals a name whose recording failed.
		w.recordEverHosted(name)
		w.fail(http.StatusConflict, hosted.OutcomeConflict, fmt.Sprintf("crate version `%s` is already uploaded", version))
		return
	case errors.Is(err, cargopackage.ErrVersionPending):
		c.Header("Retry-After", cargoPublishRetryAfter)
		w.fail(http.StatusConflict, hosted.OutcomeConflict, fmt.Sprintf("another publish of crate version `%s` is in progress; retry shortly", version))
		return
	case errors.Is(err, cargopackage.ErrVersionRemoved):
		w.fail(http.StatusConflict, hosted.OutcomeConflict, fmt.Sprintf("crate version `%s` was removed and cannot be published again; publish a new version", version))
		return
	case errors.Is(err, cargopackage.ErrClaimLost):
		c.Header("Retry-After", cargoPublishRetryAfter)
		w.fail(http.StatusConflict, hosted.OutcomeConflict, "the publish took too long and was abandoned; nothing was published, run it again")
		return
	case api.IsBucketNotConfigured(err):
		w.fail(api.BucketNotConfiguredStatus, hosted.OutcomeFailed, api.BucketNotConfiguredMessage)
		return
	default:
		slog.WarnContext(c.Request.Context(), "cargo publish failed", "name", name, "version", version, "err", err)
		w.fail(http.StatusBadGateway, hosted.OutcomeFailed, "publish failed")
		return
	}

	w.recordEverHosted(name)
	e.report(c.Request.Context(), reg, principal, hosted.Event{
		Kind: hosted.EventPublish, Name: name, Version: version, Outcome: hosted.OutcomeSuccess, Bytes: crate.size,
	})
	c.JSON(http.StatusOK, gin.H{"warnings": gin.H{
		"invalid_categories": []string{}, "invalid_badges": []string{},
		"other": e.shadowedDependencyWarnings(c.Request.Context(), reg, raw),
	}})
}
