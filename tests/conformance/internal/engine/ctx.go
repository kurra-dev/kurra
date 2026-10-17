package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/pki"
	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

// Run is one executed client operation and what was seen on the wire while
// it ran.
type Run struct {
	Op   Op
	Ref  Ref
	Exec ExecResult
	// HTTP is set for runs made with Ctx.HTTP.
	HTTP *HTTPResult
	// Execs holds every client's result for runs made with Ctx.RunMany;
	// Exec is the first one that failed, or the first.
	Execs []ExecResult
	Observed

	prefix string
	// challenges is whether the client asks every URL twice, the first time
	// without credentials, so a 401 from kurra is its challenge, not an answer.
	challenges bool
}

// Describe renders the run for failure messages.
func (r *Run) Describe() string {
	var b strings.Builder
	fmt.Fprintf(&b, "command: %s\nexit code: %d (%s)", strings.Join(r.Exec.Argv, " "), r.Exec.ExitCode, r.Exec.Duration.Round(10*1e6))
	if r.Exec.TimedOut {
		b.WriteString(" [timed out]")
	}
	if r.HTTP != nil {
		fmt.Fprintf(&b, "\nhttp status: %d", r.HTTP.Status)
		for _, l := range r.HTTP.Locations {
			fmt.Fprintf(&b, "\nredirect: %s", l)
		}
	}
	if out := tail(r.Exec.Stdout, 1500); out != "" && r.HTTP == nil {
		fmt.Fprintf(&b, "\nstdout:\n%s", indent(out))
	}
	if out := tail(r.Exec.Stderr, 1500); out != "" {
		fmt.Fprintf(&b, "\nstderr:\n%s", indent(out))
	}
	fmt.Fprintf(&b, "\nproxy requests:\n%s\nupstream requests:\n%s", trace.Format(r.Proxy), trace.Format(r.Upstream))
	if len(r.Storage) > 0 {
		fmt.Fprintf(&b, "\nstorage requests:\n%s", trace.Format(r.Storage))
	}
	if len(r.Egress) > 0 {
		fmt.Fprintf(&b, "\nkurra's own requests to real hostnames:\n%s", trace.Format(r.Egress))
	}
	if len(r.Canary) > 0 {
		fmt.Fprintf(&b, "\nDIRECT (canary) requests:\n%s", trace.Format(r.Canary))
	}
	return b.String()
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return "..." + s[len(s)-n:]
	}
	return s
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(s, "\n", "\n    ")
}

// Ctx is the world one scenario runs in: a stack scope, a registry mirroring
// the fixture, a pull token, and ephemeral client containers.
type Ctx struct {
	T        T
	Ctx      context.Context
	Stack    *stack.Stack
	Scope    *stack.Scope
	Adapter  Adapter
	Spec     ClientSpec
	Registry stack.Registry
	Token    stack.Token

	clientVersion string
	untrustedCA   []byte
	authStyle     AuthStyle
	anonymous     bool
	token         *stack.Token
	session       *Session
	runs          []*Run
	upstream      fixture.Config
	outside       []string
	once          map[string]bool
}

// Tag is the scenario's unique package-name suffix.
func (c *Ctx) Tag() string { return c.Scope.Tag }

// RequireUpstreamAuth makes the fixture demand "Authorization: Bearer
// secret", as an authenticated upstream would.
func (c *Ctx) RequireUpstreamAuth(secret string) {
	c.T.Helper()
	c.upstream.RequireAuth = secret
	c.pushUpstream()
}

// Watch registers secrets the fixture, canary and storage proxy must never
// receive.
func (c *Ctx) Watch(secrets ...string) {
	c.T.Helper()
	c.upstream.Watch = append(c.upstream.Watch, secrets...)
	c.pushUpstream()
}

// WatchOutsideUpstream registers a secret the canary and the storage proxy
// must never receive, but that the upstream legitimately does (a credential
// kurra holds for it).
func (c *Ctx) WatchOutsideUpstream(secrets ...string) {
	c.T.Helper()
	c.outside = append(c.outside, secrets...)
	c.pushUpstream()
}

