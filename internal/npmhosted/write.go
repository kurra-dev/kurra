package npmhosted

import (
	"context"
	"crypto/sha1" //nolint:gosec // npm's own legacy dist.shasum convention, not used for anything security-sensitive
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// HandlePublish serves the PUT writes of a hosted registry: `npm publish`,
// `npm deprecate`, `npm dist-tag add`, the PUT of `npm unpublish
// <pkg>@<version>`, and the PUTs of `npm owner` and `npm star`, which are
// refused. See classifyPut for how they are told apart.
//
// @Summary		npm publish / deprecate / dist-tag add / unpublish version
// @Description	PUT /{pkg}: npm publish (a payload with a tarball attachment) or npm
// @Description	deprecate (a packument with no attachment whose versions carry the
// @Description	"deprecated" field; "_rev" is required and must be current).
// @Description	PUT /{pkg}/-rev/{rev}: npm unpublish of one version (the packument minus
// @Description	exactly that version, at the current revision; needs the npm:delete
// @Description	permission). The same shape carrying only maintainers (npm owner) or
// @Description	users (npm star) answers 501 and changes nothing.
// @Description	PUT /-/package/{pkg}/dist-tags/{tag}: npm dist-tag add, body is the target
// @Description	version as a bare JSON string.
// @Tags			npm
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			pkg	path	string	true	"Package name (percent-encoded if scoped), name/-rev/rev, or -/package/name/dist-tags/tag"
// @Success		200	{object}	object	"{ok, id, rev}"
// @Success		201	{object}	object	"{ok, id, rev} for a publish"
// @Failure		403	{object}	object	"missing npm:publish (or npm:delete) permission, the license does not include hosted registries, or strict mode is on and no reservation of the registry covers the name (JSON error)"
// @Failure		409	{object}	object	"version already published, stale _rev, an unpublish that would remove more than one version, or the name is already served by a mirror of the tenant and has no shadow_public_override (JSON error naming the mirror)"
// @Failure		405	{object}	object	"the registry is a mirror"
// @Failure		501	{object}	object	"npm owner or npm star: not supported, nothing changed"
// @Router			/npm/{slug}/{pkg} [put]
func (e *Handler) HandlePublish(c *gin.Context) { e.handleWrite(c) }

// HandleDelete serves the DELETE writes: `npm unpublish` of a whole package
// (DELETE {pkg}/-rev/{rev}), the acknowledgement of a removed version's
// tarball that `npm unpublish <pkg>@<version>` sends afterwards, and `npm
// dist-tag rm`.
//
// @Summary		npm unpublish package / dist-tag rm
// @Description	DELETE /{pkg}/-rev/{rev}: unpublish the whole package at the current
// @Description	revision (needs the npm:delete permission; 409 on a stale revision).
// @Description	Unpublishing is a soft removal: nothing is served at once, tarballs are
// @Description	kept until purged, and the same versions can never be published again.
// @Description	DELETE .../-/{file}/-rev/{rev}: acknowledge a removed version's tarball (needs
// @Description	npm:delete; removes nothing). DELETE /-/package/{pkg}/dist-tags/{tag}:
// @Description	npm dist-tag rm.
// @Tags			npm
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			pkg	path	string	true	"name/-rev/rev, name/-/file/-rev/rev, or -/package/name/dist-tags/tag"
// @Success		200	{object}	object	"{ok}"
// @Failure		403	{object}	object	"missing permission (JSON error naming it), or (dist-tag rm) the license does not include hosted registries"
// @Failure		404	{object}	object	"not found"
// @Failure		409	{object}	object	"stale revision"
// @Failure		405	{object}	object	"the registry is a mirror"
// @Router			/npm/{slug}/{pkg} [delete]
func (e *Handler) HandleDelete(c *gin.Context) { e.handleWrite(c) }

// HandlePost answers the POST routes of `npm access` and `npm stage` with
// 501 and changes nothing.
func (e *Handler) HandlePost(c *gin.Context) { e.handleWrite(c) }

// HandleUserLookup answers GET /-/user/org.couchdb.user:{name}, the first
// request of `npm owner add/rm`, with the owner message. It is a 400 and not
// a 501 because npm retries a 5xx answer to a request like this for over a
// minute before it prints the message. Nothing is read or written; it is
// audited as a refused attempt.
func (e *Handler) HandleUserLookup(c *gin.Context) {
	w := &writeCall{h: e, c: c, reg: api.RegistryFrom(c), principal: api.PrincipalFrom(c), op: opOwner}
	w.fail(http.StatusBadRequest, hosted.OutcomeUnsupported, opOwner.unsupportedMessage())
}

// writeCall is one write request being handled: what it addresses, who sent
// it and what to audit.
type writeCall struct {
	h         *Handler
	c         *gin.Context
	reg       registries.Registry
	principal auth.Principal
	op        writeOp
	name      string
	version   string
}

func (w *writeCall) actor() string { return principalActor(w.principal) }

// principalActor is the audit actor of an authenticated principal.
func principalActor(p auth.Principal) string {
	return p.Actor()
}

// report records ev through the governance seam; an audit failure is logged,
// it cannot undo the write that already happened.
func (w *writeCall) report(ev hosted.Event) {
	if ev.Name == "" {
		ev.Name = w.name
	}
	w.h.reportEvent(w.c.Request.Context(), w.reg, w.principal, ev, string(w.op))
}

// reportEvent is report for any caller of the handler's writes.
func (e *Handler) reportEvent(ctx context.Context, reg registries.Registry, p auth.Principal, ev hosted.Event, operation string) {
	if e.Governance == nil {
		return
	}
	ev.Registry = reg
	ev.Actor = principalActor(p)
	ev.OrganizationID = p.OrganizationID
	if err := e.Governance.Report(context.WithoutCancel(ctx), ev); err != nil {
		slog.WarnContext(ctx, "npm hosted audit record failed", "operation", operation, "name", ev.Name, "err", err)
	}
}

// fail answers with the {"error": ...} body the npm client prints and audits
// the attempt as not having changed anything.
func (w *writeCall) fail(status int, outcome, message string) {
	w.failWith(status, outcome, gin.H{"error": message})
}

func (w *writeCall) failWith(status int, outcome string, body gin.H) {
	w.c.JSON(status, body)
	w.report(hosted.Event{
		Kind:    hosted.EventRefused,
		Version: w.version,
		Outcome: outcome,
		Detail:  "operation=" + strconv.Quote(string(w.op)) + " status=" + strconv.Itoa(status) + " reason=" + strconv.Quote(fmt.Sprint(body["error"])),
	})
}

// internalError logs err and answers 502 (what the handlers always answered
// for a failed store call).
func (w *writeCall) internalError(what string, err error) {
	slog.WarnContext(w.c.Request.Context(), "npm hosted write failed", "operation", string(w.op), "name", w.name, "err", err)
	w.fail(http.StatusBadGateway, hosted.OutcomeFailed, what+" failed")
}

// require answers 403 naming perm unless the principal holds it.
func (w *writeCall) require(perm rbac.Permission) bool {
	if api.HasPermission(w.principal, perm) {
		return true
	}
	w.failWith(http.StatusForbidden, hosted.OutcomeRefused, gin.H{
		"error": fmt.Sprintf("this action needs the %s permission; nothing was changed", perm),
		"code":  api.CodeForbidden,
	})
	return false
}

// requireLicensed answers 403 (code quota_exceeded) when the organization's
// license does not include hosted registries.
func (w *writeCall) requireLicensed() bool {
	ok, err := w.h.licensed(w.c)
	if err != nil {
		w.fail(http.StatusInternalServerError, hosted.OutcomeFailed, "entitlement lookup failed")
		return false
	}
	if !ok {
		w.failWith(http.StatusForbidden, hosted.OutcomeRefused, gin.H{
			"error": "the license does not include hosted registries; existing packages stay readable and can be unpublished",
			"code":  api.CodeQuotaExceeded,
		})
		return false
	}
	return true
}

// handleWrite is the one entry point of every write to a hosted registry.
// It parses the path, reads and classifies the body, checks the permission
// of the operation it turned out to be, and only then acts.
func (e *Handler) handleWrite(c *gin.Context) {
	w := &writeCall{h: e, c: c, reg: api.RegistryFrom(c), principal: api.PrincipalFrom(c)}
	method := c.Request.Method

	rest := strings.TrimPrefix(c.Request.URL.EscapedPath(), "/npm/"+c.Param("slug")+"/")
	route, err := parseWritePath(method, rest)
	if errors.Is(err, errInvalidName) {
		w.op = "unrecognised"
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, err.Error())
		return
	}
	if err != nil {
		w.op = "unrecognised"
		w.fail(http.StatusNotFound, hosted.OutcomeRefused, "not a write route of this registry")
		return
	}
	w.name = route.name

	// npm access and npm stage are not supported whatever the method.
	switch route.kind {
	case routeAccess:
		w.op = opAccess
		w.refuseUnsupported()
		return
	case routeStage:
		w.op = opStage
		w.refuseUnsupported()
		return
	}

	switch method {
	case http.MethodDelete:
		switch route.kind {
		case routeRev:
			w.op = opUnpublishPackage
		case routeTarballRev:
			w.op = opUnpublishTarball
		case routeDistTag:
			w.op = opDistTagRemove
		default:
			w.op = "unrecognised"
			w.fail(http.StatusNotFound, hosted.OutcomeRefused, "not a write route of this registry")
			return
		}
		if !w.require(w.op.permission()) {
			return
		}
		switch w.op {
		case opUnpublishPackage:
			w.unpublishPackage(route)
		case opUnpublishTarball:
			w.unpublishTarball()
		default:
			w.removeDistTag(route)
		}
		return

	case http.MethodPut:
		switch route.kind {
		case routeDistTag:
			w.op = opDistTagAdd
			if !w.require(w.op.permission()) {
				return
			}
			w.addDistTag(route)
			return
		case routePackage, routeRev:
		default:
			w.op = "unrecognised"
			w.fail(http.StatusNotFound, hosted.OutcomeRefused, "not a write route of this registry")
			return
		}
	default:
		w.op = "unrecognised"
		w.fail(http.StatusMethodNotAllowed, hosted.OutcomeRefused, "method not allowed")
		return
	}

	// A PUT to a package: what it is depends on the body. Before reading a
	// body that can be large, require at least one permission that could
	// make it acceptable; the precise one is checked after classification.
	limit := e.maxBodyBytes()
	if route.kind == routeRev {
		limit = npmMetadataAllowance
		w.op = "unpublish or owner"
		if !api.HasPermission(w.principal, rbac.PermissionNPMDelete) && !api.HasPermission(w.principal, rbac.PermissionNPMPublish) {
			w.failWith(http.StatusForbidden, hosted.OutcomeRefused, gin.H{
				"error": fmt.Sprintf("this action needs the %s or %s permission; nothing was changed", rbac.PermissionNPMDelete, rbac.PermissionNPMPublish),
				"code":  api.CodeForbidden,
			})
			return
		}
	} else {
		w.op = "publish"
		if !w.require(rbac.PermissionNPMPublish) {
			return
		}
	}
	body, ok := readBoundedBody(c, limit)
	if !ok {
		return
	}
	var doc putDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "invalid request body: "+err.Error())
		return
	}
	if doc.Name != "" && doc.Name != route.name {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, fmt.Sprintf("payload name %q does not match package %q", doc.Name, route.name))
		return
	}
	op, err := classifyPut(route, doc)
	if err != nil {
		w.op = "unrecognised"
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, err.Error())
		return
	}
	w.op = op
	if !w.require(op.permission()) {
		return
	}
	if op.unsupportedMessage() != "" {
		w.refuseUnsupported()
		return
	}

	switch op {
	case opPublish:
		w.publish(doc)
	case opDeprecate:
		w.deprecate(doc)
	case opUnpublishVersion:
		w.unpublishVersion(route, doc)
	}
}

