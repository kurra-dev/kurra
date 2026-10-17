package engine

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
)

// HTTPRequest is a raw request made from inside the client container, for
// checking exactly what kurra answers (status, headers, redirects) without a
// package manager in the way.
type HTTPRequest struct {
	Method string
	// Path is relative to the registry's proxy prefix. URL, when set,
	// replaces it with an absolute URL (such as a redirect's Location).
	Path string
	URL  string
	// Anonymous sends no credentials. Credentials are never sent to an
	// absolute URL either, unless SendToken is set; only registry paths
	// carry the token by default.
	Anonymous bool
	// SendToken sends the client's token to an absolute URL, for probing
	// another registry on the same kurra.
	SendToken bool
	// Follow follows redirects. Off by default, so a redirect is visible.
	Follow bool
	// Body captures the response body (small responses only).
	Body    bool
	Headers map[string]string
	// Data is sent as the request body.
	Data string
}

// HTTPResult is a parsed response.
type HTTPResult struct {
	// Status is the final response's status code, 0 if none arrived.
	Status  int
	Headers map[string]string // lower-case names
	Body    string
	// Locations are the Location headers of each redirect response.
	Locations []string
}

// Header returns a response header by case-insensitive name.
func (h *HTTPResult) Header(name string) string { return h.Headers[strings.ToLower(name)] }

// HTTP makes request from the current client and records what the proxy,
// upstream, storage and canary saw. The registry is always reached with the
// client's CA, so TLS is validated as for a package manager.
func (c *Ctx) HTTP(req HTTPRequest) *Run {
	c.T.Helper()
	if r, ok := c.Adapter.(ArtifactResolver); ok && strings.HasSuffix(req.Path, "*") {
		path, err := r.ResolveArtifact(c, req.Path)
		if err != nil {
			c.T.Errorf("resolve %s: %v", req.Path, err)
			c.T.FailNow()
		}
		req.Path = path
	}
	argv, url := c.curlArgv(req)
	if req.Body {
		argv = append(argv, "-i")
	} else {
		argv = append(argv, "-D", "-", "-o", "/dev/null")
	}
	argv = append(argv, url)

	ref := Ref{Spec: req.Method + " " + url}
	return c.exec("http", ref, func(c *Ctx, s *Session) (ExecResult, *HTTPResult) {
		res := s.Exec(c.Ctx, Command{Argv: argv, Timeout: 90 * time.Second})
		parsed := parseCurl(res.Stdout)
		// The body is not an interesting thing to repeat in diagnostics.
		if req.Body {
			res.Stdout = ""
		}
		return res, parsed
	})
}

// curlArgv is the curl command line for req up to, but not including, how
// the response is printed and the URL.
func (c *Ctx) curlArgv(req HTTPRequest) (argv []string, url string) {
	if req.Method == "" {
		req.Method = "GET"
	}
	url = req.URL
	if url == "" {
		env := c.clientEnv()
		url = env.RegistryURL[:len(env.RegistryURL)-1] + req.Path
	}
	argv = []string{"curl", "-sS", "--max-time", "60", "--cacert", c.clientEnv().CAPath, "-X", req.Method}
	// The name of a registry other than the client's own is not one the client
	// container was given.
	if rest, ok := strings.CutPrefix(url, "https://"); ok {
		host, _, _ := strings.Cut(rest, "/")
		if name, _, _ := strings.Cut(host, ":"); strings.HasSuffix(name, "."+stack.RegistryBaseDomain) {
			argv = append(argv, "--resolve", host+":"+c.Stack.KurraClientIP())
		}
	}
	if req.Follow {
		argv = append(argv, "-L")
	}
	if tok := c.currentToken(); tok != "" && !req.Anonymous && (req.URL == "" || req.SendToken) {
		auth := "Bearer " + tok
		if a, ok := c.Adapter.(HTTPAuthorizer); ok {
			auth = a.Authorization(tok)
		}
		argv = append(argv, "-H", "Authorization: "+auth)
	}
	for k, v := range req.Headers {
		argv = append(argv, "-H", k+": "+v)
	}
	if req.Data != "" {
		argv = append(argv, "-H", "Content-Type: application/json", "--data-binary", req.Data)
	}
	return argv, url
}

// Answer is the status and a response header of one request in a burst.
type Answer struct {
	Status     int
	RetryAfter string
}

// HTTPBurst makes n requests, one straight after another, from a single
// client process and returns each answer in order. It is how a tenant's
// request-rate limit is exercised: separate invocations would be too slow to
// hit it.
func (c *Ctx) HTTPBurst(n int, req HTTPRequest) ([]Answer, *Run) {
	c.T.Helper()
	argv, url := c.curlArgv(req)
	argv = append(argv, "-o", "/dev/null", "-w", `%{http_code} %header{retry-after}\n`, url)
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = shellQuote(a)
	}
	script := fmt.Sprintf("for i in $(seq 1 %d); do %s; done", n, strings.Join(quoted, " "))
	run := c.Shell(script)

	var answers []Answer
	for _, line := range strings.Split(strings.TrimSpace(run.Exec.Stdout), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		status, _ := strconv.Atoi(fields[0])
		a := Answer{Status: status}
		if len(fields) > 1 {
			a.RetryAfter = fields[1]
		}
		answers = append(answers, a)
	}
	return answers, run
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// parseCurl parses curl's header (and optionally body) output.
func parseCurl(out string) *HTTPResult {
	res := &HTTPResult{Headers: map[string]string{}}
	rest := out
	for strings.HasPrefix(rest, "HTTP/") {
		head, tail, found := strings.Cut(rest, "\r\n\r\n")
		if !found {
			head, tail, _ = strings.Cut(rest, "\n\n")
		}
		res.Headers = map[string]string{}
		lines := strings.Split(strings.ReplaceAll(head, "\r\n", "\n"), "\n")
		if f := strings.Fields(lines[0]); len(f) >= 2 {
			res.Status, _ = strconv.Atoi(f[1])
		}
		for _, l := range lines[1:] {
			if k, v, ok := strings.Cut(l, ":"); ok {
				res.Headers[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
			}
		}
		if loc := res.Headers["location"]; loc != "" && res.Status >= 300 && res.Status < 400 {
			res.Locations = append(res.Locations, loc)
		}
		rest = tail
		if res.Status == 100 {
			continue
		}
	}
	res.Body = rest
	if res.Status == 0 {
		return nil
	}
	return res
}
