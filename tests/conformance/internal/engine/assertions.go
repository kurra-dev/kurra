package engine

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

// fail reports an assertion failure with Expected/Actual blocks and the
// run's evidence, then stops the scenario.
func fail(t T, r *Run, expected, actual string) {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "\nExpected:\n%s\n\nActual:\n%s", indent(expected), indent(actual))
	if r != nil {
		fmt.Fprintf(&b, "\n\n%s", r.Describe())
	}
	t.Errorf("%s", b.String())
	t.FailNow()
}

// RequireSuccess requires exit code 0.
func RequireSuccess(t T, r *Run) {
	t.Helper()
	if r.Exec.ExitCode != 0 {
		fail(t, r, "client exits 0", fmt.Sprintf("exit code %d", r.Exec.ExitCode))
	}
}

// RequireFailure requires a non-zero exit code.
func RequireFailure(t T, r *Run) {
	t.Helper()
	if r.Exec.ExitCode == 0 {
		fail(t, r, "client fails (non-zero exit)", "client exited 0")
	}
}

// RequireExitCode requires exactly code.
func RequireExitCode(t T, r *Run, code int) {
	t.Helper()
	if r.Exec.ExitCode != code {
		fail(t, r, fmt.Sprintf("exit code %d", code), fmt.Sprintf("exit code %d", r.Exec.ExitCode))
	}
}

// RequireOutputContains requires s in stdout or stderr.
func RequireOutputContains(t T, r *Run, s string) {
	t.Helper()
	if !strings.Contains(r.Exec.Stdout+r.Exec.Stderr, s) {
		fail(t, r, fmt.Sprintf("client output contains %q", s), "not found in stdout/stderr")
	}
}

// RequireProxyRequest requires at least one client request to the proxy
// matching m.
func RequireProxyRequest(t T, r *Run, m trace.Matcher) {
	t.Helper()
	if len(trace.Find(r.Proxy, m)) == 0 {
		fail(t, r, "proxy request "+m.String(), "no matching proxy request")
	}
}

// RequireNoProxyRequest requires that no client request matches m.
func RequireNoProxyRequest(t T, r *Run, m trace.Matcher) {
	t.Helper()
	if got := trace.Find(r.Proxy, m); len(got) > 0 {
		fail(t, r, "no proxy request matching "+m.String(), "found:\n"+trace.Format(got))
	}
}

// RequireCacheHit requires a proxy request matching m served from cache. The
// matcher's own cache constraint, if any, is overridden.
func RequireCacheHit(t T, r *Run, m trace.Matcher) {
	t.Helper()
	requireCache(t, r, m, "HIT")
}

// RequireCacheMiss requires a proxy request matching m that missed the cache.
func RequireCacheMiss(t T, r *Run, m trace.Matcher) {
	t.Helper()
	requireCache(t, r, m, "MISS")
}

func requireCache(t T, r *Run, m trace.Matcher, status string) {
	t.Helper()
	if len(trace.Find(r.Proxy, m.Cache(status))) > 0 {
		return
	}
	got := trace.Find(r.Proxy, trace.Matcher(m).Cache(""))
	actual := "no proxy request for that path"
	if len(got) > 0 {
		actual = "proxy requests:\n" + trace.Format(got)
	}
	fail(t, r, fmt.Sprintf("%s cache=%s", m.String(), status), actual)
}

// RequireUpstreamRequest requires an upstream request matching m.
func RequireUpstreamRequest(t T, r *Run, m trace.Matcher) {
	t.Helper()
	if len(trace.Find(r.Upstream, m)) == 0 {
		fail(t, r, "upstream request "+m.String(), "no matching upstream request")
	}
}

// RequireNoUpstreamRequest requires that nothing matching m reached the
// upstream. With no matcher, it requires the upstream to see nothing at all.
func RequireNoUpstreamRequest(t T, r *Run, ms ...trace.Matcher) {
	t.Helper()
	if len(ms) == 0 {
		if len(r.Upstream) > 0 {
			fail(t, r, "no upstream requests", "upstream saw:\n"+trace.Format(r.Upstream))
		}
		return
	}
	for _, m := range ms {
		if got := trace.Find(r.Upstream, m); len(got) > 0 {
			fail(t, r, "no upstream request matching "+m.String(), "found:\n"+trace.Format(got))
		}
	}
}

// RequireStorageRequest requires a request to the object store matching m: a
// client following a presigned redirect.
func RequireStorageRequest(t T, r *Run, m trace.Matcher) {
	t.Helper()
	if len(trace.Find(r.Storage, m)) == 0 {
		fail(t, r, "storage request "+m.String(), "no matching storage request")
	}
}

// RequireNoStorageRequest requires that the client never contacted the
// object store: everything came through the proxy.
func RequireNoStorageRequest(t T, r *Run) {
	t.Helper()
	if len(r.Storage) > 0 {
		fail(t, r, "no requests to the object store", "storage saw:\n"+trace.Format(r.Storage))
	}
}

// RequireHTTPStatus requires the final status of a Ctx.HTTP run.
func RequireHTTPStatus(t T, r *Run, want int) {
	t.Helper()
	got := 0
	if r.HTTP != nil {
		got = r.HTTP.Status
	}
	if got != want {
		fail(t, r, fmt.Sprintf("HTTP status %d", want), fmt.Sprintf("HTTP status %d", got))
	}
}

// RequireHeader requires a response header of a Ctx.HTTP run to equal want.
func RequireHeader(t T, r *Run, name, want string) {
	t.Helper()
	got := ""
	if r.HTTP != nil {
		got = r.HTTP.Header(name)
	}
	if got != want {
		fail(t, r, fmt.Sprintf("header %s: %q", name, want), fmt.Sprintf("header %s: %q", name, got))
	}
}