// refuseUnsupported answers 501 for a command hosted registries do not
// implement, after checking the caller may write at all.
func (w *writeCall) refuseUnsupported() {
	if !w.require(w.op.permission()) {
		return
	}
	w.fail(http.StatusNotImplemented, hosted.OutcomeUnsupported, w.op.unsupportedMessage())
}

// parseRev reads the revision number out of a "_rev" string, answering 400
// when it is not one.
func (w *writeCall) parseRev(raw string) (int64, bool) {
	rev, ok := npmpackage.ParseRev(raw)
	if !ok {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, fmt.Sprintf("malformed _rev %q", raw))
	}
	return rev, ok
}

// conflict answers 409 for a write whose revision is no longer current.
func (w *writeCall) conflict() {
	w.fail(http.StatusConflict, hosted.OutcomeConflict, "the package changed since it was read (stale _rev); run the command again; nothing was changed")
}

// ok answers 200 with the package's new revision.
func (w *writeCall) ok(pkg npmpackage.Package) {
	w.c.JSON(http.StatusOK, gin.H{"ok": true, "id": w.name, "rev": npmpackage.RevString(pkg)})
}

// publish handles `npm publish`: a payload carrying exactly one new version
// and its tarball attachment.
func (w *writeCall) publish(payload putDocument) {
	e, c, reg, name := w.h, w.c, w.reg, w.name
	ctx := c.Request.Context()
	if !w.requireLicensed() {
		return
	}
	if !w.checkReserved() {
		return
	}
	policy := registries.AttestationPolicy(reg.Settings)
	if policy == registries.AttestationsRequireValid && e.Provenance == nil {
		w.fail(http.StatusForbidden, hosted.OutcomeRefused, requireVerifierMessage)
		return
	}

	if len(payload.Versions) != 1 {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, fmt.Sprintf("expected exactly one version in a publish payload, got %d", len(payload.Versions)))
		return
	}
	var versionStr string
	var manifest map[string]any
	for k, v := range payload.Versions {
		versionStr, manifest = k, v
	}
	w.version = versionStr
	if versionStr == "" {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "missing version")
		return
	}
	if registry.HasPathTraversalSegment(versionStr) {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "invalid version")
		return
	}
	versionKey, err := tombstones.CanonicalVersion(ecosystem.NPM, versionStr)
	if err != nil {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, fmt.Sprintf("invalid version %q: it must be a semantic version", versionStr))
		return
	}

	// A real `npm publish --provenance` sends *two* attachments: the
	// tarball, and a "<name>-<version>.sigstore" entry carrying the
	// Sigstore bundle (confirmed against libnpmpublish's actual publish.js
	// — not assumed) — so this can no longer require exactly one. The
	// tarball is whichever attachment key does *not* end in ".sigstore";
	// anything else with that suffix is provenance evidence, handled
	// after the tarball itself is stored below. More than one non-.sigstore
	// attachment, or more than one .sigstore attachment, is rejected —
	// real npm tooling never sends either.
	if len(payload.Attachments) == 0 || len(payload.Attachments) > 2 {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, fmt.Sprintf("expected one or two attachments (tarball, optionally plus a provenance bundle), got %d", len(payload.Attachments)))
		return
	}
	var tarballData, provenanceData string
	haveTarball, haveProvenance := false, false
	for filename, a := range payload.Attachments {
		if strings.HasSuffix(filename, ".sigstore") {
			if haveProvenance {
				w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "more than one provenance bundle attachment")
				return
			}
			provenanceData, haveProvenance = a.Data, true
			continue
		}
		if haveTarball {
			w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "more than one tarball attachment")
			return
		}
		tarballData, haveTarball = a.Data, true
	}
	if !haveTarball {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "missing tarball attachment")
		return
	}
	// Bound the decoded size before allocating it; DecodedLen may overcount
	// by up to two padding bytes, so the exact check follows the decode.
	maxTarball := e.maxTarballBytes()
	tooLarge := fmt.Sprintf("tarball exceeds %d bytes", maxTarball)
	if int64(base64.StdEncoding.DecodedLen(len(tarballData))) > maxTarball+2 {
		w.fail(http.StatusRequestEntityTooLarge, hosted.OutcomeRefused, tooLarge)
		return
	}
	tarballBytes := make([]byte, base64.StdEncoding.DecodedLen(len(tarballData)))
	n, err := io.ReadFull(base64.NewDecoder(base64.StdEncoding, strings.NewReader(tarballData)), tarballBytes)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, fmt.Sprintf("invalid tarball attachment: %v", err))
		return
	}
	if int64(n) > maxTarball {
		w.fail(http.StatusRequestEntityTooLarge, hosted.OutcomeRefused, tooLarge)
		return
	}
	tarballBytes = tarballBytes[:n]

	sum256 := sha256.Sum256(tarballBytes)
	sum1 := sha1.Sum(tarballBytes) //nolint:gosec // see the crypto/sha1 import comment // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	sum512 := sha512.Sum512(tarballBytes)

	// What the client says about the tarball is compared with the bytes it
	// sent and then discarded: dist is always derived from the bytes stored,
	// so a manifest can never point an install at bytes kurra did not hash.
	if err := checkClientDist(manifest["dist"], sum1[:], sum512[:]); err != nil {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, err.Error())
		return
	}
	delete(manifest, "dist")

	warnings, ok := w.checkGuardrail()
	if !ok {
		return
	}
	if !w.checkGovernance(name, versionStr, int64(len(tarballBytes)), hex.EncodeToString(sum256[:])) {
		return
	}

	// The bundle is checked against the tarball's own digest. Under
	// require-valid that happens before anything is stored, so a bundle that
	// does not verify publishes nothing; otherwise it is verified once the
	// tarball is stored and never blocks the publish.
	provenanceDigest := "sha512:" + hex.EncodeToString(sum512[:])
	provenanceSubject := "pkg:npm/" + name + "@" + versionStr
	publishers := registries.AttestationPublishers(reg.Settings)
	if policy == registries.AttestationsRequireValid {
		if !haveProvenance {
			w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "This registry requires verified provenance, and the publish carried none. Publish with --provenance.")
			return
		}
		verified, err := e.Provenance.IngestProvenance(ctx, w.principal.TenantID, npmPublishedEcosystem, name, provenanceDigest, provenanceSubject, []byte(provenanceData), publishers)
		if err != nil {
			slog.WarnContext(ctx, "npm publish: provenance verification failed to run", "name", name, "version", versionStr, "err", err)
			w.fail(http.StatusBadGateway, hosted.OutcomeFailed, "The provenance could not be verified right now. Retry shortly.")
			return
		}
		if !verified {
			w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "The provenance did not verify against the published tarball, or was signed by a publisher this registry does not allow; this registry requires valid provenance.")
			return
		}
	}

	art := tarballArtifact(reg, name, versionStr)

	v := npmpackage.Version{
		Version:       versionStr,
		VersionKey:    versionKey,
		PublishedBy:   w.principal.UserID,
		Manifest:      manifest,
		ContentDigest: hex.EncodeToString(sum256[:]),
		Shasum:        hex.EncodeToString(sum1[:]),
		Integrity:     "sha512-" + base64.StdEncoding.EncodeToString(sum512[:]),
		SizeBytes:     int64(len(tarballBytes)),
	}
	// The pending version row is the claim: the tarball is written only once
	// it's held, so a duplicate gets 409 before touching storage and nothing
	// here ever deletes a key another publish owns. PutFromBytes overwrites
	// any orphan of an earlier failed attempt and records the catalog row the
	// console's package-detail page reads.
	storeTarball := func(ctx context.Context) error {
		return e.Gateway.PutFromBytes(ctx, w.principal, art, tarballBytes)
	}
	// npm CLI always sends at least "latest" on a normal publish; fall back
	// to setting it ourselves if a payload somehow didn't.
	tags := payload.DistTags
	if len(tags) == 0 {
		tags = map[string]string{"latest": versionStr}
	}
	pkg, _, err := e.Store.PublishVersion(ctx, reg.TenantID, reg.ID, name, v, tags, storeTarball)
	switch {
	case errors.Is(err, npmpackage.ErrVersionExists):
		w.fail(http.StatusConflict, hosted.OutcomeConflict, "cannot publish over the previously published version")
		return
	case errors.Is(err, npmpackage.ErrVersionRemoved):
		w.fail(http.StatusConflict, hosted.OutcomeConflict, fmt.Sprintf("version %s of %s was removed and cannot be published again; publish a new version", versionStr, name))
		return
	case errors.Is(err, npmpackage.ErrClaimLost):
		w.fail(http.StatusConflict, hosted.OutcomeConflict, "the publish took too long and was abandoned; nothing was published, run it again")
		return
	case errors.Is(err, npmpackage.ErrInvalidDistTag):
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "a dist-tag points at a version that is not published")
		return
	case api.IsBucketNotConfigured(err):
		w.fail(api.BucketNotConfiguredStatus, hosted.OutcomeFailed, api.BucketNotConfiguredMessage)
		return
	case err != nil:
		w.internalError("publish", err)
		return
	}

	// Under the accept policy a provenance bundle, if one arrived, is
	// verified and recorded once the tarball is durably stored, and a bundle
	// that fails never blocks the publish. e.Provenance is nil when no
	// verifier is wired, and the bundle is skipped then. Not base64-decoded:
	// unlike the tarball attachment, npm's own publish.js writes the bundle's
	// `data` as a plain JSON.stringify(...) string, confirmed against the
	// real libnpmpublish source, not assumed.
	if haveProvenance && policy == registries.AttestationsAccept && e.Provenance != nil {
		verified, err := e.Provenance.IngestProvenance(ctx, w.principal.TenantID, npmPublishedEcosystem, name, provenanceDigest, provenanceSubject, []byte(provenanceData), publishers)
		switch {
		case err != nil:
			slog.WarnContext(ctx, "npm publish: provenance ingestion failed", "name", name, "version", versionStr, "err", err)
		case !verified:
			slog.WarnContext(ctx, "npm publish: provenance did not verify", "name", name, "version", versionStr)
		}
	}

	w.recordEverHosted()
	w.report(hosted.Event{Kind: hosted.EventPublish, Version: versionStr, Bytes: int64(len(tarballBytes)), Outcome: hosted.OutcomeSuccess})
	resp := gin.H{"ok": true, "id": name, "rev": npmpackage.RevString(pkg)}
	if len(warnings) > 0 {
		resp["warnings"] = warnings
	}
	c.JSON(http.StatusCreated, resp)
}

