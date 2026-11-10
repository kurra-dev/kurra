package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// deliveryEnv is a registry test environment whose gateway uses buckets and,
// when tenantSettings is non-nil, resolves those as the tenant's effective
// settings.
func deliveryEnv(t *testing.T, buckets cache.BucketResolver, tenantSettings map[string]any) *registryEnv {
	t.Helper()
	return newRegistryEnv(t, func(d *Deps) {
		gw := cache.New(buckets)
		if tenantSettings != nil {
			gw.Settings = fakeSettingsResolver{settings: tenantSettings}
		}
		d.Gateway = gw
	})
}

// presignEnv is a deliveryEnv whose storage can presign.
func presignEnv(t *testing.T, tenantSettings map[string]any) *registryEnv {
	t.Helper()
	return deliveryEnv(t, storagetest.Shared{Store: storagetest.NewPresignStore()}, tenantSettings)
}

func deliveryBody(ecosystem ecosystem.Ecosystem, kind string, slug string, settings map[string]any) map[string]any {
	body := map[string]any{"ecosystem": ecosystem, "kind": kind, "slug": slug, "settings": settings}
	if kind == "mirror" {
		body["upstream_url"] = publicUpstream
		if pinned, ok := registries.PinnedUpstream(ecosystem); ok {
			body["upstream_url"] = pinned
		}
	}
	return body
}

func (e *registryEnv) deliveryActions(action string) []audit.Event {
	var out []audit.Event
	for _, ev := range e.audit.events {
		if ev.Action == action {
			out = append(out, ev)
		}
	}
	return out
}

func (e *registryEnv) getRegistry(t *testing.T, token, id string) registries.Registry {
	t.Helper()
	rec := e.do(http.MethodGet, registriesPath+"/"+id, token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get registry: status %d: %s", rec.Code, rec.Body.String())
	}
	var r registries.Registry
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return r
}

func (e *registryEnv) patchSettings(t *testing.T, id string, settings map[string]any) registries.Registry {
	t.Helper()
	rec := e.do(http.MethodPatch, registriesPath+"/"+id, "tok-admin", map[string]any{"settings": settings})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch settings %v: status %d: %s", settings, rec.Code, rec.Body.String())
	}
	var r registries.Registry
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return r
}

// requireDeliveryFieldError asserts rec is a 422 validation_error that names
// field.
func requireDeliveryFieldError(t *testing.T, rec *httptest.ResponseRecorder, field string) APIError {
	t.Helper()
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422: %s", rec.Code, rec.Body.String())
	}
	var env ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if env.Error.Code != CodeValidationError {
		t.Fatalf("error code %q, want %q", env.Error.Code, CodeValidationError)
	}
	for _, d := range env.Error.Details {
		if d.Field == field {
			return env.Error
		}
	}
	t.Fatalf("details %+v do not name field %q", env.Error.Details, field)
	return env.Error
}

func TestRegistries_CreateWithRedirectDelivery(t *testing.T) {
	cases := []struct {
		name string
		body map[string]any
	}{
		{"docker mirror", deliveryBody("docker", "mirror", "hub", map[string]any{"delivery_mode": "redirect"})},
		{"pypi hosted", deliveryBody("pypi", "hosted", "internal", map[string]any{"delivery_mode": "redirect"})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := presignEnv(t, nil)
			rec := e.do(http.MethodPost, registriesPath, "tok-admin", tc.body)
			if rec.Code != http.StatusCreated {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"delivery", "delivery_capability"} {
				if _, ok := raw[key]; !ok {
					t.Fatalf("response has no %q: %s", key, rec.Body.String())
				}
			}
			var r registries.Registry
			if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
				t.Fatal(err)
			}
			want := registries.EffectiveDelivery{Mode: "redirect", Source: "registry", Effective: "redirect"}
			if r.Delivery == nil || *r.Delivery != want {
				t.Fatalf("delivery = %+v, want %+v", r.Delivery, want)
			}
			if r.DeliveryCapability == nil || !r.DeliveryCapability.Redirect || len(r.DeliveryCapability.RedirectableRoutes) == 0 {
				t.Fatalf("delivery_capability = %+v, want a redirectable capability", r.DeliveryCapability)
			}
			if len(r.Warnings) != 0 {
				t.Fatalf("warnings = %v, want none", r.Warnings)
			}
		})
	}
}

