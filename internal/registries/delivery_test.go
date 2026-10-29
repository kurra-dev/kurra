package registries

import (
	"errors"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// deliveryShapes enumerates every ecosystem, kind and addressing a registry
// can have.
func deliveryShapes() []Registry {
	var out []Registry
	for _, eco := range Ecosystems {
		for _, kind := range []Kind{KindMirror, KindHosted} {
			addressings := []Addressing{}
			if eco == ecosystem.Helm {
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
		eco        ecosystem.Ecosystem
		addressing Addressing
		redirect   bool
	}{
		{ecosystem.Apk, AddressingPath, false},
		{ecosystem.Helm, AddressingPath, false},
		{ecosystem.Helm, AddressingHostname, true},
		{ecosystem.Docker, AddressingHostname, true},
		{ecosystem.PyPI, AddressingPath, true},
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
			if r.Ecosystem == ecosystem.Helm && r.Addressing == AddressingHostname {
				s[SettingHelmOCI] = true
			}
			return s
		}
		c, _ := DeliveryCapabilityFor(r.Ecosystem, r.Kind, r.Addressing)
		name := string(r.Ecosystem) + "/" + string(r.Kind) + "/" + string(r.Addressing)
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
	docker := Registry{Ecosystem: ecosystem.Docker, Kind: KindMirror, Addressing: AddressingHostname}
	withMode := func(r Registry, mode string) Registry {
		r.Settings = map[string]any{SettingDeliveryMode: mode}
		return r
	}
	apk := Registry{Ecosystem: ecosystem.Apk, Kind: KindHosted, Addressing: AddressingPath}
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
		if got.Mode != DeliveryRedirect || got.Effective != DeliveryProxy || !strings.Contains(got.Reason, "public endpoint") {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("an inherited redirect on a proxy-only registry is proxied with the client reason", func(t *testing.T) {
		got := EffectiveDeliveryMode(apk, tenantRedirect, true)
		c, _ := DeliveryCapabilityFor(ecosystem.Apk, KindHosted, AddressingPath)
		if got.Source != DeliverySourceTenant || got.Effective != DeliveryProxy || got.Reason != c.ProxyOnlyReason {
			t.Fatalf("got %+v", got)
		}
	})
}

func TestRedirectsRequest_ClientExceptions(t *testing.T) {
	npmRedirect := Registry{Ecosystem: ecosystem.NPM, Kind: KindMirror, Addressing: AddressingPath,
		Settings: map[string]any{SettingDeliveryMode: DeliveryRedirect}}
	cases := []struct {
		userAgent string
		redirect  bool
	}{
		{"npm/10.8.2 node/v20.18.0 linux x64 workspaces/false", true},
		{"pnpm/9.15.0 npm/? node/v24.0.0 linux x64", true},
		{"yarn/4.5.3 npm/? node/v24.0.0 linux x64", true},
		{"yarn/2.4.3 npm/? node/v20.18.0 linux x64", true},
		{"", true},
		{"yarn/1.22.22 npm/? node/v20.18.0 linux x64", false},
		{"yarn/1.0.0", false},
	}
	for _, tc := range cases {
		if got := RedirectsRequest(npmRedirect, nil, tc.userAgent); got != tc.redirect {
			t.Errorf("RedirectsRequest(npm, %q) = %v, want %v", tc.userAgent, got, tc.redirect)
		}
	}
	if reason, ok := ClientAlwaysStreamed(ecosystem.NPM, "yarn/1.22.22 npm/? node/v20.18.0 linux x64"); !ok || !strings.Contains(reason, "Yarn 1") {
		t.Fatalf("ClientAlwaysStreamed(yarn 1) = %q, %v", reason, ok)
	}

	t.Run("the exception is per ecosystem", func(t *testing.T) {
		pypi := Registry{Ecosystem: ecosystem.PyPI, Kind: KindMirror, Addressing: AddressingPath,
			Settings: map[string]any{SettingDeliveryMode: DeliveryRedirect}}
		if !RedirectsRequest(pypi, nil, "yarn/1.22.22") {
			t.Fatal("a Yarn 1 User-Agent on a PyPI registry should not change its delivery")
		}
	})
	t.Run("proxy mode stays proxy for every client", func(t *testing.T) {
		npmProxy := npmRedirect
		npmProxy.Settings = map[string]any{SettingDeliveryMode: DeliveryProxy}
		if RedirectsRequest(npmProxy, nil, "npm/10.8.2") {
			t.Fatal("proxy mode redirected")
		}
	})
}
