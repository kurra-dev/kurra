package registries

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

func TestDeliveryCapabilities_ListsEveryEcosystemKindAndAddressing(t *testing.T) {
	type key struct {
		eco  string
		kind Kind
		addr Addressing
	}
	seen := map[key]int{}
	helm := 0
	for _, e := range DeliveryCapabilities() {
		seen[key{string(e.Ecosystem), e.Kind, e.Addressing}]++
		if e.Ecosystem == ecosystem.Helm {
			helm++
		}
	}
	for _, r := range deliveryShapes() {
		if n := seen[key{string(r.Ecosystem), r.Kind, r.Addressing}]; n != 1 {
			t.Errorf("%s %s (%s) listed %d times, want 1", r.Ecosystem, r.Kind, r.Addressing, n)
		}
	}
	if want := len(deliveryShapes()); len(seen) != want {
		t.Errorf("%d distinct entries, want %d", len(seen), want)
	}
	// Helm is listed as a classic path-addressed form and an OCI
	// hostname-addressed one, for each kind.
	if helm != 4 {
		t.Errorf("helm listed %d times, want 4", helm)
	}
}

func TestRegistryMarshalJSON_Delivery(t *testing.T) {
	decode := func(t *testing.T, r Registry) map[string]json.RawMessage {
		t.Helper()
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	t.Run("capability is always present, delivery needs an environment", func(t *testing.T) {
		m := decode(t, Registry{Ecosystem: ecosystem.PyPI, Kind: KindHosted, Addressing: AddressingPath})
		if _, ok := m["delivery_capability"]; !ok {
			t.Fatal("no delivery_capability without an environment")
		}
		if _, ok := m["delivery"]; ok {
			t.Fatal("delivery present without an environment")
		}
	})

	t.Run("an environment adds the resolved delivery", func(t *testing.T) {
		r := Registry{
			Ecosystem: ecosystem.PyPI, Kind: KindHosted, Addressing: AddressingPath,
			Environment: &Environment{StorageConfigured: true, CanPresign: true, TenantSettings: map[string]any{SettingDeliveryMode: DeliveryRedirect}},
		}
		m := decode(t, r)
		var d EffectiveDelivery
		if err := json.Unmarshal(m["delivery"], &d); err != nil {
			t.Fatalf("delivery: %v (%s)", err, m["delivery"])
		}
		want := EffectiveDelivery{Mode: DeliveryRedirect, Source: DeliverySourceTenant, Effective: DeliveryRedirect}
		if d != want {
			t.Fatalf("delivery = %+v, want %+v", d, want)
		}
		if _, ok := m["warnings"]; ok {
			t.Fatalf("warnings = %s, want none", m["warnings"])
		}
	})

	t.Run("redirect that is not used adds a warning", func(t *testing.T) {
		r := Registry{
			Ecosystem: ecosystem.PyPI, Kind: KindHosted, Addressing: AddressingPath,
			Settings:    map[string]any{SettingDeliveryMode: DeliveryRedirect},
			Environment: &Environment{StorageConfigured: true, CanPresign: false},
		}
		m := decode(t, r)
		var warnings []string
		if err := json.Unmarshal(m["warnings"], &warnings); err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "redirect") {
			t.Fatalf("warnings = %s, want the delivery warning", m["warnings"])
		}
	})

	t.Run("a proxy-only capability reports why", func(t *testing.T) {
		m := decode(t, Registry{Ecosystem: ecosystem.Apk, Kind: KindMirror, Addressing: AddressingPath})
		var c DeliveryCapability
		if err := json.Unmarshal(m["delivery_capability"], &c); err != nil || c.Redirect || c.ProxyOnlyReason == "" {
			t.Fatalf("delivery_capability = %s (err %v)", m["delivery_capability"], err)
		}
	})
}
