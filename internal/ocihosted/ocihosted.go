// Package ocihosted serves the Docker registries of kind hosted: kurra is the
// origin of what is pushed to them, and a miss is a 404, never a fetch from
// another registry. It puts the tenant's storage, the registry's metadata and
// the engine in internal/ociregistry behind the wire handler in
// internal/ociwire, and adds what the registry model needs around them: the
// push permission, and audit and usage through the governance seam. Handler
// satisfies api.OCIHosted.
//
// Hosted registries are addressed by hostname; the host listener
// (internal/registries/hostlistener) resolves the Host to the registry and
// api.NewOCIHostHandler calls into Handler.
package ocihosted

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociwire"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/storage"
)

// Handler serves hosted Docker registries, or with Ecosystem set another
// ecosystem whose registries are OCI registries under the hood (Helm).
type Handler struct {
	// Ecosystem is the ecosystem of the registries served; docker when empty.
	Ecosystem ecosystem.Ecosystem
	// PushPermission is the permission a write needs; oci:publish when empty.
	PushPermission rbac.Permission
	// DeletePermission is the permission deleting a manifest, tag or blob
	// needs; oci:delete when empty.
	DeletePermission rbac.Permission
	// NameOf maps a repository to the name reservations and the ever-hosted
	// record work on; the repository itself when nil. A Helm chart is named
	// by the last component of its repository.
	NameOf func(repo string) string
	// Noun is what NameOf's result is called in messages; "repository" when
	// empty.
	Noun string
	// Customize adjusts the engine configuration of a registry before its
	// engine is built, to add a gate or other rules.
	Customize func(reg registries.Registry, cfg *ociregistry.Config)
	// ReadVersions, when set, names the versions a read is of, for the
	// blocklist to judge each: a read by digest names the versions whose
	// content it is. None means the read is judged without a version, so only
	// a block on the whole name refuses it. When nil, the read's reference is
	// its version.
	ReadVersions func(ctx context.Context, reg registries.Registry, target ociwire.Target) ([]string, error)
	// Published, when set, hears of every manifest pushed under a tag, once it
	// is stored.
	Published func(ctx context.Context, p Publication)

	// Meta holds the registries' repositories, blob links, manifests, tags
	// and upload sessions.
	Meta ociregistry.MetaStore
	// Storage opens a tenant's blob store: blob, manifest and upload chunk
	// bytes are written to the tenant's bucket under the registry's prefix.
	Storage func(ctx context.Context, tenantID string) (storage.Store, error)
	// Governance audits publishes and refused writes and meters downloads.
	// Nil skips both.
	Governance hosted.Governance
	// Reservations holds each registry's reserved repository-name prefixes,
	// which strict mode checks a push against. Required: pushing is refused
	// without it, because a missing store must not read as "nothing is
	// reserved".
	Reservations reservations.Store
	// EverHosted records every repository a manifest is pushed to (the
	// reservations.Denier also drops its cached decisions). The record does
	// not feed the mirror deny list of this ecosystem. nil skips recording.
	EverHosted EverHostedRecorder
	// Names answers which repositories other hosted registries of the
	// organization hold, for the cross-registry reservation rule and for
	// releasing a name. nil finds nothing and never reports a name purged.
	Names ociregistry.HostedNames
	// Engine limits; zero values take the engine's defaults.
	MaxBlobBytes     int64
	MaxManifestBytes int64
	// Gateway supplies the read policy: the tenant's effective settings
	// (disabled ecosystems, the inherited delivery_mode), manual governance
	// overrides, and the redirect delivery configuration. nil serves every
	// read and never redirects.
	Gateway *cache.Gateway

	wire http.Handler
}

var _ api.OCIHosted = (*Handler)(nil)

// Publication is a manifest pushed under a tag to a hosted registry.
type Publication struct {
	Registry registries.Registry
	// Repo is the repository pushed to and Name what the registry's ecosystem
	// calls the content: the repository for Docker, the chart for Helm.
	Repo, Name string
	Tag        string
	Digest     string
	MediaType  string
}