// deprecate handles `npm deprecate`: the whole packument PUT back with
// "deprecated" set (or removed) on versions. Only that field is applied; the
// write is a compare-and-swap on the packument's "_rev".
func (w *writeCall) deprecate(doc putDocument) {
	if !w.requireLicensed() {
		return
	}
	if len(doc.Versions) == 0 {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "no versions in payload")
		return
	}
	rev, ok := w.parseRev(doc.Rev)
	if !ok {
		return
	}
	messages := make(map[string]string, len(doc.Versions))
	for version, manifest := range doc.Versions {
		messages[version], _ = manifest["deprecated"].(string)
	}
	versions := make([]string, 0, len(messages))
	for v := range messages {
		versions = append(versions, v)
	}
	slices.Sort(versions)

	pkg, err := w.h.Store.SetDeprecations(w.c.Request.Context(), w.reg.TenantID, w.reg.ID, w.name, rev, messages)
	switch {
	case errors.Is(err, npmpackage.ErrRevConflict):
		w.conflict()
		return
	case errors.Is(err, npmpackage.ErrNotFound):
		w.fail(http.StatusNotFound, hosted.OutcomeRefused, "package or version not found")
		return
	case err != nil:
		w.internalError("deprecate", err)
		return
	}
	w.report(hosted.Event{Kind: hosted.EventChange, Action: audit.ActionHostedDeprecate, Outcome: hosted.OutcomeSuccess, Detail: "versions=" + strconv.Quote(strings.Join(versions, ","))})
	w.ok(pkg)
}

