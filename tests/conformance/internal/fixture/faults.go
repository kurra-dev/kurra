package fixture

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"time"
)

// Rule injects a fault into requests whose path matches Path.
//
// Fault is one of:
//
//	status:<code>   answer with that status (429 and 503 add Retry-After: Delay
//	                in seconds, at least 1)
//	reset           close the connection with a TCP RST
//	timeout         accept the request and never answer (until Delay, if set)
//	slow            wait Delay (default 2s), then answer normally
//	truncate        send half of the body, then drop the connection
//	corrupt         flip a byte in the middle of the body, same length
//	badjson         answer 200 with a syntactically invalid JSON body
//	redirect:<url>  answer 302 to url
type Rule struct {
	Path  string        `json:"path"`            // glob: * within a segment, ** across segments
	Fault string        `json:"fault"`           // see above
	Count int           `json:"count,omitempty"` // applications before the rule expires; 0 = unlimited
	Delay time.Duration `json:"delay,omitempty"`
}

// ValidFault reports whether fault is a recognised fault string.
func ValidFault(fault string) error {
	switch {
	case fault == "reset", fault == "timeout", fault == "slow", fault == "truncate",
		fault == "corrupt", fault == "badjson":
		return nil
	case strings.HasPrefix(fault, "status:"):
		code, err := strconv.Atoi(strings.TrimPrefix(fault, "status:"))
		if err != nil || code < 100 || code > 599 {
			return fmt.Errorf("fixture: bad status in fault %q", fault)
		}
		return nil
	case strings.HasPrefix(fault, "redirect:") && len(fault) > len("redirect:"):
		return nil
	}
	return fmt.Errorf("fixture: unknown fault %q", fault)
}

// apply serves the request under rule, calling next for faults that wrap the
// real answer.
func apply(rule Rule, w http.ResponseWriter, r *http.Request, next http.Handler) {
	f := rule.Fault
	switch {
	case strings.HasPrefix(f, "status:"):
		code, _ := strconv.Atoi(strings.TrimPrefix(f, "status:"))
		if code == http.StatusTooManyRequests || code == http.StatusServiceUnavailable {
			// Delay, when set, is how long the upstream asks to be left alone.
			w.Header().Set("Retry-After", strconv.Itoa(max(1, int(rule.Delay.Seconds()))))
		}
		http.Error(w, "fixture fault: "+f, code)
	case f == "reset":
		reset(w)
	case f == "timeout":
		d := rule.Delay
		if d <= 0 {
			d = 5 * time.Minute
		}
		select {
		case <-time.After(d):
		case <-r.Context().Done():
		}
	case f == "slow":
		d := rule.Delay
		if d <= 0 {
			d = 2 * time.Second
		}
		select {
		case <-time.After(d):
		case <-r.Context().Done():
			return
		}
		next.ServeHTTP(w, r)
	case f == "truncate":
		truncate(w, r, next)
	case f == "corrupt":
		corrupt(w, r, next)
	case f == "badjson":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name": "broken", "versions": {`))
	case strings.HasPrefix(f, "redirect:"):
		http.Redirect(w, r, strings.TrimPrefix(f, "redirect:"), http.StatusFound)
	default:
		http.Error(w, "fixture: unknown fault "+f, http.StatusInternalServerError)
	}
}

func reset(w http.ResponseWriter) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetLinger(0)
	}
	_ = conn.Close()
}

func capture(next http.Handler, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	next.ServeHTTP(rec, r)
	return rec
}

func copyHeaders(w http.ResponseWriter, rec *httptest.ResponseRecorder) {
	for k, v := range rec.Header() {
		w.Header()[k] = v
	}
}

func truncate(w http.ResponseWriter, r *http.Request, next http.Handler) {
	rec := capture(next, r)
	body := rec.Body.Bytes()
	copyHeaders(w, rec)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(rec.Code)
	_, _ = w.Write(body[:len(body)/2])
	rc := http.NewResponseController(w)
	_ = rc.Flush()
	reset(w)
}

func corrupt(w http.ResponseWriter, r *http.Request, next http.Handler) {
	rec := capture(next, r)
	body := bytes.Clone(rec.Body.Bytes())
	if len(body) > 0 {
		body[len(body)/2] ^= 0xff
	}
	copyHeaders(w, rec)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(rec.Code)
	_, _ = w.Write(body)
}