func TestRegistries_UpdateDeliveryMode(t *testing.T) {
	e := presignEnv(t, nil)
	r := e.mustCreate(t, deliveryBody("pypi", "hosted", "internal", map[string]any{"delivery_mode": "proxy"}))
	if r.Delivery == nil || r.Delivery.Mode != "proxy" || r.Delivery.Source != "registry" {
		t.Fatalf("created delivery = %+v", r.Delivery)
	}

	r = e.patchSettings(t, r.ID, map[string]any{"delivery_mode": "redirect"})
	if r.Delivery == nil || r.Delivery.Mode != "redirect" || r.Delivery.Source != "registry" || r.Delivery.Effective != "redirect" {
		t.Fatalf("after proxy -> redirect: delivery = %+v", r.Delivery)
	}

	r = e.patchSettings(t, r.ID, map[string]any{})
	want := registries.EffectiveDelivery{Mode: "proxy", Source: "default", Effective: "proxy"}
	if r.Delivery == nil || *r.Delivery != want {
		t.Fatalf("after redirect -> unset: delivery = %+v, want %+v", r.Delivery, want)
	}

	r = e.patchSettings(t, r.ID, map[string]any{"delivery_mode": "redirect"})
	again := e.patchSettings(t, r.ID, map[string]any{"delivery_mode": "redirect"})
	if again.Delivery == nil || *again.Delivery != *r.Delivery || again.Delivery.Mode != "redirect" {
		t.Fatalf("repeating the same mode: delivery = %+v, want %+v", again.Delivery, r.Delivery)
	}
	if got := e.getRegistry(t, "tok-reader", r.ID); got.Delivery == nil || got.Delivery.Mode != "redirect" {
		t.Fatalf("stored delivery = %+v, want redirect", got.Delivery)
	}
}

