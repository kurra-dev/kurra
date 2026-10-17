package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
)

// lease is a stack on loan to one cell.
type lease struct {
	st  *stack.Stack
	key string
}

// pool keeps up to max stacks running and lends them out one cell at a time.
// A stack is reused only by cells wanting the same profile and canary hosts;
// when every slot is taken by idle stacks of another kind, one is replaced.
type pool struct {
	opts RunOptions
	max  int
	// startFn brings up a stack; replaced in tests.
	startFn func(ctx context.Context, profile stack.Profile, hosts []string, rec *recorder) (*stack.Stack, error)

	mu    sync.Mutex
	cond  *sync.Cond
	idle  []*lease
	total int
}

func newPool(opts RunOptions) *pool {
	p := &pool{opts: opts, max: opts.Parallel}
	p.startFn = p.start
	p.cond = sync.NewCond(&p.mu)
	return p
}

func poolKey(p stack.Profile, hosts []string) string {
	return fmt.Sprintf("%s|%s|%s|%t|%s", p.Name, p.Fixture, p.PublicHost, p.HostRegistries, strings.Join(hosts, ","))
}

// acquire lends a stack for profile, starting one if there is room.
func (p *pool) acquire(ctx context.Context, profile stack.Profile, hosts []string, rec *recorder) (*lease, error) {
	key := poolKey(profile, hosts)
	p.mu.Lock()
	for {
		if err := ctx.Err(); err != nil {
			p.mu.Unlock()
			return nil, err
		}
		for i, l := range p.idle {
			if l.key == key {
				p.idle = append(p.idle[:i], p.idle[i+1:]...)
				p.mu.Unlock()
				return l, nil
			}
		}
		if p.total < p.max {
			break
		}
		if len(p.idle) > 0 {
			victim := p.idle[0]
			p.idle = p.idle[1:]
			p.total--
			p.mu.Unlock()
			victim.st.Close(context.WithoutCancel(ctx))
			p.mu.Lock()
			continue
		}
		p.cond.Wait()
	}
	p.total++
	p.mu.Unlock()

	st, err := p.startFn(ctx, profile, hosts, rec)
	if err != nil {
		p.mu.Lock()
		p.total--
		p.cond.Broadcast()
		p.mu.Unlock()
		return nil, err
	}
	return &lease{st: st, key: key}, nil
}

// start brings up a stack. Starting touches the Docker daemon heavily and
// under parallel load occasionally times out; that is the environment, not a
// result, so it is tried once more before being reported.
func (p *pool) start(ctx context.Context, profile stack.Profile, hosts []string, rec *recorder) (*stack.Stack, error) {
	var st *stack.Stack
	var err error
	for attempt := 1; attempt <= 2; attempt++ {
		st, err = stack.Start(ctx, stack.Options{
			Profile:     profile,
			KurraImage:  p.opts.KurraImage,
			Keep:        p.opts.Keep,
			CanaryHosts: hosts,
			Logf:        rec.Logf,
		})
		if err == nil || ctx.Err() != nil {
			break
		}
		rec.Logf("start stack failed (attempt %d): %v", attempt, err)
	}
	return st, err
}

// release returns a stack. An unhealthy stack, or any stack when Keep is set
// (so a failure can be inspected), is not reused.
func (p *pool) release(ctx context.Context, l *lease, healthy bool) {
	if !healthy || p.opts.Keep {
		l.st.Close(context.WithoutCancel(ctx))
		p.mu.Lock()
		p.total--
		p.cond.Broadcast()
		p.mu.Unlock()
		return
	}
	p.mu.Lock()
	p.idle = append(p.idle, l)
	p.cond.Broadcast()
	p.mu.Unlock()
}

// close removes every idle stack. Leased stacks are returned by their cells.
func (p *pool) close(ctx context.Context) {
	p.mu.Lock()
	idle := p.idle
	p.idle = nil
	p.total -= len(idle)
	p.mu.Unlock()
	for _, l := range idle {
		l.st.Close(context.WithoutCancel(ctx))
	}
}