// unpublishVersion handles the PUT of `npm unpublish <pkg>@<version>`: the
// packument at the revision the client read, minus the removed version. The
// server compares it with what it holds and removes the version only when
// that is the one and only difference; anything else (several versions
// missing, a version the client has never seen) is a 409 that changes
// nothing.
func (w *writeCall) unpublishVersion(route writeRoute, doc putDocument) {
	e, ctx := w.h, w.c.Request.Context()
	reg, name := w.reg, w.name
	rev, ok := w.parseRev(route.rev)
	if !ok {
		return
	}

	pkg, err := e.Store.GetPackage(ctx, reg.TenantID, reg.ID, name)
	if errors.Is(err, npmpackage.ErrNotFound) {
		w.fail(http.StatusNotFound, hosted.OutcomeRefused, "package not found")
		return
	}
	if err != nil {
		w.internalError("unpublish", err)
		return
	}
	if pkg.Rev != rev {
		w.conflict()
		return
	}
	existing, err := e.Store.ListVersions(ctx, reg.TenantID, reg.ID, name)
	if err != nil {
		w.internalError("unpublish", err)
		return
	}
	var removed, unknown []string
	have := make(map[string]bool, len(existing))
	for _, v := range existing {
		have[v.Version] = true
		if _, keep := doc.Versions[v.Version]; !keep {
			removed = append(removed, v.Version)
		}
	}
	for v := range doc.Versions {
		if !have[v] {
			unknown = append(unknown, v)
		}
	}
	if len(removed) == 1 {
		w.version = removed[0]
	}
	if len(removed) != 1 || len(unknown) > 0 {
		w.fail(http.StatusConflict, hosted.OutcomeConflict, fmt.Sprintf(
			"a -rev update must remove exactly one version and nothing else; this one removes %d and has %d version(s) the registry does not have; nothing was changed",
			len(removed), len(unknown)))
		return
	}

	version := removed[0]
	after, _, err := e.Store.RemoveVersion(ctx, reg.TenantID, reg.ID, name, version, npmpackage.Removal{
		By: w.actor(), Reason: "unpublished with npm unpublish", Rev: rev, DistTags: doc.DistTags,
	})
	switch {
	case errors.Is(err, npmpackage.ErrRevConflict):
		w.conflict()
		return
	case errors.Is(err, npmpackage.ErrInvalidDistTag):
		w.fail(http.StatusConflict, hosted.OutcomeConflict, "a dist-tag points at a version that would not remain; nothing was changed")
		return
	case errors.Is(err, npmpackage.ErrNotFound):
		w.fail(http.StatusNotFound, hosted.OutcomeRefused, "version not found")
		return
	case err != nil:
		w.internalError("unpublish", err)
		return
	}
	w.report(hosted.Event{Kind: hosted.EventDelete, Version: version, Outcome: hosted.OutcomeSuccess, Detail: "scope=version state=removed"})
	w.ok(after)
}