func TestRegistries_InvalidDeliveryModeIs422(t *testing.T) {
	e := presignEnv(t, nil)
	existing := e.mustCreate(t, deliveryBody("pypi", "hosted", "existing", nil))
	for _, bad := range []any{"auto", "stream", "direct", 1, true, ""} {
		t.Run(strings.TrimSpace(strings.ReplaceAll(toJSON(bad), `"`, "")+"_"+typeName(bad)), func(t *testing.T) {
			settings := map[string]any{"delivery_mode": bad}
			rec := e.do(http.MethodPost, registriesPath, "tok-admin", deliveryBody("pypi", "hosted", "bad", settings))
			requireDeliveryFieldError(t, rec, "settings.delivery_mode")

			rec = e.do(http.MethodPatch, registriesPath+"/"+existing.ID, "tok-admin", map[string]any{"settings": settings})
			requireDeliveryFieldError(t, rec, "settings.delivery_mode")
		})
	}
	if got := e.getRegistry(t, "tok-admin", existing.ID); got.Delivery == nil || got.Delivery.Source != "default" {
		t.Fatalf("a rejected update changed the registry: %+v", got.Delivery)
	}
	if n := len(e.deliveryActions(audit.ActionRegistryDeliveryMode)); n != 0 {
		t.Fatalf("%d delivery audit events for rejected writes", n)
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func typeName(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case bool:
		return "bool"
	default:
		return "number"
	}
}

func TestRegistries_RedirectRefusedWhereClientsCannotFollowIt(t *testing.T) {
	redirect := func(extra map[string]any) map[string]any {
		s := map[string]any{"delivery_mode": "redirect"}
		for k, v := range extra {
			s[k] = v
		}
		return s
	}
	rejected := []struct {
		name string
		body map[string]any
	}{
		{"apk mirror", deliveryBody("apk", "mirror", "alpine", redirect(nil))},
		{"apk hosted", deliveryBody("apk", "hosted", "internal-apk", redirect(nil))},
		{"classic helm mirror", deliveryBody("helm", "mirror", "charts", redirect(nil))},
		{"classic helm hosted", deliveryBody("helm", "hosted", "charts-int", redirect(nil))},
	}
	for _, tc := range rejected {
		t.Run(tc.name+" refused", func(t *testing.T) {
			e := presignEnv(t, nil)
			rec := e.do(http.MethodPost, registriesPath, "tok-admin", tc.body)
			apiErr := requireDeliveryFieldError(t, rec, "settings.delivery_mode")
			if !strings.Contains(apiErr.Message, "redirect") || !strings.Contains(apiErr.Message, "stream through kurra") {
				t.Fatalf("message %q does not name the client limitation", apiErr.Message)
			}
			if len(e.store.rows) != 0 {
				t.Fatalf("a refused create stored %d registries", len(e.store.rows))
			}
		})
	}

	t.Run("update to redirect refused on apk", func(t *testing.T) {
		e := presignEnv(t, nil)
		r := e.mustCreate(t, deliveryBody("apk", "mirror", "alpine", nil))
		rec := e.do(http.MethodPatch, registriesPath+"/"+r.ID, "tok-admin", map[string]any{"settings": redirect(nil)})
		requireDeliveryFieldError(t, rec, "settings.delivery_mode")
	})

	t.Run("oci helm accepts redirect", func(t *testing.T) {
		for _, kind := range []string{"mirror", "hosted"} {
			e := presignEnv(t, nil)
			r := e.mustCreate(t, deliveryBody("helm", kind, "ocicharts", redirect(map[string]any{"oci": true})))
			if r.Delivery == nil || r.Delivery.Effective != "redirect" {
				t.Fatalf("%s: delivery = %+v, want redirect effective", kind, r.Delivery)
			}
			if r.DeliveryCapability == nil || !r.DeliveryCapability.Redirect {
				t.Fatalf("%s: delivery_capability = %+v, want redirect capable", kind, r.DeliveryCapability)
			}
		}
	})

	t.Run("proxy is accepted on every proxy-only registry", func(t *testing.T) {
		for _, tc := range rejected {
			e := presignEnv(t, nil)
			body := tc.body
			body["settings"] = map[string]any{"delivery_mode": "proxy"}
			if rec := e.do(http.MethodPost, registriesPath, "tok-admin", body); rec.Code != http.StatusCreated {
				t.Fatalf("%s: proxy refused: %d %s", tc.name, rec.Code, rec.Body.String())
			}
		}
	})
}

func TestRegistries_EveryEcosystemAcceptsProxyDelivery(t *testing.T) {
	e := presignEnv(t, nil)
	n := 0
	// 15 mirrors, 14 hosted registries (homebrew is mirror-only), and helm's
	// OCI variant of each kind.
	const want = 31
	for _, eco := range ecosystem.All {
		for _, k := range registries.KindsFor(eco) {
			kind := string(k)
			variants := []map[string]any{{}}
			if string(eco) == string(ecosystem.Helm) {
				variants = append(variants, map[string]any{"oci": true})
			}
			for i, extra := range variants {
				settings := map[string]any{"delivery_mode": "proxy"}
				for k, v := range extra {
					settings[k] = v
				}
				slug := string(eco) + "-" + kind + "-" + string(rune('a'+i))
				rec := e.do(http.MethodPost, registriesPath, "tok-admin", deliveryBody(eco, kind, slug, settings))
				if rec.Code != http.StatusCreated {
					t.Fatalf("%s %s %v: status %d: %s", eco, kind, extra, rec.Code, rec.Body.String())
				}
				var r registries.Registry
				if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
					t.Fatal(err)
				}
				if r.Delivery == nil || r.Delivery.Mode != "proxy" || r.Delivery.Effective != "proxy" || r.Delivery.Source != "registry" {
					t.Fatalf("%s %s %v: delivery = %+v", eco, kind, extra, r.Delivery)
				}
				if r.DeliveryCapability == nil {
					t.Fatalf("%s %s %v: no delivery_capability", eco, kind, extra)
				}
				n++
			}
		}
	}
	if n != want {
		t.Fatalf("created %d registries, want %d", n, want)
	}
	if got := len(e.deliveryActions(audit.ActionRegistryDeliveryMode)); got != 0 {
		t.Fatalf("%d delivery audit events for registries set to the proxy default", got)
	}
}