// New returns a Handler ready to serve. Storage and Meta are required.
func New(h Handler) *Handler {
	hp := &h
	hp.wire = ociwire.NewHandler(ociwire.Options{Engine: hp.engine, Redirect: hp.redirect})
	return hp
}

// Governed reports whether the handler was built with a Governance.
func (h *Handler) Governed() bool { return h.Governance != nil }

// engine builds the engine of the registry the request resolved to.
func (h *Handler) engine(r *http.Request) (*ociregistry.Engine, error) {
	reg, ok := registries.FromContext(r.Context())
	if !ok {
		return nil, &ociregistry.Error{Status: http.StatusNotFound, Code: ociregistry.CodeNameUnknown, Message: "registry not found"}
	}
	eng, err := h.newEngine(r.Context(), reg)
	if api.IsBucketNotConfigured(err) {
		return nil, &ociregistry.Error{Status: api.BucketNotConfiguredStatus, Code: "UNKNOWN", Message: api.BucketNotConfiguredMessage}
	}
	return eng, err
}

// newEngine builds the engine of a hosted registry over its tenant's bucket.
func (h *Handler) newEngine(ctx context.Context, reg registries.Registry) (*ociregistry.Engine, error) {
	store, err := h.Storage(ctx, reg.TenantID)
	if err != nil {
		return nil, err
	}
	cfg := ociregistry.Config{
		TenantID: reg.TenantID, RegistryID: reg.ID,
		Meta: h.Meta, Blobs: ociregistry.NewBlobStore(store),
		MaxBlobBytes: h.MaxBlobBytes, MaxManifestBytes: h.MaxManifestBytes,
		GCGrace: time.Duration(registries.DockerGCGraceHours(reg.Settings)) * time.Hour,
	}
	if h.ecosystem() == ecosystem.Docker && h.Gateway != nil {
		cfg.TagsChanged = func(ctx context.Context, repo, tag string) { h.syncCatalog(ctx, reg, repo, tag) }
	}
	if h.Published != nil {
		cfg.TagPushed = func(ctx context.Context, repo, tag, digest, mediaType string) {
			h.Published(ctx, Publication{Registry: reg, Repo: repo, Name: h.nameOf(repo), Tag: tag, Digest: digest, MediaType: mediaType})
		}
	}
	if h.Customize != nil {
		h.Customize(reg, &cfg)
	}
	return ociregistry.New(cfg)
}

// NewEngine builds the engine of a hosted registry over its tenant's bucket,
// for callers that act on the registry's content outside a request.
func (h *Handler) NewEngine(ctx context.Context, reg registries.Registry) (*ociregistry.Engine, error) {
	return h.newEngine(ctx, reg)
}

func (h *Handler) ecosystem() ecosystem.Ecosystem {
	if h.Ecosystem == "" {
		return ecosystem.Docker
	}
	return h.Ecosystem
}

func (h *Handler) pushPermission() rbac.Permission {
	if h.PushPermission == "" {
		return rbac.PermissionOCIPublish
	}
	return h.PushPermission
}

// writePermission is the permission the write needs: the delete permission
// for removing a manifest, tag or blob, the push permission otherwise
// (cancelling an upload session is part of a push).
func (h *Handler) writePermission(method string, target ociwire.Target) rbac.Permission {
	if method != http.MethodDelete || !target.Manifest && !target.Blob {
		return h.pushPermission()
	}
	if h.DeletePermission == "" {
		return rbac.PermissionOCIDelete
	}
	return h.DeletePermission
}

// nameOf is the name reservations and the ever-hosted record know the
// repository by.
func (h *Handler) nameOf(repo string) string {
	if h.NameOf == nil {
		return repo
	}
	return h.NameOf(repo)
}

func (h *Handler) noun() string {
	if h.Noun == "" {
		return "repository"
	}
	return h.Noun
}

