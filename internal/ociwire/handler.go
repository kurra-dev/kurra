package ociwire

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/kurra-dev/kurra/internal/byterange"
	"github.com/kurra-dev/kurra/internal/ociregistry"
)

// Options configures the handler.
type Options struct {
	// Engine returns the engine for the registry a request addresses, or an
	// error, written to the client as is when it is an *ociregistry.Error and
	// as a 500 otherwise. Authentication and permission checks run before the
	// handler, in the caller's middleware.
	Engine func(r *http.Request) (*ociregistry.Engine, error)
	// Redirect, when set, may answer a blob GET with a redirect instead of
	// the bytes: it returns the URL to send the client to, and false to
	// stream. It is asked only for a GET, after the blob is known to exist.
	Redirect func(r *http.Request, b ociregistry.Blob) (string, bool)
}

type handler struct {
	engine   func(r *http.Request) (*ociregistry.Engine, error)
	redirect func(r *http.Request, b ociregistry.Blob) (string, bool)
}

// NewHandler serves the /v2/ API at the root of the host it is mounted on.
func NewHandler(opts Options) http.Handler {
	return &handler{engine: opts.Engine, redirect: opts.Redirect}
}

const apiVersionHeader = "Docker-Distribution-API-Version"

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rt := parsePath(r.URL.Path)
	w.Header().Set(apiVersionHeader, "registry/2.0")
	if rt.kind == routeNone {
		writeError(w, &ociregistry.Error{Status: http.StatusNotFound, Code: ociregistry.CodeUnsupported, Message: "unknown endpoint"})
		return
	}
	if rt.kind == routeBase {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w)
			return
		}
		writeJSON(w, http.StatusOK, struct{}{})
		return
	}
	eng, err := h.engine(r)
	if err != nil {
		writeError(w, err)
		return
	}
	switch rt.kind {
	case routeManifest:
		h.manifest(w, r, eng, rt)
	case routeBlob:
		h.blob(w, r, eng, rt)
	case routeUploadStart:
		h.uploadStart(w, r, eng, rt)
	case routeUpload:
		h.upload(w, r, eng, rt)
	case routeTags:
		h.tags(w, r, eng, rt)
	case routeReferrers:
		h.referrers(w, r, eng, rt)
	}
}

func methodNotAllowed(w http.ResponseWriter) {
	writeError(w, &ociregistry.Error{Status: http.StatusMethodNotAllowed, Code: ociregistry.CodeUnsupported, Message: "method not supported"})
}

func blobPath(name, digest string) string { return "/v2/" + name + "/blobs/" + digest }

func (h *handler) manifest(w http.ResponseWriter, r *http.Request, eng *ociregistry.Engine, rt route) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		m, err := eng.StatManifest(r.Context(), rt.name, rt.ref)
		if err != nil {
			writeError(w, err)
			return
		}
		hd := w.Header()
		hd.Set("Content-Type", m.MediaType)
		hd.Set("Docker-Content-Digest", m.Digest)
		hd.Set("Content-Length", strconv.FormatInt(m.Size, 10))
		hd.Set("ETag", `"`+m.Digest+`"`)
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		body, err := eng.ReadManifest(r.Context(), m)
		if err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	case http.MethodPut:
		limit := eng.MaxManifestBytes()
		body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
		if err != nil {
			writeError(w, bodyFailed(r, err, ociregistry.CodeManifestInvalid))
			return
		}
		res, err := eng.PutManifest(r.Context(), rt.name, rt.ref, r.Header.Get("Content-Type"), body)
		if err != nil {
			writeError(w, err)
			return
		}
		hd := w.Header()
		hd.Set("Location", "/v2/"+rt.name+"/manifests/"+res.Digest)
		hd.Set("Docker-Content-Digest", res.Digest)
		if res.Subject != "" {
			hd.Set("OCI-Subject", res.Subject)
		}
		hd.Set("Content-Length", "0")
		w.WriteHeader(http.StatusCreated)
	case http.MethodDelete:
		if err := eng.DeleteManifest(r.Context(), rt.name, rt.ref); err != nil {
			writeError(w, err)
			return
		}
		accepted202(w)
	default:
		methodNotAllowed(w)
	}
}

// accepted202 answers a removal: the spec's 202 with no body.
func accepted202(w http.ResponseWriter) {
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusAccepted)
}