// RequireBodyContains requires a captured HTTP response body to contain s.
func RequireBodyContains(t T, r *Run, s string) {
	t.Helper()
	body := ""
	if r.HTTP != nil {
		body = r.HTTP.Body
	}
	if !strings.Contains(body, s) {
		fail(t, r, fmt.Sprintf("response body contains %q", s), "body: "+tail(body, 300))
	}
}

// RequireBodyNotContains requires a captured HTTP response body not to
// contain s.
func RequireBodyNotContains(t T, r *Run, s string) {
	t.Helper()
	if r.HTTP != nil && strings.Contains(r.HTTP.Body, s) {
		fail(t, r, fmt.Sprintf("response body without %q", s), "body: "+tail(r.HTTP.Body, 400))
	}
}

// RequireRequestCount requires exactly n proxy requests matching m.
func RequireRequestCount(t T, r *Run, m trace.Matcher, n int) {
	t.Helper()
	if got := trace.Find(r.Proxy, m); len(got) != n {
		fail(t, r, fmt.Sprintf("%d proxy request(s) matching %s", n, m), fmt.Sprintf("%d:\n%s", len(got), trace.Format(got)))
	}
}

// RequireRetried requires the client to have asked the proxy for the same
// thing more than once: it treated the answer as transient.
func RequireRetried(t T, r *Run, m trace.Matcher) {
	t.Helper()
	if got := answered(r, trace.Find(r.Proxy, m)); len(got) < 2 {
		fail(t, r, "the client retries "+m.String(), fmt.Sprintf("%d request(s):\n%s", len(got), trace.Format(got)))
	}
}

// RequireNotRetried requires the client to have asked for it exactly once: it
// took the answer as final.
func RequireNotRetried(t T, r *Run, m trace.Matcher) {
	t.Helper()
	if got := answered(r, trace.Find(r.Proxy, m)); len(got) != 1 {
		fail(t, r, "the client asks once for "+m.String(), fmt.Sprintf("%d request(s):\n%s", len(got), trace.Format(got)))
	}
}

// answered leaves out the requests kurra answered 401 to a client that sends
// its credentials only after being challenged: it asks for every URL twice,
// and that is not a retry.
func answered(r *Run, events []trace.Event) []trace.Event {
	if !r.challenges {
		return events
	}
	var out []trace.Event
	for _, e := range events {
		if e.Status != http.StatusUnauthorized {
			out = append(out, e)
		}
	}
	return out
}

// RequireUpstreamCount requires exactly n upstream requests matching m.
func RequireUpstreamCount(t T, r *Run, m trace.Matcher, n int) {
	t.Helper()
	if got := trace.Find(r.Upstream, m); len(got) != n {
		fail(t, r, fmt.Sprintf("%d upstream request(s) matching %s", n, m), fmt.Sprintf("%d:\n%s", len(got), trace.Format(got)))
	}
}

// RequireRequestOrder requires the proxy requests to contain a match for each
// matcher in the given relative order. Clients may interleave other requests;
// use only where the protocol fixes the order.
func RequireRequestOrder(t T, r *Run, ms ...trace.Matcher) {
	t.Helper()
	if i, ok := trace.InOrder(r.Proxy, ms...); !ok {
		fail(t, r, "proxy requests in order, starting with:\n"+matcherList(ms), fmt.Sprintf("no match for step %d (%s) after its predecessor", i+1, ms[i]))
	}
}

func matcherList(ms []trace.Matcher) string {
	lines := make([]string, len(ms))
	for i, m := range ms {
		lines[i] = fmt.Sprintf("%d. %s", i+1, m)
	}
	return strings.Join(lines, "\n")
}

// RequireNoDirectInternetAccess requires that no run reached the canary,
// i.e. no client tried a real registry hostname.
func RequireNoDirectInternetAccess(t T, c *Ctx) {
	t.Helper()
	var direct []trace.Event
	for _, r := range c.runs {
		direct = append(direct, r.Canary...)
	}
	// Anything the canary saw during probes outside a Run counts too.
	if all := c.Stack.Trace.Events(trace.SourceCanary); len(all) > len(direct) {
		direct = all
	}
	if len(direct) > 0 {
		fail(t, nil, "no direct access to real upstream hostnames", "client reached:\n"+trace.Format(direct))
	}
}

// RequireNoCredentialLeak requires that no registered secret reached the
// upstream or the canary. The fixture watches for the tokens in use.
func RequireNoCredentialLeak(t T, c *Ctx) {
	t.Helper()
	var leaked []trace.Event
	for _, src := range []trace.Source{trace.SourceUpstream, trace.SourceCanary, trace.SourceStorage} {
		for _, e := range c.Stack.Trace.Events(src) {
			if e.Leak {
				leaked = append(leaked, e)
			}
		}
	}
	if len(leaked) > 0 {
		fail(t, nil, "kurra credentials sent only to the proxy", "credential reached a non-proxy host:\n"+trace.Format(leaked))
	}
}

// RequirePresence requires ref to look like want on the client's disk.
func RequirePresence(t T, c *Ctx, ref Ref, want Presence) {
	t.Helper()
	if got := c.Presence(ref); got != want {
		fail(t, nil, fmt.Sprintf("%s is %s on disk", ref.Spec, want), fmt.Sprintf("%s is %s", ref.Spec, got))
	}
}

// RequireNoPartialInstall requires ref to be fully installed or absent,
// never half-written.
func RequireNoPartialInstall(t T, c *Ctx, ref Ref) {
	t.Helper()
	if got := c.Presence(ref); got == Partial {
		fail(t, nil, fmt.Sprintf("%s absent or intact", ref.Spec), fmt.Sprintf("%s is %s", ref.Spec, got))
	}
}
