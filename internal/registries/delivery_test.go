package registries

import (
	"errors"
	"strings"
	"testing"
)

// deliveryShapes enumerates every ecosystem, kind and addressing a registry
// can have.
func deliveryShapes() []Registry {
	var out []Registry
	for _, eco := range Ecosystems {
		for _, kind := range []Kind{KindMirror, KindHosted} {
			addressings := []Addressing{}
			if eco == Helm {
				addressings = append(addressings, AddressingPath, AddressingHostname)
			} else {
				a, _ := AddressingFor(eco, nil)
				addressings = append(addressings, a)
			}
			for _, a := range addressings {
				out = append(out, Registry{Ecosystem: eco, Kind: kind, Addressing: a})
			}
		}
	}
	return out
}

func TestDeliveryCapability_EveryEcosystemAndKindHasAnEntry(t *testing.T) {
	for _, r := range deliveryShapes() {
		c, ok := DeliveryCapabilityFor(r.Ecosystem, r.Kind, r.Addressing)
		if !ok {
			t.Errorf("%s %s (%s) has no delivery capability", r.Ecosystem, r.Kind, r.Addressing)
			continue
		}
		if c.Redirect && len(c.RedirectableRoutes) == 0 {
			t.Errorf("%s %s (%s) redirects but names no redirectable route", r.Ecosystem, r.Kind, r.Addressing)
		}
		if !c.Redirect && c.ProxyOnlyReason == "" {
			t.Errorf("%s %s (%s) is proxy only without a reason", r.Ecosystem, r.Kind, r.Addressing)
		}
	}
}

func TestDeliveryCapability_ProxyOnlyEcosystems(t *testing.T) {
	cases := []struct {
		eco        string
		addressing Addressing
		redirect   bool
	}{
		{Apk, AddressingPath, false},
		{Helm, AddressingPath, false},
		{Helm, AddressingHostname, true},
		{Docker, AddressingHostname, true},
		{PyPI, AddressingPath, true},
	}
	for _, tc := range cases {
		for _, kind := range []Kind{KindMirror, KindHosted} {
			c, _ := DeliveryCapabilityFor(tc.eco, kind, tc.addressing)
			if c.Redirect != tc.redirect {
				t.Errorf("%s %s (%s): redirect = %v, want %v", tc.eco, kind, tc.addressing, c.Redirect, tc.redirect)
			}
		}
	}
}

func TestValidateSettings_DeliveryMode(t *testing.T) {
	for _, r := range deliveryShapes() {
		settings := func(mode any) map[string]any {
			s := map[string]any{SettingDeliveryMode: mode}
			if r.Ecosystem == Helm && r.Addressing == AddressingHostname {
				s[SettingHelmOCI] = true
			}
			return s
		}
		c, _ := DeliveryCapabilityFor(r.Ecosystem, r.Kind, r.Addressing)
		name := r.Ecosystem + "/" + string(r.Kind) + "/" + string(r.Addressing)
		t.Run(name, func(t *testing.T) {
			if err := ValidateSettings(r.Ecosystem, r.Kind, settings(DeliveryProxy)); err != nil {
				t.Fatalf("proxy refused: %v", err)
			}
			err := ValidateSettings(r.Ecosystem, r.Kind, settings(DeliveryRedirect))
			if c.Redirect && err != nil {
				t.Fatalf("redirect refused: %v", err)
			}
			if !c.Redirect {
				var se *SettingsError
				if !errors.As(err, &se) || se.Key != SettingDeliveryMode || !strings.Contains(se.Message, c.ProxyOnlyReason) {
					t.Fatalf("redirect on a proxy-only registry: err = %v, want a delivery_mode error naming the reason", err)
				}
			}
			for _, bad := range []any{"auto", "stream", "direct", "", 1, true} {
				var se *SettingsError
				if err := ValidateSettings(r.Ecosystem, r.Kind, settings(bad)); !errors.As(err, &se) || se.Key != SettingDeliveryMode {
					t.Fatalf("delivery_mode %#v: err = %v, want a delivery_mode error", bad, err)
				}
			}
		})
	}
}

func TestEffectiveDeliveryMode(t *testing.T) {
	docker := Registry{Ecosystem: Docker, Kind: KindMirror, Addressing: AddressingHostname}
	withMode := func(r Registry, mode string) Registry {
		r.Settings = map[string]any{SettingDeliveryMode: mode}
		return r
	}
	apk := Registry{Ecosystem: Apk, Kind: KindHosted, Addressing: AddressingPath}
	tenantRedirect := map[string]any{SettingDeliveryMode: DeliveryRedirect}
	tenantProxy := map[string]any{SettingDeliveryMode: DeliveryProxy}

	cases := []struct {
		name       string
		reg        Registry
		tenant     map[string]any
		canPresign bool
		want       EffectiveDelivery
	}{
		{"nothing set is proxy", docker, nil, true,
			EffectiveDelivery{Mode: DeliveryProxy, Source: DeliverySourceDefault, Effective: DeliveryProxy}},
		{"tenant redirect is inherited", docker, tenantRedirect, true,
			EffectiveDelivery{Mode: DeliveryRedirect, Source: DeliverySourceTenant, Effective: DeliveryRedirect}},
		{"registry proxy beats tenant redirect", withMode(docker, DeliveryProxy), tenantRedirect, true,
			EffectiveDelivery{Mode: DeliveryProxy, Source: DeliverySourceRegistry, Effective: DeliveryProxy}},
		{"registry redirect beats tenant proxy", withMode(docker, DeliveryRedirect), tenantProxy, true,
			EffectiveDelivery{Mode: DeliveryRedirect, Source: DeliverySourceRegistry, Effective: DeliveryRedirect}},
		{"an invalid tenant value is ignored", docker, map[string]any{SettingDeliveryMode: "auto"}, true,
			EffectiveDelivery{Mode: DeliveryProxy, Source: DeliverySourceDefault, Effective: DeliveryProxy}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := EffectiveDeliveryMode(tc.reg, tc.tenant, tc.canPresign); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}

	t.Run("redirect without presigning storage is proxied with a reason", func(t *testing.T) {
		got := EffectiveDeliveryMode(withMode(docker, DeliveryRedirect), nil, false)
		if got.Mode != DeliveryRedirect || got.Effective != DeliveryProxy || !strings.Contains(got.Reason, "presigned") {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("an inherited redirect on a proxy-only registry is proxied with the client reason", func(t *testing.T) {
		got := EffectiveDeliveryMode(apk, tenantRedirect, true)
		c, _ := DeliveryCapabilityFor(Apk, KindHosted, AddressingPath)
		if got.Source != DeliverySourceTenant || got.Effective != DeliveryProxy || got.Reason != c.ProxyOnlyReason {
			t.Fatalf("got %+v", got)
		}
	})
}
