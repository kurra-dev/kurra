package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/redact"
	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
)

// Status is a cell's outcome.
type Status string

const (
	// StatusPass means every assertion held.
	StatusPass Status = "pass"
	// StatusFail means an assertion failed or the environment broke.
	StatusFail Status = "fail"
	// StatusSkip means the cell did not run.
	StatusSkip Status = "skip"
)

// Result is the outcome of one cell.
type Result struct {
	Ecosystem     string        `json:"ecosystem"`
	Client        string        `json:"client"`
	Version       string        `json:"version"`
	ClientVersion string        `json:"client_version,omitempty"`
	Scenario      string        `json:"scenario"`
	Category      string        `json:"category"`
	Status        Status        `json:"status"`
	Duration      time.Duration `json:"duration"`
	Message       string        `json:"message,omitempty"`
	Log           string        `json:"log,omitempty"`
	Artifacts     string        `json:"artifacts,omitempty"`
}

// ID is the cell identifier.
func (r Result) ID() string {
	return fmt.Sprintf("%s/%s@%s/%s", r.Ecosystem, r.Client, r.Version, r.Scenario)
}

// RunOptions configures a run.
type RunOptions struct {
	// OutDir receives per-cell artifacts for failed cells.
	OutDir string
	// Keep leaves containers and networks running, and stops stacks being
	// reused, so a failed cell can be inspected.
	Keep bool
	// KurraImage overrides the image built from the working tree.
	KurraImage string
	// Parallel is the number of stacks (and so cells) in flight (default 4).
	Parallel int
	// Logf receives live progress (verbose mode).
	Logf func(format string, args ...any)
	// OnResult is called as each cell finishes.
	OnResult func(Result)
}

type failNow struct{}

// recorder is the T the runner hands to scenarios.
type recorder struct {
	mu     sync.Mutex
	logs   []string
	errs   []string
	failed bool
	live   func(string, ...any)
}

func (r *recorder) Helper() {}

func (r *recorder) Logf(format string, args ...any) {
	msg := redact.String(fmt.Sprintf(format, args...))
	r.mu.Lock()
	r.logs = append(r.logs, msg)
	r.mu.Unlock()
	if r.live != nil {
		r.live("%s", msg)
	}
}

func (r *recorder) Errorf(format string, args ...any) {
	msg := redact.String(fmt.Sprintf(format, args...))
	r.mu.Lock()
	r.errs = append(r.errs, msg)
	r.failed = true
	r.mu.Unlock()
}

func (r *recorder) FailNow() { panic(failNow{}) }

// Runner runs cells, reusing stacks between them.
type Runner struct {
	opts RunOptions
	pool *pool

	versionsOK sync.Map // client ID -> verified
}

// NewRunner returns a Runner. Close it when done.
func NewRunner(opts RunOptions) *Runner {
	if opts.Parallel <= 0 {
		opts.Parallel = 4
	}
	return &Runner{opts: opts, pool: newPool(opts)}
}

// Close removes every stack the runner started.
func (r *Runner) Close(ctx context.Context) { r.pool.close(ctx) }

// RunCells runs cells and returns their results in input order. Cells are
// grouped by stack profile so stacks are reused, and serial scenarios run
// alone, after the parallel ones.
func (r *Runner) RunCells(ctx context.Context, cells []Cell) []Result {
	results := make([]Result, len(cells))
	order := make([]int, len(cells))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		return cells[order[a]].Scenario.Profile < cells[order[b]].Scenario.Profile
	})
	for _, serial := range []bool{false, true} {
		width := r.opts.Parallel
		if serial {
			width = 1
		}
		sem := make(chan struct{}, width)
		var wg sync.WaitGroup
		for _, i := range order {
			if cells[i].Scenario.Serial != serial {
				continue
			}
			sem <- struct{}{}
			wg.Go(func() {
				defer func() { <-sem }()
				results[i] = r.RunCell(ctx, cells[i])
				if r.opts.OnResult != nil {
					r.opts.OnResult(results[i])
				}
			})
		}
		wg.Wait()
	}
	return results
}

