package advisory_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/advisory"
)

func TestParseQuickRequest_FlattensNestedTreeAndCounts(t *testing.T) {
	body := []byte(`{
		"name": "test",
		"version": "1.0.0",
		"requires": {"left-pad": "1.3.0"},
		"dependencies": {
			"left-pad": {"version": "1.3.0"},
			"lodash": {
				"version": "4.17.4",
				"dev": true,
				"dependencies": {
					"tiny-dep": {"version": "0.1.0", "optional": true}
				}
			}
		}
	}`)

	pairs, counts, err := advisory.ParseQuickRequest(body)
	if err != nil {
		t.Fatalf("ParseQuickRequest: %v", err)
	}

	want := map[advisory.NameVersion]bool{
		{Name: "left-pad", Version: "1.3.0"}: true,
		{Name: "lodash", Version: "4.17.4"}:  true,
		{Name: "tiny-dep", Version: "0.1.0"}: true,
	}
	if len(pairs) != len(want) {
		t.Fatalf("pairs = %v, want keys of %v", pairs, want)
	}
	for _, p := range pairs {
		if !want[p] {
			t.Errorf("unexpected pair %v", p)
		}
	}

	if counts.TotalDependencies != 3 {
		t.Errorf("TotalDependencies = %d, want 3", counts.TotalDependencies)
	}
	if counts.Dependencies != 1 {
		t.Errorf("Dependencies (prod) = %d, want 1 (left-pad)", counts.Dependencies)
	}
	if counts.DevDependencies != 1 {
		t.Errorf("DevDependencies = %d, want 1 (lodash)", counts.DevDependencies)
	}
	if counts.OptionalDependencies != 1 {
		t.Errorf("OptionalDependencies = %d, want 1 (tiny-dep)", counts.OptionalDependencies)
	}
}

func TestParseQuickRequest_CleanSingleDependency(t *testing.T) {
	// The exact live-verified example from registry.npmjs.org.
	body := []byte(`{"name":"test","version":"1.0.0","requires":{"left-pad":"1.3.0"},"dependencies":{"left-pad":{"version":"1.3.0"}}}`)

	pairs, counts, err := advisory.ParseQuickRequest(body)
	if err != nil {
		t.Fatalf("ParseQuickRequest: %v", err)
	}
	if len(pairs) != 1 || pairs[0] != (advisory.NameVersion{Name: "left-pad", Version: "1.3.0"}) {
		t.Fatalf("pairs = %v", pairs)
	}
	if counts != (advisory.DependencyCounts{Dependencies: 1, TotalDependencies: 1}) {
		t.Fatalf("counts = %+v", counts)
	}
}

func TestBuildQuickResponse_CleanTreeMatchesLiveShape(t *testing.T) {
	pairs := []advisory.NameVersion{{Name: "left-pad", Version: "1.3.0"}}
	resolved := map[advisory.NameVersion]json.RawMessage{
		{Name: "left-pad", Version: "1.3.0"}: json.RawMessage(`[]`),
	}
	counts := advisory.DependencyCounts{Dependencies: 1, TotalDependencies: 1}

	out, err := advisory.BuildQuickResponse(pairs, resolved, counts)
	if err != nil {
		t.Fatalf("BuildQuickResponse: %v", err)
	}

	// Matches the live-verified shape exactly, modulo key order (which
	// Go's json.Marshal always emits alphabetically for maps, differing
	// from real upstream's own key order — callers must not depend on
	// wire-level key order, only on decoded structure).
	want := `{"actions":[],"advisories":{},"muted":[],"metadata":{"vulnerabilities":{"critical":0,"high":0,"info":0,"low":0,"moderate":0},"dependencies":1,"devDependencies":0,"optionalDependencies":0,"totalDependencies":1}}`

	var gotDecoded, wantDecoded any
	if err := json.Unmarshal(out, &gotDecoded); err != nil {
		t.Fatalf("unmarshal got: %v", err)
	}
	if err := json.Unmarshal([]byte(want), &wantDecoded); err != nil {
		t.Fatalf("unmarshal want: %v", err)
	}
	gotJSON, _ := json.Marshal(gotDecoded)
	wantJSON, _ := json.Marshal(wantDecoded)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("got  %s\nwant %s", out, want)
	}
}