// Serve answers the request for the hosted registry reg.
func (h *Handler) Serve(c *gin.Context, reg registries.Registry) {
	principal := api.PrincipalFrom(c)
	target := ociwire.ParseTarget(c.Request.URL.Path)
	write := isWrite(c.Request.Method)

	if write && !h.authorize(c, reg, principal, target) {
		return
	}

	if !write && (target.Manifest || target.Blob || target.Tags || target.Referrers) && !h.readAllowed(c, reg, principal, target) {
		return
	}

	w := &countingWriter{ResponseWriter: c.Writer}
	note := &redirectNote{}
	ctx := ociregistry.WithActor(c.Request.Context(), actor(principal))
	ctx = context.WithValue(ctx, publisherKey{}, api.HasPermission(principal, h.pushPermission()))
	ctx = context.WithValue(ctx, principalKey{}, principal)
	c.Request = c.Request.WithContext(context.WithValue(ctx, redirectNoteKey{}, note))
	read := !write && (target.Manifest || target.Blob)
	if read {
		sw := api.NewStreamWriter(c, w, api.StreamOptions{Ecosystem: string(reg.Ecosystem), Cache: "hosted", Buffering: api.BufferingAllowed})
		h.wire.ServeHTTP(sw, c.Request)
		_ = sw.Finish()
	} else {
		h.wire.ServeHTTP(w, c.Request)
	}

	switch {
	case read && w.Status() == http.StatusTemporaryRedirect && note.size > 0:
		h.report(c.Request.Context(), reg, principal, hosted.Event{Kind: hosted.EventRead, Name: target.Name, Version: target.Ref, Bytes: note.size, Redirected: true})
	case read && (w.Status() == http.StatusOK || w.Status() == http.StatusPartialContent) && w.n > 0:
		h.report(c.Request.Context(), reg, principal, hosted.Event{Kind: hosted.EventRead, Name: target.Name, Version: target.Ref, Bytes: w.n})
	case write && target.Manifest && c.Request.Method == http.MethodPut:
		h.reportManifestPut(c, reg, principal, target, w.Status())
	case write && (target.Manifest || target.Blob) && c.Request.Method == http.MethodDelete:
		h.reportDelete(c, reg, principal, target, w.Status())
	}
}

// reportDelete audits a removal of a manifest, a tag or a blob link. A refused
// removal, such as a blob a manifest still names, is audited as a refused
// attempt; one for something that does not exist changed nothing and is not.
func (h *Handler) reportDelete(c *gin.Context, reg registries.Registry, principal auth.Principal, target ociwire.Target, status int) {
	what := "manifest"
	if target.Blob {
		what = "blob"
	}
	ev := hosted.Event{Name: auditText(target.Name), Version: auditText(target.Ref), Detail: "removed=" + what}
	switch {
	case status == http.StatusAccepted:
		ev.Kind, ev.Outcome = hosted.EventDelete, hosted.OutcomeSuccess
	case status == http.StatusConflict:
		ev.Kind, ev.Outcome = hosted.EventRefused, hosted.OutcomeConflict
		ev.Detail = "operation=" + strconv.Quote("DELETE "+what) + " status=" + strconv.Itoa(status)
	case status >= http.StatusInternalServerError:
		ev.Kind, ev.Outcome = hosted.EventRefused, hosted.OutcomeFailed
		ev.Detail = "operation=" + strconv.Quote("DELETE "+what) + " status=" + strconv.Itoa(status)
	default:
		return
	}
	h.report(c.Request.Context(), reg, principal, ev)
}

type publisherKey struct{}

// MayPublish reports whether the request ctx belongs to holds the registry's
// push permission.
func MayPublish(ctx context.Context) bool {
	ok, _ := ctx.Value(publisherKey{}).(bool)
	return ok
}

type principalKey struct{}

// PrincipalOf returns the principal of the request ctx belongs to.
func PrincipalOf(ctx context.Context) auth.Principal {
	p, _ := ctx.Value(principalKey{}).(auth.Principal)
	return p
}