// RunCell runs one cell in a leased stack and returns its result.
func (r *Runner) RunCell(ctx context.Context, cell Cell) Result {
	res := Result{
		Ecosystem: cell.Client.Ecosystem,
		Client:    cell.Client.Client,
		Version:   cell.Client.Version,
		Scenario:  cell.Scenario.Name,
		Category:  cell.Scenario.Category,
	}
	profile, ok := stack.ProfileByName(cell.Scenario.Profile)
	if !ok {
		res.Status, res.Message = StatusFail, fmt.Sprintf("scenario names unknown stack profile %q", cell.Scenario.Profile)
		return res
	}
	profile.Fixture = cell.Adapter.FixtureMode()
	if profile.PublicUpstream {
		// Only an ecosystem with a public hostname kurra treats specially
		// needs the stack that answers for it.
		if h, ok := cell.Adapter.(PublicHoster); !ok || h.PublicHost() == "" {
			profile, _ = stack.ProfileByName("enterprise")
			profile.Fixture = cell.Adapter.FixtureMode()
		} else {
			profile.PublicHost = h.PublicHost()
		}
	}
	if h, ok := cell.Adapter.(HostAddressed); ok && h.HostAddressed() {
		profile.HostRegistries = true
	}
	if cell.Skip == "" {
		if avail, why := stack.Available(ctx, profile); !avail {
			cell.Skip = "profile " + profile.Name + " unavailable: " + why
		}
	}
	if cell.Skip != "" {
		res.Status, res.Message = StatusSkip, cell.Skip
		return res
	}

	rec := &recorder{}
	if r.opts.Logf != nil {
		rec.live = func(f string, a ...any) { r.opts.Logf("[%s] "+f, append([]any{cell.ID()}, a...)...) }
	}
	start := time.Now()
	lease, err := r.pool.acquire(ctx, profile, cell.Adapter.DirectHosts(), rec)
	if err != nil {
		rec.Errorf("start stack: %v", err)
	}

	var c *Ctx
	healthy := false
	if lease != nil {
		c, healthy = r.execute(ctx, cell, lease.st, rec)
		if rec.failed && r.opts.OutDir != "" {
			res.Artifacts = writeArtifacts(r.opts.OutDir, cell, lease.st, rec, c)
		}
		if c != nil {
			res.ClientVersion = c.clientVersion
			c.Close()
		}
		if err := lease.st.EndScope(context.WithoutCancel(ctx)); err != nil {
			rec.Logf("end scope: %v", err)
			healthy = false
		}
		r.pool.release(ctx, lease, healthy)
	}

	res.Duration = time.Since(start)
	res.Log = strings.Join(rec.logs, "\n")
	res.Status = StatusPass
	if rec.failed {
		res.Status = StatusFail
		res.Message = strings.Join(rec.errs, "\n")
	}
	return res
}

// execute runs the scenario in a new scope of st, turning failures and
// panics into recorded errors. healthy is false if the stack may be in an
// unknown state and must not be reused.
func (r *Runner) execute(ctx context.Context, cell Cell, st *stack.Stack, rec *recorder) (c *Ctx, healthy bool) {
	healthy = true
	defer func() {
		if p := recover(); p != nil {
			if _, ok := p.(failNow); !ok {
				rec.Errorf("panic: %v\n%s", p, debug.Stack())
				healthy = false
			}
		}
	}()
	scope, err := st.BeginScope(ctx)
	if err != nil {
		rec.Errorf("begin scope: %v", err)
		return nil, false
	}
	c = r.newCtx(ctx, rec, st, scope, cell)
	cell.Scenario.Run(c)
	if !cell.Scenario.AllowDirect {
		RequireNoDirectInternetAccess(rec, c)
		RequireNoCredentialLeak(rec, c)
	}
	return c, healthy
}

