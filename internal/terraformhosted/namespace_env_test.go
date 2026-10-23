package terraformhosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registries/hostlistener"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
)

// apiAudit collects the events the admin API audits.
type apiAudit struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *apiAudit) Record(_ context.Context, e audit.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	return nil
}

// auditSink forwards the audit logger's writes to the test's recorder; the
// store's read methods are not used.
type auditSink struct {
	audit.Store
	rec *apiAudit
}

func (a auditSink) Record(ctx context.Context, e audit.Event) error { return a.rec.Record(ctx, e) }

// namespaceWiring is what enableNamespace puts on the env.
type namespaceWiring struct {
	reservations reservations.Store
	everHosted   reservations.EverHostedStore
	overrides    reservations.OverrideStore
	denier       *reservations.Denier
	guardrail    *reservations.Guardrail
	// gov records what the handler audits.
	gov *captured
	// fakeEverHosted is set for the in-memory stores only.
	fakeEverHosted *reservationstest.EverHosted
	// audits are the admin API's events.
	audits *apiAudit
}

// enableNamespace wires the stores the namespace and trust rules read onto the
// handler and the router's dependencies, as cmd/kurra does: the guardrail has
// no prober to ask for Terraform, and the mirror deny list is the denier.
func (e *env) enableNamespace(t *testing.T) *namespaceWiring {
	t.Helper()
	n := &namespaceWiring{audits: &apiAudit{}, gov: e.withGovernance()}
	if e.database != nil {
		n.reservations, n.everHosted, n.overrides = reservationspg.New(e.database), reservationspg.NewEverHosted(e.database), reservationspg.NewOverrides(e.database)
	} else {
		n.fakeEverHosted = &reservationstest.EverHosted{}
		n.reservations, n.everHosted, n.overrides = &reservationstest.Reservations{Regs: e.regs}, n.fakeEverHosted, &reservationstest.Overrides{}
	}
	n.denier = reservations.NewDenier(n.reservations, n.everHosted, reservations.WithDenyTTL(0))
	n.guardrail = &reservations.Guardrail{
		Probers:    map[ecosystem.Ecosystem]reservations.Prober{registries.Terraform: reservations.NoProbe{}},
		Overrides:  n.overrides,
		EverHosted: n.everHosted,
	}
	e.handler.Reservations, e.handler.EverHosted = n.reservations, n.denier

	e.deps.Reservations = n.reservations
	e.deps.EverHosted = n.everHosted
	e.deps.ShadowOverrides = n.overrides
	e.deps.Guardrail = n.guardrail
	e.deps.MirrorDenier = n.denier
	e.deps.DenyInvalidator = n.denier
	e.deps.EverHostedPurgeCheck = reservations.PurgeCheckers{registries.Terraform: e.handler}
	e.deps.HostedNameFinders = reservations.HostedNameFinders{registries.Terraform: e.handler}
	e.deps.Entitlement = e.ent
	e.deps.Audit = audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), auditSink{rec: n.audits})
	e.namespace = n

	// The routers copy the dependencies, so build them again.
	e.admin = api.NewRouter(e.deps)
	parsed, err := registries.ParseBaseDomain(baseDomain)
	if err != nil {
		t.Fatal(err)
	}
	e.host = hostlistener.NewHandler(hostlistener.Config{
		BaseDomain: parsed, Resolver: e.deps.RegistryResolver,
		Factories: map[ecosystem.Ecosystem]hostlistener.HandlerFactory{
			registries.Terraform: func(hostlistener.Env) http.Handler { return api.NewTerraformHostHandler(e.deps) },
		},
	})
	return n
}

// namespaceCases runs a test against the in-memory stores and, when a database
// is available, the Postgres ones, with the namespace and trust wiring on.
func namespaceCases(t *testing.T, fn func(t *testing.T, e *env)) {
	t.Helper()
	t.Run("memory", func(t *testing.T) {
		e := newEnv(t)
		e.enableNamespace(t)
		fn(t, e)
	})
	t.Run("postgres", func(t *testing.T) {
		e := newPostgresEnv(t)
		e.enableNamespace(t)
		fn(t, e)
	})
}

// setStrict turns strict mode of a hosted registry on or off.
func (e *env) setStrict(t *testing.T, regID string, on bool) {
	t.Helper()
	var updated registries.Registry
	if e.database != nil {
		var err error
		if updated, err = e.deps.Registries.Update(t.Context(), e.tenant, regID, registries.Update{StrictMode: &on}); err != nil {
			t.Fatalf("set strict mode: %v", err)
		}
	} else {
		e.regs.mu.Lock()
		for i := range e.regs.rows {
			if e.regs.rows[i].ID == regID {
				e.regs.rows[i].StrictMode = &on
				updated = e.regs.rows[i]
			}
		}
		e.regs.mu.Unlock()
	}
	e.deps.RegistryResolver.Invalidate(updated)
}

// apiCall calls the admin API of the env's tenant.
func (e *env) apiCall(method, path, token string, body any) *httptest.ResponseRecorder {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, "/api/v1/tenants/"+e.tenant+path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.admin.ServeHTTP(rec, req)
	return rec
}

// reserveOn reserves pattern on the hosted registry regID as an administrator.
func (e *env) reserveOn(regID, pattern string, extra map[string]any) *httptest.ResponseRecorder {
	body := map[string]any{"pattern": pattern}
	for k, v := range extra {
		body[k] = v
	}
	return e.apiCall(http.MethodPost, "/registries/"+regID+"/reservations", tokenAdmin, body)
}

// auditEvents returns the admin API's events with the action.
func (e *env) auditEvents(action string) []audit.Event {
	e.namespace.audits.mu.Lock()
	defer e.namespace.audits.mu.Unlock()
	var out []audit.Event
	for _, ev := range e.namespace.audits.events {
		if ev.Action == action {
			out = append(out, ev)
		}
	}
	return out
}
