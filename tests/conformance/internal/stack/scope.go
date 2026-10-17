package stack

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/redact"
	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

// Scope is one scenario's claim on a Stack. Everything a scenario creates
// (registries, tokens, settings, governance entries) is undone by EndScope,
// and package names, the registry slug and the upstream host name are unique
// to the scope, so what one scenario caches or records never reaches another.
type Scope struct {
	// Tag is a short unique suffix for package names ("t3").
	Tag string
	// FixtureHost is the scope's own name for the fixture upstream. kurra
	// keys its upstream backoff by host, so a scenario that trips a 429 or
	// 503 window does not slow the next one.
	FixtureHost string

	logOffset int
	cleanups  []func(context.Context) error
}

// FixtureHostForTag is the fixture host name of the scope a tag ("t3") names,
// for an adapter that must spell the host in the paths it expects.
func FixtureHostForTag(tag string) string {
	n, _ := strconv.Atoi(strings.TrimPrefix(tag, "t"))
	return fixtureHost(n % fixtureHosts)
}

// FixtureURL is the upstream URL a mirror for this scope uses.
func (sc *Scope) FixtureURL() string { return "http://" + sc.FixtureHost + ":8080" }

// BeginScope resets the stack's per-scenario state and starts a new scope.
func (s *Stack) BeginScope(ctx context.Context) (*Scope, error) {
	if s.scope != nil {
		return nil, errors.New("stack: scope already active")
	}
	s.scopeN++
	sc := &Scope{Tag: fmt.Sprintf("t%d", s.scopeN), FixtureHost: fixtureHost(s.scopeN % fixtureHosts)}
	if err := s.resetFixtures(ctx); err != nil {
		return nil, err
	}
	s.Trace = &trace.Trace{}
	sc.logOffset = s.logs.setTrace(s.Trace)
	s.scope = sc
	return sc, nil
}

// OnScopeEnd registers cleanup to run, last registered first, when the
// current scope ends.
func (s *Stack) OnScopeEnd(fn func(context.Context) error) {
	if s.scope != nil {
		s.scope.cleanups = append(s.scope.cleanups, fn)
	}
}