// Advisories makes advisories known for package names: the fixture reports
// them where the ecosystem's registry does, and kurra's OSV database holds
// them where the ecosystem takes its advisories from there.
func (c *Ctx) Advisories(byName map[string][]fixture.Advisory) {
	c.T.Helper()
	if src, ok := c.Adapter.(OSVSourced); ok {
		eco, _ := c.Adapter.Mirror()
		if err := c.Stack.SeedAdvisories(c.Ctx, eco, src.OSVEcosystem(), byName); err != nil {
			c.T.Errorf("seed advisories: %v", err)
			c.T.FailNow()
		}
		return
	}
	c.upstream.Advisories = byName
	c.pushUpstream()
}

// Licenses makes packages declare SPDX licenses, by name: in the registry's
// own metadata where kurra reads them there, and in deps.dev's where it reads
// them from that.
func (c *Ctx) Licenses(byName map[string]string) {
	c.T.Helper()
	c.upstream.Licenses = byName
	c.pushUpstream()
}

// IndexSignature makes the repository sign its package index as mode says
// (fixture.IndexGood or fixture.IndexBad).
func (c *Ctx) IndexSignature(mode string) {
	c.T.Helper()
	c.upstream.IndexSignature = mode
	c.pushUpstream()
}

// BreakAdvisorySource makes the place advisories are looked up fail, until
// the scenario ends: the registry's advisory endpoint, or kurra's OSV
// database.
func (c *Ctx) BreakAdvisorySource() {
	c.T.Helper()
	if _, ok := c.Adapter.(OSVSourced); ok {
		if err := c.Stack.BreakAdvisoryDatabase(c.Ctx); err != nil {
			c.T.Errorf("%v", err)
			c.T.FailNow()
		}
		return
	}
	c.Fault(fixture.Rule{Path: "/-/npm/v1/security/advisories/bulk", Fault: "status:503"})
}

// UpstreamURL is the URL a mirror of this scenario's fixture upstream is
// created with: the fixture's base, or the document under it the ecosystem's
// mirrors are pointed at.
func (c *Ctx) UpstreamURL() string {
	if u, ok := c.Adapter.(UpstreamURLer); ok {
		return u.UpstreamURL(c.Scope.FixtureURL())
	}
	return ""
}

func (c *Ctx) pushUpstream() {
	c.T.Helper()
	if err := c.Stack.Fixture().SetConfig(c.Ctx, c.upstream); err != nil {
		c.T.Errorf("configure upstream: %v", err)
		c.T.FailNow()
	}
	watch := fixture.Config{Watch: append(append([]string(nil), c.upstream.Watch...), c.outside...)}
	for name, ctl := range map[string]*fixture.Control{"canary": c.Stack.Canary(), "storage": c.Stack.Storage()} {
		if err := ctl.SetConfig(c.Ctx, watch); err != nil {
			c.T.Errorf("configure %s: %v", name, err)
			c.T.FailNow()
		}
	}
}

// Upstream controls the fixture upstream (faults, auth requirement).
func (c *Ctx) Upstream() *fixture.Control { return c.Stack.Fixture() }

// StorageFault installs fault rules on the storage proxy, replacing any
// existing ones.
func (c *Ctx) StorageFault(rules ...fixture.Rule) {
	c.T.Helper()
	if err := c.Stack.Storage().SetRules(c.Ctx, rules...); err != nil {
		c.T.Errorf("set storage fault rules: %v", err)
		c.T.FailNow()
	}
}

// Path prefixes a registry-relative path with the registry's proxy prefix.
func (c *Ctx) Path(rel string) string { return c.Adapter.Prefix(c.Registry.Slug) + rel }

// PublishPath is the path a publish of res is sent to: under the registry's
// proxy prefix, or on the admin API when the package is uploaded there.
func (c *Ctx) PublishPath(res Resource) string {
	if !res.PublishAdmin {
		return c.Path(res.Publish)
	}
	return strings.NewReplacer("{tenant}", c.Stack.TenantID, "{registry}", c.Registry.ID).Replace(res.Publish)
}