// isWrite reports whether a method changes the registry.
func isWrite(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// authorize checks the token holds the write's permission and, for a request
// that publishes, in strict mode, that a reservation covers the repository,
// refusing (and auditing) otherwise. Only publishing is held to reservations:
// reads, removals and cancelling an upload session are not.
func (h *Handler) authorize(c *gin.Context, reg registries.Registry, principal auth.Principal, target ociwire.Target) bool {
	if perm := h.writePermission(c.Request.Method, target); !api.HasPermission(principal, perm) {
		h.refuse(c, reg, principal, target, http.StatusForbidden, hosted.OutcomeRefused,
			"insufficient permission: this token lacks the "+string(perm)+" permission")
		return false
	}
	if c.Request.Method == http.MethodDelete {
		return true
	}
	if !h.checkReserved(c, reg, principal, target) {
		return false
	}
	// Only a manifest names what is published; the blobs it references were
	// uploaded before it.
	if c.Request.Method == http.MethodPut && target.Manifest {
		return h.checkGovernance(c, reg, principal, target)
	}
	return true
}

// refuse answers a refused write in the registry protocol's error shape and
// audits the attempt as having changed nothing.
func (h *Handler) refuse(c *gin.Context, reg registries.Registry, principal auth.Principal, target ociwire.Target, status int, outcome, message string) {
	code := "DENIED"
	switch {
	case status == http.StatusServiceUnavailable:
		// The code the mirror path uses for a temporary condition.
		code = "UNAVAILABLE"
		c.Header("Retry-After", governanceRetryAfter)
	case status >= http.StatusInternalServerError:
		code = "UNKNOWN"
	}
	c.AbortWithStatusJSON(status, gin.H{"errors": []gin.H{{"code": code, "message": message}}})
	h.report(c.Request.Context(), reg, principal, hosted.Event{
		Kind: hosted.EventRefused, Name: auditText(target.Name), Version: auditText(target.Ref), Outcome: outcome,
		Detail: "operation=" + strconv.Quote(c.Request.Method+" "+auditText(c.Request.URL.Path)) + " status=" + strconv.Itoa(status) + " reason=" + strconv.Quote(message),
	})
}

// reportManifestPut audits a manifest push: a published manifest, or the
// attempt that was refused. Blob uploads are not audited one by one.
func (h *Handler) reportManifestPut(c *gin.Context, reg registries.Registry, principal auth.Principal, target ociwire.Target, status int) {
	ctx := c.Request.Context()
	if status == http.StatusCreated {
		h.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventPublish, Name: auditText(target.Name), Version: auditText(target.Ref), Outcome: hosted.OutcomeSuccess,
		})
		h.recordEverHosted(ctx, reg, principal, h.nameOf(target.Name))
		return
	}
	outcome := hosted.OutcomeRefused
	switch {
	case status == http.StatusConflict:
		outcome = hosted.OutcomeConflict
	case status >= http.StatusInternalServerError:
		outcome = hosted.OutcomeFailed
	}
	h.report(ctx, reg, principal, hosted.Event{
		Kind: hosted.EventRefused, Name: auditText(target.Name), Version: auditText(target.Ref), Outcome: outcome,
		Detail: "operation=" + strconv.Quote("PUT manifest") + " status=" + strconv.Itoa(status),
	})
}

// report records ev through the governance seam. An audit failure is logged:
// it cannot undo the write that already happened.
func (h *Handler) report(ctx context.Context, reg registries.Registry, p auth.Principal, ev hosted.Event) {
	if h.Governance == nil {
		return
	}
	ev.Registry = reg
	ev.Actor = actor(p)
	ev.OrganizationID = p.OrganizationID
	if err := h.Governance.Report(context.WithoutCancel(ctx), ev); err != nil {
		slog.WarnContext(ctx, "oci hosted audit record failed", "kind", string(ev.Kind), "name", ev.Name, "err", err)
	}
}

func actor(p auth.Principal) string {
	return p.Actor()
}

// auditText bounds text the client supplied before it reaches the audit line.
func auditText(s string) string {
	const limit = 256
	if len(s) > limit {
		return s[:limit]
	}
	return s
}

// countingWriter counts the body bytes written through it, for metering.
type countingWriter struct {
	gin.ResponseWriter
	n int64
}

func (w *countingWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.n += int64(n)
	return n, err
}