// EndScope undoes everything the scope did and leaves the stack ready for
// the next one. An error means the stack is in an unknown state and should
// be discarded.
func (s *Stack) EndScope(ctx context.Context) error {
	sc := s.scope
	if sc == nil {
		return nil
	}
	var errs []error
	if err := s.Sync(ctx); err != nil {
		errs = append(errs, err)
	}
	if err := s.AllowUpstream(ctx); err != nil {
		errs = append(errs, err)
	}
	for i := len(sc.cleanups) - 1; i >= 0; i-- {
		if err := sc.cleanups[i](ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if s.settingsDirty {
		if err := s.putSettings(ctx, map[string]any{}); err != nil {
			errs = append(errs, err)
		}
		s.settingsDirty = false
	}
	s.scope = nil
	return errors.Join(errs...)
}

func (s *Stack) resetFixtures(ctx context.Context) error {
	for _, c := range []interface{ Reset(context.Context) error }{s.fixCtl, s.canCtl, s.stoCtl} {
		if err := c.Reset(ctx); err != nil {
			return err
		}
	}
	s.fixSeen, s.canSeen, s.stoSeen = 0, 0, 0
	return nil
}

// KurraLog returns kurra's log for the current scope, redacted.
func (s *Stack) KurraLog() string {
	off := 0
	if s.scope != nil {
		off = s.scope.logOffset
	}
	return redact.String(s.logs.textFrom(off))
}

// DenyUpstream detaches kurra from the upstream network: it can no longer
// reach the fixture, whatever the fixture is configured to do.
func (s *Stack) DenyUpstream(ctx context.Context) error {
	if s.denied {
		return nil
	}
	if err := networkDisconnect(ctx, s.upstreamNet, s.kurra.GetContainerID()); err != nil {
		return err
	}
	s.denied = true
	return nil
}

// AllowUpstream reverses DenyUpstream.
func (s *Stack) AllowUpstream(ctx context.Context) error {
	if !s.denied {
		return nil
	}
	if err := networkConnect(ctx, s.upstreamNet, s.kurra.GetContainerID()); err != nil {
		return err
	}
	s.denied = false
	return nil
}

// Sync pulls every event observed so far into Trace. Proxy events arrive
// through kurra's log stream, so Sync waits for a sentinel request to appear
// there: logs are ordered, so everything before it has been processed.
func (s *Stack) Sync(ctx context.Context) error {
	// Under load the log stream can lag by seconds; a second sentinel after a
	// first wait distinguishes a slow stream from a lost one.
	var lastPath string
	for attempt := 0; ; attempt++ {
		s.syncN++
		lastPath = fmt.Sprintf("/__sync/%d", s.syncN)
		wait := s.logs.expect(lastPath)
		if _, err := s.api.doStatus(ctx, http.MethodGet, lastPath, nil, nil); err != nil && StatusOf(err) != http.StatusNotFound {
			return err
		}
		select {
		case <-wait:
		case <-time.After(15 * time.Second):
			if attempt == 0 {
				continue
			}
			return fmt.Errorf("stack: kurra log did not catch up (sentinel %s)", lastPath)
		case <-ctx.Done():
			return ctx.Err()
		}
		break
	}
	for _, src := range []struct {
		ctl interface {
			Requests(context.Context) ([]trace.Event, error)
		}
		seen *int
	}{{s.fixCtl, &s.fixSeen}, {s.canCtl, &s.canSeen}, {s.stoCtl, &s.stoSeen}} {
		evs, err := src.ctl.Requests(ctx)
		if err != nil {
			return err
		}
		if len(evs) > *src.seen {
			fresh := evs[*src.seen:]
			for i := range fresh {
				// kurra shares the client network with the canary, so it can
				// reach the real hostnames the canary claims. That is kurra
				// acting, not a client bypassing it.
				if fresh[i].Source == trace.SourceCanary && s.kurraClientIP != "" && fresh[i].Remote == s.kurraClientIP {
					fresh[i].Source = trace.SourceKurraEgress
				}
			}
			s.Trace.Add(fresh...)
			*src.seen = len(evs)
		}
	}
	return nil
}

// Mark syncs and returns a trace position for Trace.Since.
func (s *Stack) Mark(ctx context.Context) (int, error) {
	if err := s.Sync(ctx); err != nil {
		return 0, err
	}
	return s.Trace.Mark(), nil
}

// ---- administration of the scope's tenant ----

func (s *Stack) tenantPath(path string) string {
	if strings.HasPrefix(path, "/api/") {
		return path
	}
	return "/api/v1/tenants/" + s.TenantID + path
}

// Admin calls kurra's admin API as the tenant administrator. A path not
// starting with /api/ is relative to the tenant. It returns the HTTP status,
// and an *APIError for a non-2xx answer.
func (s *Stack) Admin(ctx context.Context, method, path string, body, out any) (int, error) {
	return s.api.doStatus(ctx, method, s.tenantPath(path), body, out)
}

// PutSettings replaces the tenant's own settings and waits for kurra's
// settings cache to expire, so the next request sees them.
func (s *Stack) PutSettings(ctx context.Context, settings map[string]any) error {
	s.settingsDirty = true
	return s.putSettings(ctx, settings)
}

func (s *Stack) putSettings(ctx context.Context, settings map[string]any) error {
	if err := s.api.do(ctx, http.MethodPut, s.tenantPath("/settings"), map[string]any{"settings": settings}, nil); err != nil {
		return err
	}
	select {
	case <-time.After(settingsCacheTTL + 500*time.Millisecond):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ApplySettings merges settings into the tenant's own settings.
func (s *Stack) ApplySettings(ctx context.Context, settings map[string]any) error {
	var cur struct {
		Own map[string]any `json:"own"`
	}
	if err := s.api.do(ctx, http.MethodGet, s.tenantPath("/settings?include=own"), nil, &cur); err != nil {
		return err
	}
	merged := map[string]any{}
	for k, v := range cur.Own {
		merged[k] = v
	}
	for k, v := range settings {
		merged[k] = v
	}
	return s.PutSettings(ctx, merged)
}

// CreateMirror creates a mirror registry for ecosystem pointing at upstream
// (default: the scope's own fixture host) and returns it. It is removed when
// the scope ends. settings are those the registry is created with.
func (s *Stack) CreateMirror(ctx context.Context, ecosystem, slug, upstream string, settings map[string]any) (Registry, error) {
	if upstream == "" {
		upstream = s.scope.FixtureURL()
	}
	r, err := s.api.createMirror(ctx, s.TenantID, ecosystem, slug, upstream, settings)
	if err != nil {
		return r, err
	}
	s.OnScopeEnd(func(ctx context.Context) error {
		err := s.api.do(ctx, http.MethodDelete, s.tenantPath("/registries/"+r.ID), nil, nil)
		if StatusOf(err) == http.StatusNotFound {
			return nil // a scenario already removed it
		}
		return err
	})
	return r, err
}

// Token is a minted API token.
type Token struct {
	ID string
	// PrincipalID is the service principal that owns the token.
	PrincipalID string
	Plaintext   string
}

// TokenSpec says what a token may do. With RegistryIDs set, Permissions must
// be registry permissions such as "npm:pull".
type TokenSpec struct {
	// Permissions defaults to every registry permission the suite's
	// service principals may hold.
	Permissions []string
	RegistryIDs []string
}

// CreateToken mints a token owned by a new service principal, which is
// deleted (revoking the token) when the scope ends. The plaintext is
// registered for redaction.
func (s *Stack) CreateToken(ctx context.Context, name string, spec TokenSpec) (Token, error) {
	id, principalID, pt, err := s.api.createToken(ctx, s.TenantID, name, spec.Permissions, spec.RegistryIDs)
	if err != nil {
		return Token{}, err
	}
	redact.Register(pt)
	t := Token{ID: id, PrincipalID: principalID, Plaintext: pt}
	s.OnScopeEnd(func(ctx context.Context) error {
		err := s.api.deletePrincipal(ctx, s.TenantID, principalID)
		if StatusOf(err) == http.StatusNotFound {
			return nil
		}
		return err
	})
	return t, nil
}

// RevokeToken revokes a token.
func (s *Stack) RevokeToken(ctx context.Context, t Token) error {
	return s.api.revokeToken(ctx, s.TenantID, t.PrincipalID, t.ID)
}
