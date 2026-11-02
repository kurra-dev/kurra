// Package fakeup is a fake upstream for kurra's end-to-end validation: OCI
// registries (one of them Docker Hub-like, with pull limits) and an npm
// registry as virtual hosts, chosen by the Host header's first label, with
// faults switchable at runtime and per-second series of what reached it, per
// host and per credential.
package fakeup

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Server serves the upstream hosts and the admin API.
type Server struct {
	State      *State
	Rec        *Recorder
	Now        func() time.Time
	ResultsDir string
	// CloseIdle closes the upstream listener's idle connections.
	CloseIdle func()
}

// New returns a server with the given hosts.
func New(hosts map[string]HostConfig, resultsDir string) *Server {
	return &Server{State: NewState(time.Now, hosts), Rec: NewRecorder(time.Now), Now: time.Now, ResultsDir: resultsDir}
}

// DefaultHosts are the hosts a server starts with: two OCI registries, a
// Docker Hub-like one and an npm registry.
func DefaultHosts() map[string]HostConfig {
	return map[string]HostConfig{
		"oci-a": {Kind: "oci"},
		"oci-b": {Kind: "oci"},
		"hub":   {Kind: "oci", RateLimit: &RateLimit{Limit: 100, WindowS: 21600}},
		"npm":   {Kind: "npm"},
	}
}

func hostLabel(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	if i := strings.IndexByte(h, '.'); i >= 0 {
		h = h[:i]
	}
	return strings.ToLower(h)
}

func sourceOf(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// ServeHTTP serves the upstream hosts.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := hostLabel(r.Host)
	hs, ok := s.State.host(host)
	if !ok {
		http.Error(w, "unknown host "+host, http.StatusNotFound)
		return
	}
	s.Rec.Arrival(host, sourceOf(r))
	s.State.mu.Lock()
	kind := hs.cfg.Kind
	s.State.mu.Unlock()
	if kind == "npm" {
		s.serveNpm(w, r, host)
		return
	}
	s.serveOCI(w, r, host)
}

// request is one request's resolved facts.
type request struct {
	host, identity, class, source string
	rule                          *Rule
	cfg                           HostConfig
}

// begin records a request's arrival under its identity and class, notes it
// if the identity was told to wait, and applies the matched rule's header
// delay, refusal or black hole. It returns false when the rule answered.
func (s *Server) begin(w http.ResponseWriter, r *http.Request, rq *request) (done func(), proceed bool) {
	rq.rule, rq.cfg = s.State.match(rq.host, rq.identity, rq.class)
	s.Rec.Count(rq.host, rq.identity, rq.class, 1)
	if rq.class != ClassToken && rq.class != ClassPing {
		s.Rec.Call(rq.host, rq.source)
	}
	since, remain, waiting, watched := s.State.whileWaiting(rq.host, rq.identity)
	switch {
	case waiting:
		s.Rec.Count(rq.host, rq.identity, "while_waiting", 1)
		s.State.event(Event{T: s.Now().UnixMilli(), Host: rq.host, Identity: rq.identity, Source: rq.source, Kind: "while_waiting", Class: rq.class, SinceMS: since.Milliseconds(), RemainMS: remain.Milliseconds()})
	case watched:
		s.State.event(Event{T: s.Now().UnixMilli(), Host: rq.host, Identity: rq.identity, Source: rq.source, Kind: "arrival", Class: rq.class})
	}
	done = s.Rec.OpenFrom(rq.host, rq.identity, rq.source, groupOf(rq.class))
	delay := rq.cfg.HeaderDelayMS
	if rq.class == ClassToken || rq.class == ClassPing {
		delay = 0
	}
	if rq.rule != nil && rq.rule.HeaderDelayMS != nil {
		delay = *rq.rule.HeaderDelayMS
	}
	if delay > 0 && !sleepCtx(r.Context(), time.Duration(delay)*time.Millisecond) {
		return done, false
	}
	rule := rq.rule
	if rule == nil {
		return done, true
	}
	switch rule.Blackhole {
	case "before_headers":
		s.Rec.Count(rq.host, rq.identity, "blackholed", 1)
		s.State.event(Event{T: s.Now().UnixMilli(), Host: rq.host, Identity: rq.identity, Source: rq.source, Kind: "blackhole", Class: rq.class})
		hold := time.Duration(rule.HoldS) * time.Second
		if hold <= 0 {
			hold = 900 * time.Second
		}
		sleepCtx(r.Context(), hold)
		done()
		panic(http.ErrAbortHandler)
	case "after_headers":
		s.Rec.Count(rq.host, rq.identity, "stalled", 1)
		s.State.event(Event{T: s.Now().UnixMilli(), Host: rq.host, Identity: rq.identity, Source: rq.source, Kind: "stall", Class: rq.class})
	}
	if rule.Status != 0 {
		s.refuse(w, rq, rule.Status, rule.RetryAfterS, "fault rule")
		return done, false
	}
	return done, true
}