func (h *handler) blob(w http.ResponseWriter, r *http.Request, eng *ociregistry.Engine, rt route) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		b, err := eng.StatBlob(r.Context(), rt.name, rt.ref)
		if err != nil {
			writeError(w, err)
			return
		}
		hd := w.Header()
		hd.Set("Docker-Content-Digest", b.Digest)
		if r.Method == http.MethodGet && h.redirect != nil {
			if url, ok := h.redirect(r, b); ok {
				hd.Set("Location", url)
				hd.Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusTemporaryRedirect)
				return
			}
		}
		hd.Set("Content-Type", "application/octet-stream")
		hd.Set("ETag", `"`+b.Digest+`"`)
		hd.Set("Accept-Ranges", "bytes")
		start, length, status := int64(0), b.Size, http.StatusOK
		if spec := r.Header.Get("Range"); spec != "" {
			s, n, ok, satisfiable := byterange.Parse(spec, b.Size)
			switch {
			case ok && !satisfiable:
				hd.Set("Content-Range", "bytes */"+strconv.FormatInt(b.Size, 10))
				writeError(w, &ociregistry.Error{Status: http.StatusRequestedRangeNotSatisfiable, Code: ociregistry.CodeRangeInvalid, Message: "range not satisfiable"})
				return
			case ok:
				start, length, status = s, n, http.StatusPartialContent
				hd.Set("Content-Range", "bytes "+strconv.FormatInt(s, 10)+"-"+strconv.FormatInt(s+n-1, 10)+"/"+strconv.FormatInt(b.Size, 10))
			}
		}
		hd.Set("Content-Length", strconv.FormatInt(length, 10))
		if r.Method == http.MethodHead {
			w.WriteHeader(status)
			return
		}
		rc, err := eng.OpenBlob(r.Context(), b, start, length)
		if err != nil {
			writeError(w, err)
			return
		}
		defer func() { _ = rc.Close() }()
		w.WriteHeader(status)
		_, _ = io.Copy(w, rc)
	case http.MethodDelete:
		if err := eng.DeleteBlob(r.Context(), rt.name, rt.ref); err != nil {
			writeError(w, err)
			return
		}
		accepted202(w)
	default:
		methodNotAllowed(w)
	}
}

func (h *handler) uploadStart(w http.ResponseWriter, r *http.Request, eng *ociregistry.Engine, rt route) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	q := r.URL.Query()
	if mount := q.Get("mount"); mount != "" {
		b, ok, err := eng.MountBlob(r.Context(), rt.name, mount, q.Get("from"))
		if err != nil {
			writeError(w, err)
			return
		}
		if ok {
			created(w, blobPath(rt.name, b.Digest), b.Digest)
			return
		}
	}
	if digest := q.Get("digest"); digest != "" {
		b, err := eng.PutBlob(r.Context(), rt.name, digest, r.Body)
		if err != nil {
			writeError(w, bodyFailed(r, err, ociregistry.CodeBlobUploadInvalid))
			return
		}
		created(w, blobPath(rt.name, b.Digest), b.Digest)
		return
	}
	u, err := eng.StartUpload(r.Context(), rt.name)
	if err != nil {
		writeError(w, err)
		return
	}
	accepted(w, rt.name, u)
}

func created(w http.ResponseWriter, location, digest string) {
	hd := w.Header()
	hd.Set("Location", location)
	hd.Set("Docker-Content-Digest", digest)
	hd.Set("Content-Length", "0")
	w.WriteHeader(http.StatusCreated)
}

func uploadRange(offset int64) string {
	if offset == 0 {
		return "0-0"
	}
	return "0-" + strconv.FormatInt(offset-1, 10)
}

// accepted answers a started or extended upload with where to send the next chunk.
func accepted(w http.ResponseWriter, name string, u ociregistry.Upload) {
	hd := w.Header()
	hd.Set("Location", "/v2/"+name+"/blobs/uploads/"+u.ID)
	hd.Set("Range", uploadRange(u.Offset))
	hd.Set("Docker-Upload-UUID", u.ID)
	hd.Set("Content-Length", "0")
	w.WriteHeader(http.StatusAccepted)
}

// parseContentRange reads the start of an upload chunk's Content-Range, which
// the spec writes as "<start>-<end>" and some clients prefix with "bytes ".
func parseContentRange(v string) (int64, bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "bytes ")
	first, _, found := strings.Cut(v, "-")
	if !found {
		return 0, false
	}
	s, err := strconv.ParseInt(first, 10, 64)
	return s, err == nil && s >= 0
}