// newCtx provisions the registry and token for a cell and checks the client
// really is the version asked for.
func (r *Runner) newCtx(ctx context.Context, t T, st *stack.Stack, scope *stack.Scope, cell Cell) *Ctx {
	a := cell.Adapter
	eco, perm := a.Mirror()
	upstream := ""
	switch u, hasURL := a.(UpstreamURLer); {
	case st.Profile().PublicUpstream:
		upstream = "https://" + st.Profile().PublicHostName()
	case hasURL:
		upstream = u.UpstreamURL(scope.FixtureURL())
	}
	reg, err := st.CreateMirror(ctx, eco, "conf-"+scope.Tag, upstream, MirrorSettingsOf(a))
	if err != nil {
		t.Errorf("create mirror: %v", err)
		t.FailNow()
	}
	tok, err := st.CreateToken(ctx, "conformance", stack.TokenSpec{
		Permissions: []string{perm},
		RegistryIDs: []string{reg.ID},
	})
	if err != nil {
		t.Errorf("create token: %v", err)
		t.FailNow()
	}
	c := &Ctx{T: t, Ctx: ctx, Stack: st, Scope: scope, Adapter: a, Spec: cell.Client, Registry: reg, Token: tok}
	c.Watch(tokenForms(tok.Plaintext)...)
	// Tell the upstream which copy of its packages this scenario uses.
	c.upstream.Tag = scope.Tag
	c.pushUpstream()

	if _, done := r.versionsOK.Load(cell.Client.ID()); !done {
		v := c.Client().Exec(ctx, a.Version())
		c.clientVersion = strings.TrimSpace(v.Stdout)
		if v.ExitCode != 0 || !strings.HasPrefix(c.clientVersion, cell.Client.Version+".") {
			t.Errorf("%s: expected client version %s.x, got %q (exit %d): %s",
				cell.Client.ID(), cell.Client.Version, c.clientVersion, v.ExitCode, v.Stderr)
			t.FailNow()
		}
		r.versionsOK.Store(cell.Client.ID(), c.clientVersion)
		c.CloseClient()
	} else if v, ok := r.versionsOK.Load(cell.Client.ID()); ok {
		c.clientVersion, _ = v.(string)
	}
	t.Logf("client %s reports %s", cell.Client.ID(), c.clientVersion)
	return c
}

// tokenForms is the token and the encodings a client may send it in (Basic
// credentials are base64). Each is redacted from output and watched for at
// every host that must not receive the token.
func tokenForms(token string) []string {
	b64 := base64.StdEncoding.EncodeToString
	forms := []string{token, b64([]byte(token)), b64([]byte(BasicUser + ":" + token))}
	for _, f := range forms {
		redact.Register(f)
	}
	return forms
}

// writeArtifacts stores what is needed to debug a failed cell, all redacted.
func writeArtifacts(outDir string, cell Cell, st *stack.Stack, rec *recorder, c *Ctx) string {
	dir := filepath.Join(outDir, strings.ReplaceAll(cell.ID(), "/", "_"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	write := func(name, content string) {
		_ = os.WriteFile(filepath.Join(dir, name), []byte(redact.String(content)), 0o600)
	}
	write("failure.txt", strings.Join(rec.errs, "\n"))
	write("log.txt", strings.Join(rec.logs, "\n"))
	write("kurra.log", st.KurraLog())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// A final sync so the trace includes everything up to the failure.
	_ = st.Sync(ctx)
	write("fixture.log", st.ContainerLog(ctx, "fixture"))
	write("canary.log", st.ContainerLog(ctx, "canary"))
	write("storage.log", st.ContainerLog(ctx, "storage"))
	if b, err := json.MarshalIndent(st.Trace.Events(""), "", "  "); err == nil {
		write("trace.json", string(b))
	}
	if c != nil {
		var runs strings.Builder
		for i, r := range c.Runs() {
			fmt.Fprintf(&runs, "--- run %d: %s %s\n%s\n\n", i+1, r.Op, r.Ref.Spec, r.Describe())
		}
		write("runs.txt", runs.String())
	}
	return dir
}