func (s *Server) refuse(w http.ResponseWriter, rq *request, status, retryAfter int, why string) {
	if retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	}
	s.Rec.Count(rq.host, rq.identity, "s"+strconv.Itoa(status), 1)
	if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
		s.State.toldToWait(rq.host, rq.identity, time.Duration(retryAfter)*time.Second)
		s.State.event(Event{T: s.Now().UnixMilli(), Host: rq.host, Identity: rq.identity, Source: rq.source, Kind: "sent_" + strconv.Itoa(status), Class: rq.class, RetryAfterS: retryAfter})
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	code := "UNAVAILABLE"
	if status == http.StatusTooManyRequests {
		code = "TOOMANYREQUESTS"
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]string{{"code": code, "message": why}}})
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// pacedWriter paces a body at a byte rate and, when stallAfter is set,
// stops sending after that many bytes until the client leaves.
type pacedWriter struct {
	http.ResponseWriter
	ctx        context.Context
	rate       int64
	stallAfter int64 // -1: never
	start      time.Time
	n          int64
	onFirst    func()
}

func (p *pacedWriter) WriteHeader(code int) {
	p.ResponseWriter.WriteHeader(code)
	if f, ok := p.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
	p.start = time.Now()
}

func (p *pacedWriter) Write(b []byte) (int, error) {
	if p.start.IsZero() {
		p.start = time.Now()
	}
	chunk := 64 << 10
	if p.rate > 0 {
		chunk = int(min(max(p.rate/20, 8<<10), 256<<10))
	}
	written := 0
	for len(b) > 0 {
		if p.stallAfter >= 0 && p.n >= p.stallAfter {
			if f, ok := p.ResponseWriter.(http.Flusher); ok {
				f.Flush()
			}
			<-p.ctx.Done()
			return written, p.ctx.Err()
		}
		c := min(len(b), chunk)
		if p.stallAfter >= 0 {
			c = int(min(int64(c), p.stallAfter-p.n))
		}
		if p.rate > 0 {
			due := p.start.Add(time.Duration(float64(p.n) / float64(p.rate) * float64(time.Second)))
			if d := time.Until(due); d > 0 && !sleepCtx(p.ctx, d) {
				return written, p.ctx.Err()
			}
		}
		m, err := p.ResponseWriter.Write(b[:c])
		if p.n == 0 && m > 0 && p.onFirst != nil {
			p.onFirst()
		}
		p.n += int64(m)
		written += m
		b = b[m:]
		if err != nil {
			return written, err
		}
	}
	return written, nil
}

func (s *Server) paced(w http.ResponseWriter, r *http.Request, rq *request, onFirst func()) *pacedWriter {
	pw := &pacedWriter{ResponseWriter: w, ctx: r.Context(), rate: rq.cfg.ByteRate, stallAfter: -1, onFirst: onFirst}
	if rq.rule != nil {
		if rq.rule.ByteRate != nil {
			pw.rate = *rq.rule.ByteRate
		}
		if rq.rule.Blackhole == "after_headers" {
			pw.stallAfter = rq.rule.StallAfterBytes
		}
	}
	return pw
}

// --- OCI ---------------------------------------------------------------