func TestRegistries_EveryEcosystemAcceptsRedirectWhereCapable(t *testing.T) {
	e := presignEnv(t, nil)
	for _, entry := range registries.DeliveryCapabilities() {
		settings := map[string]any{"delivery_mode": "redirect"}
		if entry.Ecosystem == ecosystem.Helm && entry.Addressing == registries.AddressingHostname {
			settings["oci"] = true
		}
		slug := string(entry.Ecosystem) + "-" + string(entry.Kind) + "-" + string(entry.Addressing)
		rec := e.do(http.MethodPost, registriesPath, "tok-admin", deliveryBody(entry.Ecosystem, string(entry.Kind), slug, settings))
		if entry.Capability.Redirect != (rec.Code == http.StatusCreated) {
			t.Fatalf("%s: capability redirect = %v but create status %d: %s", slug, entry.Capability.Redirect, rec.Code, rec.Body.String())
		}
		if !entry.Capability.Redirect {
			requireDeliveryFieldError(t, rec, "settings.delivery_mode")
		}
	}
}

func TestRegistries_DeliveryReadOnlyPrincipal(t *testing.T) {
	e := presignEnv(t, nil)
	r := e.mustCreate(t, deliveryBody("pypi", "hosted", "internal", map[string]any{"delivery_mode": "redirect"}))
	path := registriesPath + "/" + r.ID

	rec := e.do(http.MethodPatch, path, "tok-reader", map[string]any{"settings": map[string]any{"delivery_mode": "proxy"}})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("reader PATCH: status %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodPost, registriesPath, "tok-reader", deliveryBody("pypi", "hosted", "x", map[string]any{"delivery_mode": "redirect"})); rec.Code != http.StatusForbidden {
		t.Fatalf("reader POST: status %d, want 403", rec.Code)
	}
	got := e.getRegistry(t, "tok-reader", r.ID)
	if got.Delivery == nil || got.Delivery.Mode != "redirect" || got.Delivery.Effective != "redirect" || got.DeliveryCapability == nil {
		t.Fatalf("reader GET: delivery = %+v capability = %+v", got.Delivery, got.DeliveryCapability)
	}
	if got.Settings["delivery_mode"] != "redirect" {
		t.Fatalf("the rejected PATCH changed settings: %v", got.Settings)
	}
	if n := len(e.deliveryActions(audit.ActionRegistryDeliveryMode)); n != 1 {
		t.Fatalf("%d delivery audit events, want only the create", n)
	}
}

