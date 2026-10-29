package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// HostedFile is one stored file of a hosted registry, as its database row
// describes it, so serving it needs no extra storage request for metadata.
type HostedFile struct {
	Registry registries.Registry
	// Artifact addresses the object; its StorageKey is the object's key.
	Artifact registry.Artifact
	// Name and Version identify the package for governance.
	Name, Version string
	Size          int64
	// ETag is the file's strong validator, quoted or bare; empty omits it.
	ETag    string
	ModTime time.Time
	// ContentType is sent on a stream and signed into a redirect.
	ContentType string
	// Class is the route's delivery class: only RouteArtifact may redirect.
	Class registries.RouteClass
}

// HostedHooks are what ServeHostedFile needs from the ecosystem.
type HostedHooks struct {
	// Failed answers a storage failure in the ecosystem's own format:
	// storage.ErrNotFound, a tenant without a bucket
	// (IsBucketNotConfigured), or anything else.
	Failed func(err error)
	// Meter records a completed read: the bytes streamed, or the file's
	// size when the read was redirected to storage.
	Meter func(bytes int64, redirected bool)
	// OwnBlocklistPolicy is set by an ecosystem that applies manual
	// governance overrides itself; the helper then checks only whether the
	// ecosystem is disabled.
	OwnBlocklistPolicy bool
}

// ServeHostedFile answers a GET or HEAD for a hosted registry's stored file:
// governance first (a disabled ecosystem is 403, a manual override 451),
// then conditional requests, HEAD from the row's metadata, and either a 307
// to a presigned storage URL (a GET of an artifact route on a registry whose
// effective delivery mode is redirect, for a file of at least the minimum
// redirect size, on storage that can presign) or the bytes, honouring a
// single Range with one ranged storage read (several ranges get the whole
// file).
func ServeHostedFile(c *gin.Context, gw *cache.Gateway, f HostedFile, h HostedHooks) {
	ctx := c.Request.Context()
	principal := PrincipalFrom(c)
	if !hostedReadAllowed(c, gw, principal, f, h) {
		return
	}
	if WriteNotModified(c, f.ETag, f.ModTime) {
		return
	}
	hd := c.Writer.Header()
	if f.ContentType != "" {
		hd.Set("Content-Type", f.ContentType)
	}
	hd.Set("Accept-Ranges", "bytes")

	if c.Request.Method == http.MethodHead {
		present, err := gw.ExistsDirect(ctx, principal, f.Artifact)
		if err == nil && !present {
			err = storage.ErrNotFound
		}
		if err != nil {
			hostedFailed(c, h, err)
			return
		}
		hd.Set("Content-Length", strconv.FormatInt(f.Size, 10))
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}

	if hostedWantsRedirect(ctx, gw, principal, f, c.Request.UserAgent()) {
		p, ok, err := gw.PresignKey(ctx, principal, f.Artifact, f.Size, storage.PresignOptions{TTL: gw.Delivery.PresignTTL, ResponseContentType: f.ContentType})
		switch {
		case IsBucketNotConfigured(err):
			hostedFailed(c, h, err)
			return
		case err != nil:
			// The file is still there to stream.
			slog.WarnContext(ctx, "hosted presign failed, streaming instead", "ecosystem", f.Registry.Ecosystem, "name", f.Name, "err", err)
		case ok:
			hd.Del("Accept-Ranges")
			hd.Set("Location", p.URL)
			hd.Set("Cache-Control", "no-store")
			c.AbortWithStatus(http.StatusTemporaryRedirect)
			slog.InfoContext(ctx, "artifact redirected to storage", "ecosystem", f.Registry.Ecosystem, "name", f.Name, "presign_host", p.Host, "size", f.Size)
			if h.Meter != nil {
				h.Meter(f.Size, true)
			}
			return
		}
	}

	if refuseUnsatisfiableRange(c, f.Size, f.ModTime) {
		return
	}
	body := &hostedObject{ctx: ctx, gw: gw, principal: principal, art: f.Artifact, size: f.Size}
	defer body.close()
	sw := NewStreamWriter(c, c.Writer, StreamOptions{Ecosystem: string(f.Registry.Ecosystem), Cache: "hosted", Buffering: BufferingAllowed})
	w := &openBeforeStatus{ResponseWriter: sw, sw: sw, body: body}
	http.ServeContent(w, singleRange(c.Request), "", f.ModTime, body)
	if w.failed {
		hd.Del("Content-Length")
		hd.Del("Content-Range")
		if !isNotFound(body.err) {
			sw.Fail(body.err)
			_ = sw.Finish()
		}
		hostedFailed(c, h, body.err)
		return
	}
	// http.ServeContent ignores a failed copy; Finish cuts the connection.
	if err := sw.Finish(); err != nil {
		slog.WarnContext(ctx, "hosted file read interrupted", "ecosystem", f.Registry.Ecosystem, "name", f.Name, "err", err)
	}
	if h.Meter != nil {
		h.Meter(sw.Sent(), false)
	}
}

// HostedDocReadAllowed applies ServeHostedFile's read gates to a document an
// ecosystem serves itself rather than as a stored file (an index, a manifest,
// a go.mod), writing the refusal and returning false.
func HostedDocReadAllowed(c *gin.Context, gw *cache.Gateway, f HostedFile) bool {
	if gw == nil {
		return true
	}
	return hostedReadAllowed(c, gw, PrincipalFrom(c), f, HostedHooks{})
}

