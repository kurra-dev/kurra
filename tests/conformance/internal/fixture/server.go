// Package fixture is a deterministic upstream registry with fault injection
// and a request log, used as the upstream behind the proxy, as a canary
// standing in for real registry hostnames, and as a logging storage proxy.
package fixture

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/redact"
	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

const controlPrefix = "/__"

// Advisory is a vulnerability the fixture reports for every version of a
// package, in npm's bulk advisory format.
type Advisory struct {
	ID                 int    `json:"id"`
	URL                string `json:"url"`
	Title              string `json:"title"`
	Severity           string `json:"severity"`
	VulnerableVersions string `json:"vulnerable_versions"`
}

// Config is the mutable server configuration, set through the control API.
type Config struct {
	// RequireAuth, when set, makes the protocol handler demand
	// "Authorization: Bearer <value>" (401 otherwise).
	RequireAuth string `json:"require_auth,omitempty"`
	// Watch lists secrets that must never reach this server; a request
	// carrying one in any header is logged with Leak set.
	Watch []string `json:"watch,omitempty"`
	// Advisories are reported by npm's bulk advisory endpoint, by package
	// name.
	Advisories map[string][]Advisory `json:"advisories,omitempty"`
	// Licenses are the SPDX licenses packages declare, by package name: in
	// the registry's own metadata where kurra reads it there, and from the
	// stand-in for deps.dev elsewhere.
	Licenses map[string]string `json:"licenses,omitempty"`
	// Tag is the tag of the scenario in progress, for a protocol that must
	// list the scenario's package names before they are asked for.
	Tag string `json:"tag,omitempty"`
	// IndexSignature is how the repository signs its package index: IndexGood
	// (the key the registry is given) or IndexBad (another key). Empty is the
	// protocol's own default, which is signed for apk and unsigned for rpm.
	IndexSignature string `json:"index_signature,omitempty"`
}

// Values of Config.IndexSignature.
const (
	IndexGood = "good"
	IndexBad  = "bad"
)

type configBinder interface{ bindConfig(func() Config) }

// Server is the fixture HTTP handler.
type Server struct {
	source   trace.Source
	protocol http.Handler

	mu     sync.Mutex
	rules  []Rule
	events []trace.Event
	cfg    Config
}

func newServer(source trace.Source, protocol http.Handler) *Server {
	s := &Server{source: source, protocol: protocol}
	if b, ok := protocol.(configBinder); ok {
		b.bindConfig(s.config)
	}
	return s
}

// NewServer returns an upstream serving protocol.
func NewServer(protocol http.Handler) *Server {
	return newServer(trace.SourceUpstream, withDepsDev(protocol))
}

// NewCanary returns a server that logs and refuses every request: it stands
// in for a real registry hostname the client must never reach.
func NewCanary() *Server {
	return newServer(trace.SourceCanary, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "conformance canary: direct access to a real upstream", http.StatusServiceUnavailable)
	}))
}

// NewStorageProxy returns a server that logs each request and forwards it,
// Host header intact (so presigned signatures stay valid), to target.
func NewStorageProxy(target *url.URL) *Server {
	rp := httputil.NewSingleHostReverseProxy(target)
	director := rp.Director
	rp.Director = func(r *http.Request) {
		host := r.Host
		director(r)
		r.Host = host
	}
	return newServer(trace.SourceStorage, rp)
}

func (s *Server) config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, controlPrefix) {
		s.control(w, r)
		return
	}
	// No keep-alive: a pooled connection to a fixture the proxy has since
	// been cut off from would hang instead of failing fast.
	w.Header().Set("Connection", "close")
	rec := &statusRecorder{ResponseWriter: w}
	rule, fault := s.matchRule(r.URL.Path)
	protocol := s.authenticated(s.protocol)
	if fault {
		apply(rule, rec, r, protocol)
	} else {
		protocol.ServeHTTP(rec, r)
	}
	ev := trace.Event{
		Source:  s.source,
		Method:  r.Method,
		Host:    r.Host,
		Remote:  remoteIP(r),
		Path:    r.URL.Path,
		Query:   redact.Query(r.URL.RawQuery),
		Status:  rec.status,
		Headers: redact.Headers(r.Header),
		At:      time.Now(),
	}
	if fault {
		ev.Fault = rule.Fault
	}
	ev.Leak = s.leaked(r)
	s.mu.Lock()
	s.events = append(s.events, ev)
	s.mu.Unlock()
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) authenticated(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := s.config().RequireAuth
		if want != "" && r.Header.Get("Authorization") != "Bearer "+want {
			w.Header().Set("WWW-Authenticate", `Bearer realm="fixture"`)
			http.Error(w, "fixture: authentication required", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// leaked reports whether a watched secret is in any header or the URL.
func (s *Server) leaked(r *http.Request) bool {
	for _, secret := range s.config().Watch {
		if secret == "" {
			continue
		}
		if strings.Contains(r.URL.String(), secret) {
			return true
		}
		for _, vs := range r.Header {
			for _, v := range vs {
				if strings.Contains(v, secret) {
					return true
				}
			}
		}
	}
	return false
}

// matchRule returns the first live rule for path and consumes one use of it.
func (s *Server) matchRule(path string) (Rule, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.rules {
		r := &s.rules[i]
		if r.Count < 0 || !trace.Req(r.Path).Matches(trace.Event{Path: path}) {
			continue
		}
		rule := *r
		if r.Count > 0 {
			r.Count--
			if r.Count == 0 {
				r.Count = -1 // expired
			}
		}
		return rule, true
	}
	return Rule{}, false
}

func (s *Server) control(w http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + r.URL.Path {
	case "GET /__requests":
		s.mu.Lock()
		out := append([]trace.Event{}, s.events...)
		s.mu.Unlock()
		writeJSON(w, out)
	case "PUT /__rules":
		var rules []Rule
		if err := json.NewDecoder(r.Body).Decode(&rules); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for _, rule := range rules {
			if err := ValidFault(rule.Fault); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		s.mu.Lock()
		s.rules = rules
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case "PUT /__config":
		var cfg Config
		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		s.cfg = cfg
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case "POST /__reset":
		s.mu.Lock()
		s.rules, s.events, s.cfg = nil, nil, Config{}
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case "GET /__ping":
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// statusRecorder remembers the status code written.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the real writer (Hijack, Flush).
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