func TestRegistries_DeliveryModeAudit(t *testing.T) {
	const action = audit.ActionRegistryDeliveryMode

	t.Run("create with redirect is one event", func(t *testing.T) {
		e := presignEnv(t, nil)
		e.mustCreate(t, deliveryBody("pypi", "hosted", "internal", map[string]any{"delivery_mode": "redirect"}))
		events := e.deliveryActions(action)
		if len(events) != 1 || auditFieldJSON(events[0], "changes") != `{"delivery_mode":{"new":"redirect","old":null}}` {
			t.Fatalf("events = %+v, want one with delivery_mode=redirect", events)
		}
		if events[0].Metadata["slug"] != "internal" || events[0].TenantID != "t1" {
			t.Fatalf("event = %+v, want it to identify the registry and tenant", events[0])
		}
	})

	t.Run("create with proxy or nothing is silent", func(t *testing.T) {
		e := presignEnv(t, nil)
		e.mustCreate(t, deliveryBody("pypi", "hosted", "explicit-proxy", map[string]any{"delivery_mode": "proxy"}))
		e.mustCreate(t, deliveryBody("npm", "hosted", "unset", nil))
		if n := len(e.deliveryActions(action)); n != 0 {
			t.Fatalf("%d delivery audit events, want none", n)
		}
	})

	t.Run("update", func(t *testing.T) {
		e := presignEnv(t, nil)
		r := e.mustCreate(t, deliveryBody("pypi", "hosted", "internal", map[string]any{"delivery_mode": "proxy"}))

		e.patchSettings(t, r.ID, map[string]any{"delivery_mode": "redirect"})
		events := e.deliveryActions(action)
		if len(events) != 1 || auditFieldJSON(events[0], "changes") != `{"delivery_mode":{"new":"redirect","old":"proxy"}}` {
			t.Fatalf("after proxy -> redirect: events = %+v", events)
		}

		e.patchSettings(t, r.ID, map[string]any{"delivery_mode": "redirect"})
		if n := len(e.deliveryActions(action)); n != 1 {
			t.Fatalf("an unchanged mode wrote %d events in total, want 1", n)
		}

		e.patchSettings(t, r.ID, map[string]any{})
		events = e.deliveryActions(action)
		if len(events) != 2 || auditFieldJSON(events[1], "changes") != `{"delivery_mode":{"new":null,"old":"redirect"}}` {
			t.Fatalf("after redirect -> unset: events = %+v", events)
		}

		e.patchSettings(t, r.ID, map[string]any{})
		if n := len(e.deliveryActions(action)); n != 2 {
			t.Fatalf("unset -> unset wrote an event: %d in total", n)
		}

		e.patchSettings(t, r.ID, map[string]any{"delivery_mode": "proxy"})
		events = e.deliveryActions(action)
		if len(events) != 3 || auditFieldJSON(events[2], "changes") != `{"delivery_mode":{"new":"proxy","old":null}}` {
			t.Fatalf("after unset -> proxy: events = %+v", events)
		}
	})

	t.Run("a display name change is not a delivery change", func(t *testing.T) {
		e := presignEnv(t, nil)
		r := e.mustCreate(t, deliveryBody("pypi", "hosted", "internal", map[string]any{"delivery_mode": "redirect"}))
		rec := e.do(http.MethodPatch, registriesPath+"/"+r.ID, "tok-admin", map[string]any{"display_name": "Internal"})
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		if n := len(e.deliveryActions(action)); n != 1 {
			t.Fatalf("%d delivery events, want 1 (the create)", n)
		}
	})
}

