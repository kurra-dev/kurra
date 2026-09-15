package advisory_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/advisory"
)

func TestParseBulkRequest_ExactVsRange(t *testing.T) {
	body := []byte(`{"lodash":["4.17.4"],"minimatch":["^3.0.0","3.0.0"],"left-pad":["1.3.0"]}`)

	pairs, passthrough, err := advisory.ParseBulkRequest(body)
	if err != nil {
		t.Fatalf("ParseBulkRequest: %v", err)
	}

	wantPairs := map[advisory.NameVersion]bool{
		{Name: "lodash", Version: "4.17.4"}:   true,
		{Name: "minimatch", Version: "3.0.0"}: true,
		{Name: "left-pad", Version: "1.3.0"}:  true,
	}
	if len(pairs) != len(wantPairs) {
		t.Fatalf("pairs = %v, want %v", pairs, wantPairs)
	}
	for _, p := range pairs {
		if !wantPairs[p] {
			t.Errorf("unexpected exact pair %v", p)
		}
	}

	wantPassthrough := advisory.NameVersion{Name: "minimatch", Version: "^3.0.0"}
	if len(passthrough) != 1 || passthrough[0] != wantPassthrough {
		t.Fatalf("passthrough = %v, want [%v]", passthrough, wantPassthrough)
	}
}

func TestParseBulkRequest_Dedup(t *testing.T) {
	body := []byte(`{"lodash":["4.17.4","4.17.4"]}`)
	pairs, passthrough, err := advisory.ParseBulkRequest(body)
	if err != nil {
		t.Fatalf("ParseBulkRequest: %v", err)
	}
	if len(pairs) != 1 || len(passthrough) != 0 {
		t.Fatalf("expected 1 deduped pair, got pairs=%v passthrough=%v", pairs, passthrough)
	}
}

func TestBuildBulkResponse_MergesAndOmitsClean(t *testing.T) {
	pairs := []advisory.NameVersion{
		{Name: "lodash", Version: "4.17.4"},
		{Name: "left-pad", Version: "1.3.0"},
	}
	passthrough := []advisory.NameVersion{
		{Name: "minimatch", Version: "^3.0.0"},
	}
	resolved := map[advisory.NameVersion]json.RawMessage{
		{Name: "lodash", Version: "4.17.4"}:    json.RawMessage(`[{"id":1,"severity":"high"}]`),
		{Name: "left-pad", Version: "1.3.0"}:   json.RawMessage(`[]`),
		{Name: "minimatch", Version: "^3.0.0"}: json.RawMessage(`[{"id":2,"severity":"moderate"}]`),
	}

	out, err := advisory.BuildBulkResponse(pairs, passthrough, resolved)
	if err != nil {
		t.Fatalf("BuildBulkResponse: %v", err)
	}

	var got map[string][]map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if _, ok := got["left-pad"]; ok {
		t.Errorf("clean package left-pad must be omitted, got %v", got["left-pad"])
	}
	if len(got["lodash"]) != 1 || got["lodash"][0]["id"] != float64(1) {
		t.Errorf("unexpected lodash advisories: %v", got["lodash"])
	}
	if len(got["minimatch"]) != 1 || got["minimatch"][0]["id"] != float64(2) {
		t.Errorf("unexpected minimatch advisories: %v", got["minimatch"])
	}
}

func TestBuildBulkResponse_MultiVersionUnionDedup(t *testing.T) {
	pairs := []advisory.NameVersion{
		{Name: "lodash", Version: "4.17.4"},
		{Name: "lodash", Version: "4.17.20"},
	}
	resolved := map[advisory.NameVersion]json.RawMessage{
		{Name: "lodash", Version: "4.17.4"}:  json.RawMessage(`[{"id":1,"severity":"high"},{"id":2,"severity":"low"}]`),
		{Name: "lodash", Version: "4.17.20"}: json.RawMessage(`[{"id":2,"severity":"low"},{"id":3,"severity":"critical"}]`),
	}

	out, err := advisory.BuildBulkResponse(pairs, nil, resolved)
	if err != nil {
		t.Fatalf("BuildBulkResponse: %v", err)
	}
	var got map[string][]map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(got["lodash"]) != 3 {
		t.Fatalf("expected 3 deduplicated advisories, got %d: %v", len(got["lodash"]), got["lodash"])
	}
}