func (s *Server) challenge(w http.ResponseWriter, r *http.Request, rq *request, scope string) {
	s.Rec.Count(rq.host, rq.identity, "unauth", 1)
	realm := "http://" + r.Host + "/token"
	v := fmt.Sprintf(`Bearer realm=%q,service="fakeup"`, realm)
	if scope != "" {
		v += fmt.Sprintf(",scope=%q", scope)
	}
	w.Header().Set("WWW-Authenticate", v)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"errors":[{"code":"UNAUTHORIZED","message":"authentication required"}]}`))
}

func (s *Server) anonIdentity(rl *RateLimit, source string) string {
	if rl != nil && rl.AnonKey == "ip" {
		return "anon:" + source
	}
	return "anon"
}

func basicUser(r *http.Request) (string, bool) {
	user, _, ok := r.BasicAuth()
	return user, ok && user != ""
}

func (s *Server) serveToken(w http.ResponseWriter, r *http.Request, host, source string) {
	_, cfg := s.State.match(host, "", ClassToken)
	identity, ok := basicUser(r)
	if !ok {
		identity = s.anonIdentity(cfg.RateLimit, source)
	}
	rq := &request{host: host, identity: identity, class: ClassToken, source: source}
	done, proceed := s.begin(w, r, rq)
	defer done()
	if !proceed {
		return
	}
	life := rq.cfg.TokenExpiresIn
	if life <= 0 {
		life = 300
	}
	tok := s.State.IssueToken(host, identity, time.Duration(life)*time.Second)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"token": tok, "access_token": tok, "expires_in": life, "issued_at": s.Now().UTC().Format(time.RFC3339)})
}

// ociPath splits /v2/<name>/<kind>/<ref>.
func ociPath(p string) (name, kind, ref string, ok bool) {
	rest, found := strings.CutPrefix(p, "/v2/")
	if !found {
		return "", "", "", false
	}
	if n, found := strings.CutSuffix(rest, "/tags/list"); found {
		return n, "tags", "", n != ""
	}
	for _, k := range []string{"/manifests/", "/blobs/"} {
		if i := strings.LastIndex(rest, k); i > 0 {
			return rest[:i], strings.Trim(k, "/"), rest[i+len(k):], rest[i+len(k):] != ""
		}
	}
	return "", "", "", false
}

func (s *Server) serveOCI(w http.ResponseWriter, r *http.Request, host string) {
	source := sourceOf(r)
	if r.URL.Path == "/token" {
		s.serveToken(w, r, host, source)
		return
	}
	identity := ""
	if v, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); found {
		identity, _ = s.State.TokenIdentity(host, strings.TrimSpace(v))
	}
	if r.URL.Path == "/v2/" || r.URL.Path == "/v2" {
		rq := &request{host: host, identity: identity, class: ClassPing, source: source}
		if identity == "" {
			s.challenge(w, r, rq, "")
			return
		}
		done, proceed := s.begin(w, r, rq)
		defer done()
		if proceed {
			w.Header().Set("Docker-Distribution-API-Version", "registry/2.0")
			_, _ = w.Write([]byte("{}"))
		}
		return
	}
	name, kind, ref, ok := ociPath(r.URL.Path)
	if !ok || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	head := r.Method == http.MethodHead
	class := ClassTags
	switch {
	case kind == "manifests" && head:
		class = ClassManifestHead
	case kind == "manifests":
		class = ClassManifestGet
	case kind == "blobs" && head:
		class = ClassBlobHead
	case kind == "blobs":
		class = ClassBlobGet
	}
	rq := &request{host: host, identity: identity, class: class, source: source}
	if identity == "" {
		s.challenge(w, r, rq, "repository:"+name+":pull")
		return
	}
	done, proceed := s.begin(w, r, rq)
	defer done()
	if !proceed {
		return
	}
	switch kind {
	case "tags":
		_, tags := s.State.lookupManifest(host, name, "")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"name": name, "tags": tags})
	case "manifests":
		s.serveManifest(w, r, rq, name, ref, head)
	default:
		s.serveBlob(w, r, rq, ref, head)
	}
}

func (s *Server) serveManifest(w http.ResponseWriter, r *http.Request, rq *request, name, ref string, head bool) {
	m, _ := s.State.lookupManifest(rq.host, name, ref)
	if rl := rq.cfg.RateLimit; rl != nil {
		remaining, refuse := s.State.pull(rq.host, rq.identity, *rl, !head && m != nil)
		w.Header().Set("RateLimit-Limit", fmt.Sprintf("%d;w=%d", rl.Limit, rl.WindowS))
		w.Header().Set("RateLimit-Remaining", fmt.Sprintf("%d;w=%d", remaining, rl.WindowS))
		w.Header().Set("Docker-RateLimit-Source", rq.identity)
		if refuse > 0 {
			s.refuse(w, rq, http.StatusTooManyRequests, int((refuse+time.Second-1)/time.Second), "pull limit reached")
			return
		}
	}
	if m == nil {
		s.Rec.Count(rq.host, rq.identity, "not_found", 1)
		s.State.event(Event{T: s.Now().UnixMilli(), Host: rq.host, Identity: rq.identity, Source: rq.source, Kind: "not_found", Class: rq.class, Path: r.URL.Path})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors":[{"code":"MANIFEST_UNKNOWN","message":"manifest unknown"}]}`))
		return
	}
	if head {
		s.State.objectHead(rq.host, m.digest, "manifest")
	} else {
		s.State.objectGet(rq.host, m.digest, "manifest", int64(len(m.body)), rq.identity, rq.source)
	}
	w.Header().Set("Content-Type", m.mediaType)
	w.Header().Set("Docker-Content-Digest", m.digest)
	w.Header().Set("ETag", `"`+m.digest+`"`)
	http.ServeContent(w, r, "", fixedTime, bytes.NewReader(m.body))
}