func TestRegistries_DeliveryInheritsFromTheTenant(t *testing.T) {
	tenantRedirect := map[string]any{"delivery_mode": "redirect"}

	t.Run("an unset registry follows the tenant", func(t *testing.T) {
		e := presignEnv(t, tenantRedirect)
		r := e.mustCreate(t, deliveryBody("pypi", "hosted", "internal", nil))
		want := registries.EffectiveDelivery{Mode: "redirect", Source: "tenant", Effective: "redirect"}
		if r.Delivery == nil || *r.Delivery != want {
			t.Fatalf("delivery = %+v, want %+v", r.Delivery, want)
		}
		if got := e.getRegistry(t, "tok-reader", r.ID); got.Delivery == nil || *got.Delivery != want {
			t.Fatalf("GET delivery = %+v, want %+v", got.Delivery, want)
		}
		if n := len(e.deliveryActions(audit.ActionRegistryDeliveryMode)); n != 0 {
			t.Fatalf("inheriting wrote %d delivery audit events", n)
		}
	})

	t.Run("a registry setting overrides the tenant in both directions", func(t *testing.T) {
		e := presignEnv(t, tenantRedirect)
		r := e.mustCreate(t, deliveryBody("pypi", "hosted", "internal", map[string]any{"delivery_mode": "proxy"}))
		want := registries.EffectiveDelivery{Mode: "proxy", Source: "registry", Effective: "proxy"}
		if r.Delivery == nil || *r.Delivery != want {
			t.Fatalf("delivery = %+v, want %+v", r.Delivery, want)
		}
		r = e.patchSettings(t, r.ID, map[string]any{})
		if r.Delivery == nil || r.Delivery.Mode != "redirect" || r.Delivery.Source != "tenant" {
			t.Fatalf("after unsetting: delivery = %+v, want inherited redirect", r.Delivery)
		}

		e = presignEnv(t, map[string]any{"delivery_mode": "proxy"})
		r = e.mustCreate(t, deliveryBody("pypi", "hosted", "internal", map[string]any{"delivery_mode": "redirect"}))
		if r.Delivery == nil || r.Delivery.Mode != "redirect" || r.Delivery.Source != "registry" || r.Delivery.Effective != "redirect" {
			t.Fatalf("registry redirect over tenant proxy: delivery = %+v", r.Delivery)
		}
	})

	t.Run("an inherited redirect on a proxy-only registry streams with a reason and a warning", func(t *testing.T) {
		e := presignEnv(t, tenantRedirect)
		r := e.mustCreate(t, deliveryBody("apk", "mirror", "alpine", nil))
		if r.Delivery == nil || r.Delivery.Mode != "redirect" || r.Delivery.Source != "tenant" || r.Delivery.Effective != "proxy" || r.Delivery.Reason == "" {
			t.Fatalf("delivery = %+v, want redirect from the tenant, effective proxy with a reason", r.Delivery)
		}
		if r.DeliveryCapability == nil || r.DeliveryCapability.Redirect || r.DeliveryCapability.ProxyOnlyReason == "" {
			t.Fatalf("delivery_capability = %+v, want proxy only", r.DeliveryCapability)
		}
		if !hasDeliveryWarning(r.Warnings) {
			t.Fatalf("warnings = %v, want the delivery warning", r.Warnings)
		}
	})

	t.Run("storage that cannot presign falls back to proxy", func(t *testing.T) {
		e := deliveryEnv(t, storagetest.Shared{Store: memstore.New()}, tenantRedirect)
		r := e.mustCreate(t, deliveryBody("pypi", "hosted", "internal", nil))
		if r.Delivery == nil || r.Delivery.Mode != "redirect" || r.Delivery.Effective != "proxy" || !strings.Contains(r.Delivery.Reason, "public endpoint") {
			t.Fatalf("delivery = %+v, want redirect configured, proxy effective, a public-endpoint reason", r.Delivery)
		}
		if !hasDeliveryWarning(r.Warnings) {
			t.Fatalf("warnings = %v, want the delivery warning", r.Warnings)
		}
		// The same registry on storage that can presign redirects with no warning.
		e = presignEnv(t, tenantRedirect)
		r = e.mustCreate(t, deliveryBody("pypi", "hosted", "internal", nil))
		if r.Delivery == nil || r.Delivery.Effective != "redirect" || r.Delivery.Reason != "" || hasDeliveryWarning(r.Warnings) {
			t.Fatalf("presigning storage: delivery = %+v warnings = %v", r.Delivery, r.Warnings)
		}
	})

	t.Run("a tenant without storage warns about storage and still reports delivery", func(t *testing.T) {
		e := deliveryEnv(t, storagetest.None{}, tenantRedirect)
		r := e.mustCreate(t, deliveryBody("pypi", "hosted", "internal", nil))
		if r.Delivery == nil || r.Delivery.Mode != "redirect" || r.Delivery.Effective != "proxy" {
			t.Fatalf("delivery = %+v, want redirect configured, proxy effective", r.Delivery)
		}
		var storageWarning bool
		for _, w := range r.Warnings {
			if strings.Contains(strings.ToLower(w), "storage") && !strings.Contains(w, "Delivery mode") {
				storageWarning = true
			}
		}
		if !storageWarning {
			t.Fatalf("warnings = %v, want one about missing storage", r.Warnings)
		}
	})

	t.Run("no gateway leaves the computed delivery out", func(t *testing.T) {
		e := newRegistryEnv(t)
		r := e.mustCreate(t, deliveryBody("pypi", "hosted", "internal", map[string]any{"delivery_mode": "redirect"}))
		if r.Delivery != nil {
			t.Fatalf("delivery = %+v, want it omitted without an environment", r.Delivery)
		}
		if r.DeliveryCapability == nil {
			t.Fatal("delivery_capability is always present")
		}
	})

	t.Run("listing carries delivery for every registry", func(t *testing.T) {
		e := presignEnv(t, tenantRedirect)
		e.mustCreate(t, deliveryBody("pypi", "hosted", "internal", nil))
		e.mustCreate(t, deliveryBody("apk", "mirror", "alpine", nil))
		rec := e.do(http.MethodGet, registriesPath, "tok-reader", nil)
		var page struct {
			Data []registries.Registry `json:"data"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &page) != nil || len(page.Data) != 2 {
			t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
		}
		for _, r := range page.Data {
			if r.Delivery == nil || r.Delivery.Mode != "redirect" || r.DeliveryCapability == nil {
				t.Fatalf("%s: delivery = %+v capability = %+v", r.Slug, r.Delivery, r.DeliveryCapability)
			}
		}
	})
}

func hasDeliveryWarning(warnings []string) bool {
	for _, w := range warnings {
		if strings.HasPrefix(w, "Delivery mode is redirect but downloads are proxied") {
			return true
		}
	}
	return false
}

func TestTenantSettings_DeliveryMode(t *testing.T) {
	put := func(t *testing.T, settings map[string]any) (*httptest.ResponseRecorder, *recordingAuditStore) {
		t.Helper()
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}, Audit: auditLogger}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/settings", adminJSONBody(settingsRequest{Settings: settings}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "admin-1"})
		putTenantSettingsHandler(deps)(c)
		return rec, auditStore
	}

	for _, mode := range []string{"redirect", "proxy"} {
		t.Run(mode, func(t *testing.T) {
			rec, store := put(t, map[string]any{"delivery_mode": mode, "fetch_mode": "direct"})
			if rec.Code != http.StatusNoContent {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if len(store.events) != 1 || store.events[0].Action != audit.ActionTenantSettingsUpdate {
				t.Fatalf("events = %+v, want one tenant settings update", store.events)
			}
			ev := store.events[0]
			if auditFieldJSON(ev, "keys") != `["delivery_mode","fetch_mode"]` ||
				auditFieldJSON(ev, "changes") != `{"delivery_mode":{"new":"`+mode+`","old":null},"fetch_mode":{"new":"direct","old":null}}` {
				t.Fatalf("metadata = %v, want the keys and delivery_mode=%s", ev.Metadata, mode)
			}
		})
	}

	t.Run("settings without a delivery mode record only the keys", func(t *testing.T) {
		rec, store := put(t, map[string]any{"fetch_mode": "direct"})
		if rec.Code != http.StatusNoContent || len(store.events) != 1 {
			t.Fatalf("status %d, events %+v", rec.Code, store.events)
		}
		if ev := store.events[0]; ev.Detail != "" || auditFieldJSON(ev, "keys") != `["fetch_mode"]` {
			t.Fatalf("event = %+v, want keys=[fetch_mode]", ev)
		}
	})

	for _, bad := range []any{"auto", "direct", "", 1, true} {
		t.Run("invalid "+toJSON(bad), func(t *testing.T) {
			rec, store := put(t, map[string]any{"delivery_mode": bad})
			requireDeliveryFieldError(t, rec, "delivery_mode")
			if len(store.events) != 0 {
				t.Fatalf("a rejected write recorded %+v", store.events)
			}
		})
	}
}

func TestOrgSettings_DeliveryMode(t *testing.T) {
	put := func(t *testing.T, settings map[string]any) (*httptest.ResponseRecorder, *recordingAuditStore) {
		t.Helper()
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Org: &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}, Audit: auditLogger}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/organizations/org1/settings", adminJSONBody(settingsRequest{Settings: settings}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
		c.Set(principalContextKey, withOrgRolePermissions(auth.Principal{OrganizationID: "org1", UserID: "admin-1"}, tenancy.OrgRoleOwner))
		putOrgSettingsHandler(deps)(c)
		return rec, auditStore
	}

	for _, mode := range []string{"redirect", "proxy"} {
		t.Run(mode, func(t *testing.T) {
			rec, store := put(t, map[string]any{"delivery_mode": mode})
			if rec.Code != http.StatusNoContent {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if len(store.events) != 1 || store.events[0].Action != audit.ActionOrganizationSettingsUpdate {
				t.Fatalf("events = %+v, want one organization settings update", store.events)
			}
			ev := store.events[0]
			if auditFieldJSON(ev, "keys") != `["delivery_mode"]` ||
				auditFieldJSON(ev, "changes") != `{"delivery_mode":{"new":"`+mode+`","old":null}}` {
				t.Fatalf("metadata = %v, want the keys and delivery_mode=%s", ev.Metadata, mode)
			}
		})
	}

	for _, bad := range []any{"auto", "direct", "", 1, true} {
		t.Run("invalid "+toJSON(bad), func(t *testing.T) {
			rec, store := put(t, map[string]any{"delivery_mode": bad})
			requireDeliveryFieldError(t, rec, "delivery_mode")
			if len(store.events) != 0 {
				t.Fatalf("a rejected write recorded %+v", store.events)
			}
		})
	}
}

func TestDeliveryCapabilitiesEndpoint(t *testing.T) {
	e := presignEnv(t, nil)
	rec := e.do(http.MethodGet, "/api/v1/delivery-capabilities", "tok-reader", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data []registries.DeliveryCapabilityEntry `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	type key struct {
		eco  ecosystem.Ecosystem
		kind registries.Kind
		addr registries.Addressing
	}
	got := map[key]registries.DeliveryCapability{}
	for _, entry := range body.Data {
		got[key{entry.Ecosystem, entry.Kind, entry.Addressing}] = entry.Capability
	}
	if len(got) != len(body.Data) {
		t.Fatalf("duplicate entries in %d rows", len(body.Data))
	}
	want := 0
	for _, eco := range ecosystem.All {
		addressings := []registries.Addressing{}
		if string(eco) == string(ecosystem.Helm) {
			addressings = append(addressings, registries.AddressingPath, registries.AddressingHostname)
		} else {
			a, _ := registries.AddressingFor(eco, nil)
			addressings = append(addressings, a)
		}
		for _, kind := range registries.KindsFor(eco) {
			for _, a := range addressings {
				want++
				c, ok := got[key{eco, kind, a}]
				if !ok {
					t.Errorf("no entry for %s %s (%s)", eco, kind, a)
					continue
				}
				if string(eco) == string(ecosystem.Apk) && (c.Redirect || c.ProxyOnlyReason == "") {
					t.Errorf("apk %s: %+v, want redirect false with a proxy_only_reason", kind, c)
				}
				if !c.Redirect && c.ProxyOnlyReason == "" {
					t.Errorf("%s %s (%s) is proxy only without a reason", eco, kind, a)
				}
			}
		}
	}
	if len(got) != want {
		t.Fatalf("%d entries, want %d", len(got), want)
	}
	if c := got[key{ecosystem.Helm, registries.KindMirror, registries.AddressingPath}]; c.Redirect {
		t.Errorf("classic helm: %+v, want proxy only", c)
	}
	if c := got[key{ecosystem.Helm, registries.KindMirror, registries.AddressingHostname}]; !c.Redirect {
		t.Errorf("oci helm: %+v, want redirect", c)
	}

	if rec := e.do(http.MethodGet, "/api/v1/delivery-capabilities", "bad-token", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: status %d, want 401", rec.Code)
	}
}
