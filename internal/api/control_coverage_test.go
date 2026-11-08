package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/controlcoverage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// An override for an ecosystem its control does not cover is accepted, and the
// response names it. One that does something where it applies, or that sets
// nothing (zero days, mode off), is not reported.
func TestSettingsWrite_UncoveredOverridesAreAcceptedAndReported(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"minimum age for docker", `{"settings":{"min_age_overrides":{"docker":7,"npm":7}}}`, "min_age_overrides.docker"},
		{"signature policy for pypi", `{"settings":{"signature_policy_overrides":{"pypi":"require","npm":"warn"}}}`, "signature_policy_overrides.pypi"},
		{"attestation policy for cargo", `{"settings":{"attestation_policy_overrides":{"cargo":"warn","npm":"require"}}}`, "attestation_policy_overrides.cargo"},
		{"several, in order", `{"settings":{"min_age_overrides":{"docker":3},"signature_policy_overrides":{"rubygems":"warn"}}}`, "min_age_overrides.docker,signature_policy_overrides.rubygems"},
		{"zero days and mode off do nothing anywhere", `{"settings":{"min_age_overrides":{"docker":0},"signature_policy_overrides":{"pypi":"off"}}}`, ""},
		{"covered ecosystems only", `{"settings":{"min_age_overrides":{"npm":7,"cargo":2,"terraform":7,"helm":7,"apt":7,"apk":7,"rpm":7},"signature_policy_overrides":{"go":"require"},"attestation_policy_overrides":{"helm":"warn"}}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := putTenantSettingsRaw(t, tc.body)
			if rec.Code != http.StatusNoContent {
				t.Fatalf("status = %d, want 204: the write must not be refused (body: %s)", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("X-Kurra-Uncovered-Settings"); got != tc.want {
				t.Fatalf("X-Kurra-Uncovered-Settings = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestControlCoverageEndpoint(t *testing.T) {
	e := presignEnv(t, nil)
	rec := e.do(http.MethodGet, "/api/v1/control-coverage", "tok-reader", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data []struct {
			Ecosystem string `json:"ecosystem"`
			Controls  []struct {
				Control string `json:"control"`
				Name    string `json:"name"`
				Level   string `json:"level"`
				Detail  string `json:"detail"`
			} `json:"controls"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}

	if len(body.Data) != len(registries.Ecosystems) {
		t.Fatalf("%d ecosystems, want %d", len(body.Data), len(registries.Ecosystems))
	}
	for i, row := range body.Data {
		if row.Ecosystem != string(registries.Ecosystems[i]) {
			t.Errorf("row %d is %s, want %s: the order is registries.Ecosystems", i, row.Ecosystem, registries.Ecosystems[i])
		}
		if len(row.Controls) != len(controlcoverage.Controls) {
			t.Fatalf("%s has %d controls, want %d", row.Ecosystem, len(row.Controls), len(controlcoverage.Controls))
		}
		for j, c := range row.Controls {
			want := controlcoverage.For(ecosystem.Ecosystem(row.Ecosystem), controlcoverage.Controls[j])
			if c.Control != string(controlcoverage.Controls[j]) || c.Name == "" || c.Level != string(want.Level) || c.Detail != want.Detail {
				t.Errorf("%s %d = %+v, want the table's %+v", row.Ecosystem, j, c, want)
			}
		}
	}

	byKey := map[string]string{}
	for _, row := range body.Data {
		for _, c := range row.Controls {
			byKey[row.Ecosystem+"/"+c.Control] = c.Level
		}
	}
	for key, want := range map[string]string{
		"npm/reputation":               "covered",
		"go/reputation":                "covered",
		"apt/reputation":               "not_covered",
		"docker/minimum_age":           "not_covered",
		"apt/minimum_age":              "covered",
		"apk/minimum_age":              "covered",
		"rpm/minimum_age":              "covered",
		"terraform/minimum_age":        "covered",
		"helm/minimum_age":             "partial",
		"cargo/minimum_age":            "covered",
		"helm/build_attestation":       "partial",
		"docker/advisory":              "partial",
		"helm/advisory":                "not_covered",
		"rubygems/license":             "covered",
		"composer/license":             "covered",
		"apk/license":                  "covered",
		"rpm/license":                  "covered",
		"apt/license":                  "not_covered",
		"docker/license":               "not_covered",
		"maven/registry_signature":     "covered",
		"pypi/registry_signature":      "not_covered",
		"pypi/build_attestation":       "covered",
		"terraform/registry_signature": "covered",
		"helm/registry_signature":      "covered",
		"cargo/registry_signature":     "not_covered",
		"composer/registry_signature":  "not_covered",
	} {
		if byKey[key] != want {
			t.Errorf("%s = %q, want %q", key, byKey[key], want)
		}
	}

	if rec := e.do(http.MethodGet, "/api/v1/control-coverage", "bad-token", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: status %d, want 401", rec.Code)
	}
}