// Fixture resolves a logical fixture, failing the scenario if the adapter
// lacks it.
func (c *Ctx) Fixture(f Fixture) Ref {
	c.T.Helper()
	ref, ok := c.Adapter.Fixture(f, c.Scope.Tag)
	if p, isPublic := c.Adapter.(PublicFixturer); isPublic && c.Stack.Profile().PublicUpstream {
		ref, ok = p.PublicFixture(f, c.Scope.Tag)
	}
	if !ok {
		c.T.Errorf("adapter %s has no fixture %q", c.Adapter.Name(), f)
		c.T.FailNow()
	}
	if p, ok := c.Adapter.(FixturePreparer); ok {
		c.Once("fixture:"+string(f), func() { p.PrepareFixture(c, f) })
	}
	return ref
}

// Once runs fn the first time it is called with key in the scenario.
func (c *Ctx) Once(key string, fn func()) {
	if c.once[key] {
		return
	}
	if c.once == nil {
		c.once = map[string]bool{}
	}
	c.once[key] = true
	fn()
}

// Anonymous makes subsequent clients present no token.
func (c *Ctx) Anonymous() { c.anonymous = true; c.token = nil }

// WithToken makes subsequent clients present t.
func (c *Ctx) WithToken(t stack.Token) { c.anonymous = false; c.token = &t }

func (c *Ctx) currentToken() string {
	switch {
	case c.anonymous:
		return ""
	case c.token != nil:
		return c.token.Plaintext
	}
	return c.Token.Plaintext
}

// URLFor is the client-facing URL of rel on the registry with slug, which need
// not be the scenario's own.
func (c *Ctx) URLFor(slug, rel string) string {
	if h, ok := c.Adapter.(HostAddressed); ok && h.HostAddressed() {
		return "https://" + slug + "." + stack.RegistryBaseDomain + ":" + stack.RegistryPort + rel
	}
	return "https://" + stack.KurraHost + ":" + stack.KurraPort + c.Adapter.Prefix(slug) + rel
}

// registryHostname is the name a client resolves to reach the registry, when
// the adapter's registries are addressed by hostname; empty otherwise.
func (c *Ctx) registryHostname() string {
	if h, ok := c.Adapter.(HostAddressed); ok && h.HostAddressed() {
		return c.Registry.Slug + "." + stack.RegistryBaseDomain
	}
	return ""
}

func (c *Ctx) clientEnv() ClientEnv {
	host := stack.KurraHost + ":" + stack.KurraPort
	if name := c.registryHostname(); name != "" {
		host = name + ":" + stack.RegistryPort
	}
	caPath := stack.CAPath
	if c.untrustedCA != nil {
		caPath = untrustedPath
	}
	return ClientEnv{
		RegistryURL: "https://" + host + c.Adapter.Prefix(c.Registry.Slug) + "/",
		Host:        host,
		Slug:        c.Registry.Slug,
		Token:       c.currentToken(),
		AuthStyle:   c.authStyle,
		CAPath:      caPath,
		AdminURL:    "https://" + stack.KurraHost + ":" + stack.KurraPort + "/api/v1/tenants/" + c.Stack.TenantID,
		RegistryID:  c.Registry.ID,
	}
}

// Client returns the current ephemeral client, starting one if needed.
func (c *Ctx) Client() *Session {
	c.T.Helper()
	if c.session == nil {
		setup := c.Adapter.Setup(c.clientEnv())
		if c.untrustedCA != nil {
			setup.Files = append(setup.Files, File{Path: untrustedPath, Content: c.untrustedCA})
		}
		var hosts []string
		if name := c.registryHostname(); name != "" {
			hosts = append(hosts, name)
		}
		s, err := newSession(c.Ctx, c.Stack, c.Spec, setup, hosts)
		if err != nil {
			c.T.Errorf("start %s client: %v", c.Spec.ID(), err)
			c.T.FailNow()
		}
		c.session = s
	}
	return c.session
}

// FreshClient destroys the current client container and starts a new one
// with no state carried over (empty package cache, empty project).
func (c *Ctx) FreshClient() *Session {
	c.T.Helper()
	c.CloseClient()
	return c.Client()
}