func TestBuildQuickResponse_SeverityCountsAndDedup(t *testing.T) {
	pairs := []advisory.NameVersion{
		{Name: "lodash", Version: "4.17.4"},
		{Name: "lodash", Version: "4.17.20"}, // shares advisory id 2 with the version above
	}
	resolved := map[advisory.NameVersion]json.RawMessage{
		{Name: "lodash", Version: "4.17.4"}:  json.RawMessage(`[{"id":1,"severity":"critical"},{"id":2,"severity":"high"}]`),
		{Name: "lodash", Version: "4.17.20"}: json.RawMessage(`[{"id":2,"severity":"high"}]`),
	}
	counts := advisory.DependencyCounts{Dependencies: 2, TotalDependencies: 2}

	out, err := advisory.BuildQuickResponse(pairs, resolved, counts)
	if err != nil {
		t.Fatalf("BuildQuickResponse: %v", err)
	}

	var resp struct {
		Advisories map[string]json.RawMessage `json:"advisories"`
		Metadata   struct {
			Vulnerabilities map[string]int `json:"vulnerabilities"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if len(resp.Advisories) != 2 {
		t.Fatalf("expected 2 deduplicated advisories, got %d: %v", len(resp.Advisories), resp.Advisories)
	}
	if _, ok := resp.Advisories["1"]; !ok {
		t.Errorf("expected advisory id 1 present")
	}
	if _, ok := resp.Advisories["2"]; !ok {
		t.Errorf("expected advisory id 2 present")
	}
	if resp.Metadata.Vulnerabilities["critical"] != 1 {
		t.Errorf("critical count = %d, want 1", resp.Metadata.Vulnerabilities["critical"])
	}
	if resp.Metadata.Vulnerabilities["high"] != 1 {
		t.Errorf("high count = %d, want 1 (deduplicated, not counted twice)", resp.Metadata.Vulnerabilities["high"])
	}
}

// TestQuickRoundTrip_ParseResolveBuild drives the full parse → resolve →
// reassemble path against a fake Store/fetch.
func TestQuickRoundTrip_ParseResolveBuild(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		out := make(map[advisory.NameVersion]json.RawMessage)
		for _, p := range pairs {
			if p.Name == "lodash" {
				out[p] = json.RawMessage(`[{"id":42,"severity":"moderate"}]`)
			}
		}
		return out, nil
	})

	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)

	body := []byte(`{"name":"test","version":"1.0.0","dependencies":{"lodash":{"version":"4.17.4"},"left-pad":{"version":"1.3.0","dev":true}}}`)
	pairs, counts, err := advisory.ParseQuickRequest(body)
	if err != nil {
		t.Fatalf("ParseQuickRequest: %v", err)
	}

	resolved, err := r.Resolve(ctx, advisory.EcosystemNPM, pairs, nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	out, err := advisory.BuildQuickResponse(pairs, resolved, counts)
	if err != nil {
		t.Fatalf("BuildQuickResponse: %v", err)
	}

	var resp struct {
		Advisories map[string]json.RawMessage `json:"advisories"`
		Metadata   struct {
			DevDependencies int `json:"devDependencies"`
			Dependencies    int `json:"dependencies"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Advisories) != 1 {
		t.Fatalf("expected 1 advisory, got %d", len(resp.Advisories))
	}
	if resp.Metadata.DevDependencies != 1 || resp.Metadata.Dependencies != 1 {
		t.Fatalf("unexpected metadata: %+v", resp.Metadata)
	}

	if fetch.callCount() != 1 {
		t.Fatalf("expected 1 fetch call, got %d", fetch.callCount())
	}

	// Second identical request must not fetch again.
	pairs2, _, err := advisory.ParseQuickRequest(body)
	if err != nil {
		t.Fatalf("ParseQuickRequest (2nd): %v", err)
	}
	if _, err := r.Resolve(ctx, advisory.EcosystemNPM, pairs2, nil); err != nil {
		t.Fatalf("Resolve (2nd): %v", err)
	}
	if fetch.callCount() != 1 {
		t.Fatalf("expected still 1 fetch call after 2nd request, got %d", fetch.callCount())
	}
}