// unpublishPackage handles DELETE {pkg}/-rev/{rev}: every version is
// soft-removed, provided the revision is the current one. The package row
// stays so the name remains the registry's.
func (w *writeCall) unpublishPackage(route writeRoute) {
	e, ctx := w.h, w.c.Request.Context()
	reg, name := w.reg, w.name
	rev, ok := w.parseRev(route.rev)
	if !ok {
		return
	}
	pkg, err := e.Store.GetPackage(ctx, reg.TenantID, reg.ID, name)
	if errors.Is(err, npmpackage.ErrNotFound) {
		w.fail(http.StatusNotFound, hosted.OutcomeRefused, "package not found")
		return
	}
	if err != nil {
		w.internalError("unpublish", err)
		return
	}
	if pkg.Rev != rev {
		w.conflict()
		return
	}
	_, versions, err := e.Store.RemovePackage(ctx, reg.TenantID, reg.ID, name, npmpackage.Removal{
		By: w.actor(), Reason: "unpublished with npm unpublish", Rev: rev,
	})
	switch {
	case errors.Is(err, npmpackage.ErrRevConflict):
		w.conflict()
		return
	case errors.Is(err, npmpackage.ErrNotFound):
		w.fail(http.StatusNotFound, hosted.OutcomeRefused, "package not found")
		return
	case err != nil:
		w.internalError("unpublish", err)
		return
	}
	names := make([]string, 0, len(versions))
	for _, v := range versions {
		names = append(names, v.Version)
	}
	slices.Sort(names)
	w.report(hosted.Event{Kind: hosted.EventDelete, Outcome: hosted.OutcomeSuccess, Detail: "scope=package state=removed versions=" + strconv.Quote(strings.Join(names, ","))})
	w.c.JSON(http.StatusOK, gin.H{"ok": true, "id": name})
}