func (h *handler) upload(w http.ResponseWriter, r *http.Request, eng *ociregistry.Engine, rt route) {
	switch r.Method {
	case http.MethodPatch:
		start := int64(-1)
		if cr := r.Header.Get("Content-Range"); cr != "" {
			s, ok := parseContentRange(cr)
			if !ok {
				writeError(w, &ociregistry.Error{Status: http.StatusBadRequest, Code: ociregistry.CodeBlobUploadInvalid, Message: "invalid Content-Range"})
				return
			}
			start = s
		}
		u, err := eng.AppendUpload(r.Context(), rt.name, rt.ref, r.Body, start)
		if err != nil {
			writeError(w, bodyFailed(r, err, ociregistry.CodeBlobUploadInvalid))
			return
		}
		accepted(w, rt.name, u)
	case http.MethodPut:
		digest := r.URL.Query().Get("digest")
		if digest == "" {
			writeError(w, &ociregistry.Error{Status: http.StatusBadRequest, Code: ociregistry.CodeDigestInvalid, Message: "the digest query parameter is required"})
			return
		}
		b, err := eng.FinishUpload(r.Context(), rt.name, rt.ref, digest, r.Body)
		if err != nil {
			writeError(w, bodyFailed(r, err, ociregistry.CodeBlobUploadInvalid))
			return
		}
		created(w, blobPath(rt.name, b.Digest), b.Digest)
	case http.MethodGet:
		u, err := eng.UploadStatus(r.Context(), rt.name, rt.ref)
		if err != nil {
			writeError(w, err)
			return
		}
		hd := w.Header()
		hd.Set("Location", "/v2/"+rt.name+"/blobs/uploads/"+u.ID)
		hd.Set("Range", uploadRange(u.Offset))
		hd.Set("Docker-Upload-UUID", u.ID)
		w.WriteHeader(http.StatusNoContent)
	case http.MethodDelete:
		if err := eng.CancelUpload(r.Context(), rt.name, rt.ref); err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		methodNotAllowed(w)
	}
}

func (h *handler) tags(w http.ResponseWriter, r *http.Request, eng *ociregistry.Engine, rt route) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	n := -1
	if v := r.URL.Query().Get("n"); v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil || parsed < 0 {
			writeError(w, &ociregistry.Error{Status: http.StatusBadRequest, Code: ociregistry.CodePaginationInvalid, Message: "n must be a non-negative integer"})
			return
		}
		n = parsed
	}
	page, err := eng.Tags(r.Context(), rt.name, r.URL.Query().Get("last"), n)
	if err != nil {
		writeError(w, err)
		return
	}
	if page.Next != "" {
		size := n
		if size < 0 {
			size = ociregistry.DefaultTagPage
		}
		size = min(size, ociregistry.MaxTagPage)
		next := url.Values{"last": {page.Next}, "n": {strconv.Itoa(size)}}
		w.Header().Set("Link", "</v2/"+rt.name+"/tags/list?"+next.Encode()+`>; rel="next"`)
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": rt.name, "tags": page.Tags})
}

func (h *handler) referrers(w http.ResponseWriter, r *http.Request, eng *ociregistry.Engine, rt route) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	query := r.URL.Query()
	filter := query.Get("artifactType")
	list, err := eng.Referrers(r.Context(), rt.name, rt.ref, filter, query.Get("last"))
	if err != nil {
		writeError(w, err)
		return
	}
	if filter != "" {
		w.Header().Set("OCI-Filters-Applied", "artifactType")
	}
	// The spec lets a registry page referrers, with the next page's URL in
	// Link; its query is the registry's own.
	if list.Next != "" {
		next := url.Values{"last": {list.Next}}
		if filter != "" {
			next.Set("artifactType", filter)
		}
		w.Header().Set("Link", "</v2/"+rt.name+"/referrers/"+rt.ref+"?"+next.Encode()+`>; rel="next"`)
	}
	w.Header().Set("Content-Type", ociregistry.MediaTypeOCIIndex)
	body, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": ociregistry.MediaTypeOCIIndex, "manifests": list.Referrers})
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	body, _ := json.Marshal(v)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Detail  any    `json:"detail,omitempty"`
}

// bodyFailed is err, or a 400 with code when err ended a write whose request
// was cancelled under it: its body stopped arriving and the read deadline
// passed, or the client went away. Neither is the registry's failure. Behind
// kurra's API engines a stalled body's status is answered as 408.
func bodyFailed(r *http.Request, err error, code string) error {
	if _, ok := ociregistry.AsError(err); ok || r.Context().Err() == nil {
		return err
	}
	return &ociregistry.Error{Status: http.StatusBadRequest, Code: code, Message: "the request body was not received in full"}
}

// writeError renders err as the spec's {"errors": [...]} body. Errors that are
// not registry errors are logged and reported as an opaque 500.
func writeError(w http.ResponseWriter, err error) {
	var re *ociregistry.Error
	if !errors.As(err, &re) {
		slog.Error("oci registry request failed", "error", err)
		re = &ociregistry.Error{Status: http.StatusInternalServerError, Code: "UNKNOWN", Message: "internal error"}
	}
	if re.HasOffset {
		w.Header().Set("Range", uploadRange(re.Offset))
	}
	writeJSON(w, re.Status, map[string]any{"errors": []errorBody{{Code: re.Code, Message: re.Message, Detail: re.Detail}}})
}