// hostedReadAllowed applies the tenant's disabled ecosystems and, unless the
// ecosystem has its own policy, the blocklist, to a hosted read, writing the
// refusal and returning false. A blocklist that cannot answer refuses too when
// the tenant asked for that.
func hostedReadAllowed(c *gin.Context, gw *cache.Gateway, principal auth.Principal, f HostedFile, h HostedHooks) bool {
	ctx := c.Request.Context()
	eco := f.Registry.Ecosystem
	if gw.Settings != nil {
		if settings, err := gw.Settings.EffectiveSettings(ctx, principal.TenantID); err == nil && cache.IsEcosystemDisabled(settings, string(eco)) {
			WriteEcosystemDisabled(c, registry.Artifact{Ecosystem: string(eco)})
			return false
		}
	}
	if h.OwnBlocklistPolicy {
		return true
	}
	art := registry.Artifact{Ecosystem: string(eco), Name: f.Name, Version: f.Version, Path: f.Artifact.Path, Hosted: true}
	return !WriteBlocklistRefusal(c, art, gw.CheckBlocklist(ctx, principal, art))
}

// hostedWantsRedirect reports whether a GET for f, from the client that sent
// userAgent, may be answered with a 307.
func hostedWantsRedirect(ctx context.Context, gw *cache.Gateway, principal auth.Principal, f HostedFile, userAgent string) bool {
	if f.Class != registries.RouteArtifact || f.Size < gw.Delivery.RedirectMinBytes || f.Size <= 0 {
		return false
	}
	var settings map[string]any
	if gw.Settings != nil {
		settings, _ = gw.Settings.EffectiveSettings(ctx, principal.TenantID)
	}
	return registries.RedirectsRequest(f.Registry, settings, userAgent)
}

func hostedFailed(c *gin.Context, h HostedHooks, err error) {
	c.Writer.Header().Del("ETag")
	c.Writer.Header().Del("Last-Modified")
	c.Writer.Header().Del("Accept-Ranges")
	if h.Failed != nil {
		h.Failed(err)
		return
	}
	switch {
	case errors.Is(err, storage.ErrNotFound):
		c.String(http.StatusNotFound, "not found")
	case IsBucketNotConfigured(err):
		c.String(BucketNotConfiguredStatus, BucketNotConfiguredMessage)
	default:
		c.String(http.StatusBadGateway, "storage unavailable")
	}
}

// singleRange returns r without its Range header when it asks for more than
// one range, so the whole file is sent, as a mirror does: a multipart answer
// would open storage once per range.
func singleRange(r *http.Request) *http.Request {
	if !strings.Contains(r.Header.Get("Range"), ",") {
		return r
	}
	r = r.Clone(r.Context())
	r.Header.Del("Range")
	return r
}

// openBeforeStatus opens body at the offset http.ServeContent has seeked to
// just before a 200 or 206 is written, so storage is opened once, where the
// answer starts, and a missing object or a storage failure is answered as
// such rather than as a truncated 200. A failed open writes nothing.
type openBeforeStatus struct {
	http.ResponseWriter
	sw     *StreamWriter
	body   *hostedObject
	wrote  bool
	failed bool
}

func (w *openBeforeStatus) WriteHeader(code int) {
	if w.wrote {
		return
	}
	w.wrote = true
	if code == http.StatusOK || code == http.StatusPartialContent {
		if err := w.body.ready(); err != nil {
			w.failed = true
			return
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *openBeforeStatus) Write(p []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if w.failed {
		return 0, w.body.err
	}
	return w.ResponseWriter.Write(p)
}

// ReadFrom is http.ServeContent's copy of the body: StreamWriter's, which
// allocates no buffer.
func (w *openBeforeStatus) ReadFrom(r io.Reader) (int64, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if w.failed {
		return 0, w.body.err
	}
	return w.sw.ReadFrom(r)
}

// hostedObject is an io.ReadSeeker over a stored object of known size, for
// http.ServeContent: a read after a seek opens the object at the new offset
// with a ranged read, so a Range request reads only the bytes it needs.
type hostedObject struct {
	ctx       context.Context
	gw        *cache.Gateway
	principal auth.Principal
	art       registry.Artifact
	size      int64

	rc     io.ReadCloser
	at     int64 // offset of rc's next byte
	offset int64 // the logical read position
	err    error
}

func (o *hostedObject) open(offset int64) error {
	o.close()
	rc, err := o.gw.OpenRange(o.ctx, o.principal, o.art, offset)
	if err != nil {
		return err
	}
	o.rc, o.at = rc, offset
	return nil
}

func (o *hostedObject) close() {
	if o.rc != nil {
		_ = o.rc.Close()
		o.rc = nil
	}
}

// ready opens the object at the read position unless it is open there.
func (o *hostedObject) ready() error {
	if o.err != nil {
		return o.err
	}
	if o.rc == nil || o.at != o.offset {
		if err := o.open(o.offset); err != nil {
			o.err = err
			return err
		}
	}
	return nil
}

func (o *hostedObject) Read(p []byte) (int, error) {
	if o.err != nil {
		return 0, o.err
	}
	if o.offset >= o.size {
		return 0, io.EOF
	}
	if err := o.ready(); err != nil {
		return 0, err
	}
	if rest := o.size - o.offset; int64(len(p)) > rest {
		p = p[:rest]
	}
	n, err := o.rc.Read(p)
	o.at += int64(n)
	o.offset += int64(n)
	if err == io.EOF && o.offset < o.size {
		err = io.ErrUnexpectedEOF
	}
	if err != nil && err != io.EOF {
		o.err = err
	}
	return n, err
}

func (o *hostedObject) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += o.offset
	case io.SeekEnd:
		offset += o.size
	default:
		return 0, errors.New("hosted file: invalid whence")
	}
	if offset < 0 {
		return 0, errors.New("hosted file: negative position")
	}
	o.offset = offset
	return offset, nil
}