// FreshClientKeepingProject is FreshClient, but the new container starts
// with the project files (manifest, lockfile) the old one had, so a clean
// machine can install from a lockfile another produced.
func (c *Ctx) FreshClientKeepingProject() *Session {
	c.T.Helper()
	files := map[string][]byte{}
	for _, path := range c.Adapter.ProjectFiles() {
		b, err := c.Client().ReadFile(c.Ctx, path)
		if err != nil {
			c.T.Errorf("carry %s to a new client: %v", path, err)
			c.T.FailNow()
		}
		files[path] = b
	}
	s := c.FreshClient()
	for path, b := range files {
		if err := s.WriteFile(c.Ctx, path, b); err != nil {
			c.T.Errorf("carry %s to a new client: %v", path, err)
			c.T.FailNow()
		}
	}
	return s
}

// ClientFile returns a file from the current client's filesystem.
func (c *Ctx) ClientFile(path string) string {
	c.T.Helper()
	b, err := c.Client().ReadFile(c.Ctx, path)
	if err != nil {
		c.T.Errorf("read client file: %v", err)
		c.T.FailNow()
	}
	return string(b)
}

// Shell runs a shell command line in the current client, recording what the
// proxy, upstream, storage and canary saw meanwhile.
func (c *Ctx) Shell(script string) *Run {
	c.T.Helper()
	return c.exec("shell", Ref{Spec: script}, func(c *Ctx, s *Session) (ExecResult, *HTTPResult) {
		return s.Exec(c.Ctx, Command{Argv: []string{"sh", "-c", script}, Timeout: 3 * time.Minute}), nil
	})
}

// UseRegistry points the scenario at another registry of the same tenant (a
// hosted one, say) with its own token: Path, Run and HTTP then address it,
// and clients started from now on are configured for it. Keep the previous
// Registry and Token to switch back.
func (c *Ctx) UseRegistry(reg stack.Registry, tok stack.Token) {
	c.T.Helper()
	c.Registry, c.Token = reg, tok
	c.token, c.anonymous = nil, false
	c.Watch(tokenForms(tok.Plaintext)...)
	c.FreshClient()
}

// UseAuthStyle makes subsequent clients present their token in style.
func (c *Ctx) UseAuthStyle(style AuthStyle) { c.authStyle = style }

// CloseClient destroys the current client, if any.
func (c *Ctx) CloseClient() {
	if c.session != nil {
		c.session.Close(context.WithoutCancel(c.Ctx))
		c.session = nil
	}
}

// Run executes op on a fixture in the current client and records what the
// proxy, upstream, storage and canary saw meanwhile.
func (c *Ctx) Run(op Op, f Fixture) *Run {
	c.T.Helper()
	return c.RunRef(op, c.Fixture(f))
}

// RunRef is Run for an explicit Ref.
func (c *Ctx) RunRef(op Op, ref Ref) *Run {
	c.T.Helper()
	return c.exec(op, ref, func(c *Ctx, s *Session) (ExecResult, *HTTPResult) {
		return s.Exec(c.Ctx, c.Adapter.Command(op, ref)), nil
	})
}

// RunDirect is Run with the client aimed at the real public registry, not
// the proxy. Only the bypass-detection control uses it.
func (c *Ctx) RunDirect(op Op, f Fixture) *Run {
	c.T.Helper()
	ref := c.Fixture(f)
	return c.exec(op, ref, func(c *Ctx, s *Session) (ExecResult, *HTTPResult) {
		return s.Exec(c.Ctx, c.Adapter.DirectCommand(op, ref)), nil
	})
}