func TestSplitForUpstream_GroupsDuplicateNames(t *testing.T) {
	pairs := []advisory.NameVersion{
		{Name: "lodash", Version: "4.17.4"},
		{Name: "left-pad", Version: "1.3.0"},
		{Name: "lodash", Version: "4.17.20"},
	}
	groups := advisory.SplitForUpstream(pairs)
	if len(groups) != 2 {
		t.Fatalf("expected 2 groups, got %d: %v", len(groups), groups)
	}
	for _, g := range groups {
		seen := map[string]bool{}
		for _, p := range g {
			if seen[p.Name] {
				t.Fatalf("group %v has duplicate name %q", g, p.Name)
			}
			seen[p.Name] = true
		}
	}

	// Every pair must still appear exactly once across all groups.
	var all []advisory.NameVersion
	for _, g := range groups {
		all = append(all, g...)
	}
	if len(all) != len(pairs) {
		t.Fatalf("expected %d total pairs across groups, got %d", len(pairs), len(all))
	}
}

func TestSplitForUpstream_NoDuplicatesOneGroup(t *testing.T) {
	pairs := []advisory.NameVersion{
		{Name: "lodash", Version: "4.17.4"},
		{Name: "left-pad", Version: "1.3.0"},
	}
	groups := advisory.SplitForUpstream(pairs)
	if len(groups) != 1 {
		t.Fatalf("expected 1 group, got %d: %v", len(groups), groups)
	}
	if !reflect.DeepEqual(groups[0], pairs) {
		t.Fatalf("group = %v, want %v", groups[0], pairs)
	}
}

// TestBulkRoundTrip_ParseResolveBuild drives the full parse → resolve →
// reassemble path against a fake Store/fetch, confirming a full request
// cycle produces the expected response shape and caches only the exact-
// version pairs.
func TestBulkRoundTrip_ParseResolveBuild(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		out := make(map[advisory.NameVersion]json.RawMessage)
		for _, p := range pairs {
			if p.Name == "lodash" {
				out[p] = json.RawMessage(`[{"id":1,"severity":"high"}]`)
			}
			// left-pad and the range pair resolve to nothing — omitted,
			// matching real upstream's own "clean package" behavior.
		}
		return out, nil
	})

	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)

	body := []byte(`{"lodash":["4.17.4"],"left-pad":["1.3.0"],"minimatch":["^3.0.0"]}`)
	pairs, passthrough, err := advisory.ParseBulkRequest(body)
	if err != nil {
		t.Fatalf("ParseBulkRequest: %v", err)
	}

	resolved, err := r.Resolve(ctx, advisory.EcosystemNPM, pairs, passthrough)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	out, err := advisory.BuildBulkResponse(pairs, passthrough, resolved)
	if err != nil {
		t.Fatalf("BuildBulkResponse: %v", err)
	}

	var got map[string][]map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(got) != 1 || len(got["lodash"]) != 1 {
		t.Fatalf("unexpected response: %s", out)
	}

	// left-pad (exact, clean) must be cached; the range pair must not.
	if _, ok, _ := store.Get(ctx, advisory.EcosystemNPM, "left-pad", "1.3.0"); !ok {
		t.Errorf("expected left-pad@1.3.0 to be cached")
	}
	if _, ok, _ := store.Get(ctx, advisory.EcosystemNPM, "minimatch", "^3.0.0"); ok {
		t.Errorf("range pair must never be cached")
	}

	// A second identical request must not call fetch again.
	pairs2, passthrough2, err := advisory.ParseBulkRequest(body)
	if err != nil {
		t.Fatalf("ParseBulkRequest (2nd): %v", err)
	}
	if _, err := r.Resolve(ctx, advisory.EcosystemNPM, pairs2, passthrough2); err != nil {
		t.Fatalf("Resolve (2nd): %v", err)
	}
	// The range pair always re-fetches (1 call from the 1st round + 1
	// from the 2nd), the cacheable pairs shouldn't add any more.
	if fetch.callCount() != 2 {
		t.Fatalf("expected 2 total fetch calls (1 initial cacheable batch + 1 more for the always-miss range pair), got %d", fetch.callCount())
	}
}