func (s *Server) serveBlob(w http.ResponseWriter, r *http.Request, rq *request, digest string, head bool) {
	b, raw := s.State.lookupBlob(rq.host, digest)
	if b == nil && raw == nil {
		s.Rec.Count(rq.host, rq.identity, "not_found", 1)
		s.State.event(Event{T: s.Now().UnixMilli(), Host: rq.host, Identity: rq.identity, Source: rq.source, Kind: "not_found", Class: rq.class, Path: r.URL.Path})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors":[{"code":"BLOB_UNKNOWN","message":"blob unknown"}]}`))
		return
	}
	w.Header().Set("Docker-Content-Digest", digest)
	w.Header().Set("Content-Type", "application/octet-stream")
	if raw != nil {
		http.ServeContent(w, r, "", fixedTime, bytes.NewReader(raw))
		return
	}
	if head {
		s.State.objectHead(rq.host, digest, "blob")
		http.ServeContent(w, r, "", fixedTime, b.Reader())
		return
	}
	s.State.objectGet(rq.host, digest, "blob", b.Size, rq.identity, rq.source)
	pw := s.paced(w, r, rq, func() { s.State.objectByte(rq.host, digest, true) })
	http.ServeContent(pw, r, "", fixedTime, b.Reader())
	if pw.n >= b.Size && r.Header.Get("Range") == "" {
		s.State.objectByte(rq.host, digest, false)
	}
	s.Rec.Count(rq.host, rq.identity, "bytes", pw.n)
}

// --- npm ---------------------------------------------------------------

func npmIdentity(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if v, found := strings.CutPrefix(auth, "Bearer "); found {
		return strings.TrimSpace(v)
	}
	if v, found := strings.CutPrefix(auth, "Basic "); found {
		if raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(v)); err == nil {
			user, _, _ := strings.Cut(string(raw), ":")
			if user != "" {
				return user
			}
		}
	}
	return "anon"
}

func (s *Server) serveNpm(w http.ResponseWriter, r *http.Request, host string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	p, err := url.PathUnescape(r.URL.EscapedPath())
	if err != nil {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	p = strings.TrimPrefix(p, "/")
	name, file, isTarball := strings.Cut(p, "/-/")
	class := ClassNpmDoc
	if isTarball {
		class = ClassNpmTarball
	}
	rq := &request{host: host, identity: npmIdentity(r), class: class, source: sourceOf(r)}
	done, proceed := s.begin(w, r, rq)
	defer done()
	if !proceed {
		return
	}
	if name == "" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if !isTarball {
		doc, err := s.State.packument(host, "http://"+r.Host, name, rq.cfg)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		http.ServeContent(w, r, "", fixedTime, bytes.NewReader(doc))
		return
	}
	version, ok := strings.CutPrefix(strings.TrimSuffix(file, ".tgz"), tarballBase(name)+"-")
	if !ok || !contains(npmVersions(name), version) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	padding := npmPadding(name, rq.cfg)
	meta, err := s.State.tarballMeta(host, name, version, padding)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	key := "npm:" + name + "@" + version
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(meta.size, 10))
	if r.Method == http.MethodHead {
		s.State.objectHead(host, key, "npm")
		w.WriteHeader(http.StatusOK)
		return
	}
	s.State.objectGet(host, key, "npm", meta.size, rq.identity, rq.source)
	pw := s.paced(w, r, rq, func() { s.State.objectByte(host, key, true) })
	pw.WriteHeader(http.StatusOK)
	if err := writeTarball(pw, name, version, padding); err == nil && pw.n >= meta.size {
		s.State.objectByte(host, key, false)
	}
	s.Rec.Count(host, rq.identity, "bytes", pw.n)
}