// RunMany runs op on a fixture in n fresh clients at the same time and
// records what the proxy, upstream, storage and canary saw while they ran.
// The result's Exec is the first client that failed (or the first client).
func (c *Ctx) RunMany(n int, op Op, f Fixture) *Run {
	c.T.Helper()
	ref := c.Fixture(f)
	sessions := make([]*Session, n)
	for i := range sessions {
		var hosts []string
		if name := c.registryHostname(); name != "" {
			hosts = append(hosts, name)
		}
		s, err := newSession(c.Ctx, c.Stack, c.Spec, c.Adapter.Setup(c.clientEnv()), hosts)
		if err != nil {
			c.T.Errorf("start %s client %d: %v", c.Spec.ID(), i+1, err)
			c.T.FailNow()
		}
		sessions[i] = s
	}
	defer func() {
		for _, s := range sessions {
			s.Close(context.WithoutCancel(c.Ctx))
		}
	}()

	mark, err := c.Stack.Mark(c.Ctx)
	if err != nil {
		c.T.Errorf("sync trace: %v", err)
		c.T.FailNow()
	}
	execs := make([]ExecResult, n)
	var wg sync.WaitGroup
	for i, s := range sessions {
		wg.Go(func() { execs[i] = s.Exec(c.Ctx, c.Adapter.Command(op, ref)) })
	}
	wg.Wait()
	if err := c.Stack.Sync(c.Ctx); err != nil {
		c.T.Errorf("sync trace: %v", err)
		c.T.FailNow()
	}

	r := &Run{Op: op, Ref: ref, Exec: execs[0], Execs: execs, prefix: c.Adapter.Prefix(c.Registry.Slug), challenges: c.Adapter.Supports(CapAuthChallenge)}
	for _, e := range execs {
		if e.ExitCode != 0 {
			r.Exec = e
			break
		}
	}
	r.Proxy = c.Stack.Trace.Since(mark, trace.SourceProxy)
	r.Upstream = c.Stack.Trace.Since(mark, trace.SourceUpstream)
	r.Canary = c.Stack.Trace.Since(mark, trace.SourceCanary)
	r.Storage = c.Stack.Trace.Since(mark, trace.SourceStorage)
	r.Egress = c.Stack.Trace.Since(mark, trace.SourceKurraEgress)
	c.runs = append(c.runs, r)
	return r
}

// untrustedPath is where UntrustedCA places a CA the proxy's certificate
// does not chain to.
const untrustedPath = "/etc/conformance/untrusted.pem"

// UntrustedCA makes subsequent clients trust an unrelated CA instead of the
// one that signed the proxy's certificate.
func (c *Ctx) UntrustedCA() {
	c.T.Helper()
	ca, err := pki.NewCA("untrusted")
	if err != nil {
		c.T.Errorf("create untrusted CA: %v", err)
		c.T.FailNow()
	}
	c.untrustedCA = ca.PEM
}

func (c *Ctx) exec(op Op, ref Ref, do func(*Ctx, *Session) (ExecResult, *HTTPResult)) *Run {
	c.T.Helper()
	sess := c.Client()
	mark, err := c.Stack.Mark(c.Ctx)
	if err != nil {
		c.T.Errorf("sync trace: %v", err)
		c.T.FailNow()
	}
	res, httpRes := do(c, sess)
	if err := c.Stack.Sync(c.Ctx); err != nil {
		c.T.Errorf("sync trace: %v", err)
		c.T.FailNow()
	}
	r := &Run{Op: op, Ref: ref, Exec: res, HTTP: httpRes, prefix: c.Adapter.Prefix(c.Registry.Slug), challenges: c.Adapter.Supports(CapAuthChallenge)}
	r.Proxy = c.Stack.Trace.Since(mark, trace.SourceProxy)
	r.Upstream = c.Stack.Trace.Since(mark, trace.SourceUpstream)
	r.Canary = c.Stack.Trace.Since(mark, trace.SourceCanary)
	r.Storage = c.Stack.Trace.Since(mark, trace.SourceStorage)
	r.Egress = c.Stack.Trace.Since(mark, trace.SourceKurraEgress)
	c.runs = append(c.runs, r)
	return r
}

// Presence reports what ref looks like on the current client's disk.
func (c *Ctx) Presence(ref Ref) Presence {
	c.T.Helper()
	res := c.Client().Exec(c.Ctx, c.Adapter.Probe(ref))
	switch p := Presence(strings.TrimSpace(res.Stdout)); p {
	case Absent, Intact, Partial:
		return p
	default:
		c.T.Errorf("probe for %s printed %q (exit %d): %s", ref.Spec, res.Stdout, res.ExitCode, res.Stderr)
		c.T.FailNow()
		return ""
	}
}