// unpublishTarball acknowledges the DELETE of a removed version's tarball
// that `npm unpublish <pkg>@<version>` sends after the packument update. The
// version is already gone, so nothing is removed here; answering an error
// would make the client report the unpublish as failed.
func (w *writeCall) unpublishTarball() {
	w.report(hosted.Event{Kind: hosted.EventChange, Action: audit.ActionHostedUnpublishAck, Outcome: hosted.OutcomeSuccess, Detail: "removed=none"})
	w.c.JSON(http.StatusOK, gin.H{"ok": true})
}

// addDistTag handles `npm dist-tag add`: the body is the target version as a
// bare JSON string (e.g. `"1.0.0"`), npm's wire format for this endpoint.
func (w *writeCall) addDistTag(route writeRoute) {
	if !w.requireLicensed() {
		return
	}
	if route.tag == "" {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "missing dist-tag name")
		return
	}
	body, ok := readBoundedBody(w.c, npmDistTagMaxBytes)
	if !ok {
		return
	}
	var version string
	if err := json.Unmarshal(body, &version); err != nil || version == "" {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "expected the target version as a JSON string body")
		return
	}
	w.version = version

	pkg, err := w.h.Store.SetDistTag(w.c.Request.Context(), w.reg.TenantID, w.reg.ID, w.name, route.tag, version)
	switch {
	case errors.Is(err, npmpackage.ErrNotFound):
		w.fail(http.StatusNotFound, hosted.OutcomeRefused, fmt.Sprintf("%s@%s not found", w.name, version))
		return
	case err != nil:
		w.internalError("set dist-tag", err)
		return
	}
	w.report(hosted.Event{Kind: hosted.EventChange, Action: audit.ActionHostedDistTag, Version: version, Outcome: hosted.OutcomeSuccess, Detail: "change=add tag=" + strconv.Quote(route.tag)})
	w.ok(pkg)
}

// removeDistTag handles `npm dist-tag rm`.
func (w *writeCall) removeDistTag(route writeRoute) {
	if !w.requireLicensed() {
		return
	}
	if route.tag == "" {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "missing dist-tag name")
		return
	}
	pkg, err := w.h.Store.DeleteDistTag(w.c.Request.Context(), w.reg.TenantID, w.reg.ID, w.name, route.tag)
	switch {
	case errors.Is(err, npmpackage.ErrNotFound):
		w.fail(http.StatusNotFound, hosted.OutcomeRefused, "dist-tag not found")
		return
	case err != nil:
		w.internalError("delete dist-tag", err)
		return
	}
	w.report(hosted.Event{Kind: hosted.EventChange, Action: audit.ActionHostedDistTag, Outcome: hosted.OutcomeSuccess, Detail: "change=remove tag=" + strconv.Quote(route.tag)})
	w.ok(pkg)
}