// DenyUpstream cuts kurra off from the upstream network.
func (c *Ctx) DenyUpstream() {
	c.T.Helper()
	if err := c.Stack.DenyUpstream(c.Ctx); err != nil {
		c.T.Errorf("deny upstream: %v", err)
		c.T.FailNow()
	}
}

// AllowUpstream restores kurra's route to the upstream.
func (c *Ctx) AllowUpstream() {
	c.T.Helper()
	if err := c.Stack.AllowUpstream(c.Ctx); err != nil {
		c.T.Errorf("allow upstream: %v", err)
		c.T.FailNow()
	}
}

// Fault installs upstream fault rules, replacing any existing ones.
func (c *Ctx) Fault(rules ...fixture.Rule) {
	c.T.Helper()
	if err := c.Upstream().SetRules(c.Ctx, rules...); err != nil {
		c.T.Errorf("set fault rules: %v", err)
		c.T.FailNow()
	}
}

// Settings merges tenant settings and waits until kurra has picked them up.
// They are reset when the scenario ends.
func (c *Ctx) Settings(settings map[string]any) {
	c.T.Helper()
	if err := c.Stack.ApplySettings(c.Ctx, settings); err != nil {
		c.T.Errorf("apply settings %v: %v", settings, err)
		c.T.FailNow()
	}
}

// RequireSettingsRefused applies settings and requires kurra to reject them
// with status want, leaving the stored settings unchanged.
func (c *Ctx) RequireSettingsRefused(settings map[string]any, want int) {
	c.T.Helper()
	status, err := c.Stack.Admin(c.Ctx, "PUT", "/settings", map[string]any{"settings": settings}, nil)
	if err == nil || status != want {
		c.T.Errorf("PUT settings %v = %d (%v), want %d", settings, status, err, want)
		c.T.FailNow()
	}
}

// PatchRegistry updates the scenario's registry. A patch of its settings
// replaces them all, so the ones the adapter's mirrors are created with are kept.
func (c *Ctx) PatchRegistry(body map[string]any) {
	c.T.Helper()
	if settings, ok := body["settings"].(map[string]any); ok {
		kept := map[string]any{}
		for k, v := range MirrorSettingsOf(c.Adapter) {
			kept[k] = v
		}
		for k, v := range settings {
			kept[k] = v
		}
		patched := map[string]any{}
		for k, v := range body {
			patched[k] = v
		}
		patched["settings"] = kept
		body = patched
	}
	if _, err := c.Stack.Admin(c.Ctx, "PATCH", "/registries/"+c.Registry.ID, body, nil); err != nil {
		c.T.Errorf("patch registry %v: %v", body, err)
		c.T.FailNow()
	}
}

// Admin calls kurra's admin API for the scenario's tenant, failing the
// scenario on a non-2xx answer. out, if not nil, receives the JSON response.
func (c *Ctx) Admin(method, path string, body, out any) {
	c.T.Helper()
	if _, err := c.Stack.Admin(c.Ctx, method, path, body, out); err != nil {
		c.T.Errorf("%s %s: %v", method, path, err)
		c.T.FailNow()
	}
}

// AdminStatus is Admin for a call whose status the scenario inspects: it
// returns the status and whether the call succeeded, never failing.
func (c *Ctx) AdminStatus(method, path string, body, out any) (int, error) {
	c.T.Helper()
	return c.Stack.Admin(c.Ctx, method, path, body, out)
}

// Cleanup registers fn to run when the scenario ends.
func (c *Ctx) Cleanup(fn func(context.Context) error) { c.Stack.OnScopeEnd(fn) }

// Sleep pauses the scenario; use it only to wait out a real timer in kurra
// (a presigned URL's lifetime, a policy expiry).
func (c *Ctx) Sleep(d time.Duration) {
	select {
	case <-time.After(d):
	case <-c.Ctx.Done():
	}
}

// Runs returns every Run so far.
func (c *Ctx) Runs() []*Run { return c.runs }

// Close tears down the client container.
func (c *Ctx) Close() { c.CloseClient() }
