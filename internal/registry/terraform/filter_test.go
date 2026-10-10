package terraform

import (
	"encoding/json"
	"testing"
	"time"
)

func hideVersions(hidden ...string) func(string, time.Time) bool {
	set := map[string]bool{}
	for _, h := range hidden {
		set[h] = true
	}
	return func(v string, _ time.Time) bool { return set[v] }
}

func decode(t *testing.T, s string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestFilterVersions_Provider(t *testing.T) {
	doc := decode(t, `{"id":"acme/widget","versions":[{"version":"1.0.0","protocols":["5.0"]},{"version":"2.0.0","protocols":["5.0"]}],"warnings":null}`)
	if !FilterVersions(doc, hideVersions("2.0.0")) {
		t.Fatal("expected a change")
	}
	out, _ := json.Marshal(doc)
	if got := string(out); got != `{"id":"acme/widget","versions":[{"protocols":["5.0"],"version":"1.0.0"}],"warnings":null}` {
		t.Fatalf("filtered = %s", got)
	}
}

func TestFilterVersions_Module(t *testing.T) {
	doc := decode(t, `{"modules":[{"source":"acme/vpc/aws","versions":[{"version":"1.0.0"},{"version":"1.1.0"}]}]}`)
	if !FilterVersions(doc, hideVersions("1.0.0")) {
		t.Fatal("expected a change")
	}
	out, _ := json.Marshal(doc)
	if got := string(out); got != `{"modules":[{"source":"acme/vpc/aws","versions":[{"version":"1.1.0"}]}]}` {
		t.Fatalf("filtered = %s", got)
	}
}

func TestFilterVersions_NothingHiddenChangesNothing(t *testing.T) {
	doc := decode(t, `{"versions":[{"version":"1.0.0"}]}`)
	if FilterVersions(doc, hideVersions("9.9.9")) {
		t.Fatal("reported a change though nothing was hidden")
	}
	if FilterVersions(decode(t, `{"unexpected":"shape"}`), hideVersions("1.0.0")) {
		t.Fatal("reported a change to a document with no version list")
	}
}

// A list whose every version is hidden stays a list, an empty one.
func TestFilterVersions_EveryVersionHidden(t *testing.T) {
	doc := decode(t, `{"versions":[{"version":"1.0.0"}]}`)
	if !FilterVersions(doc, hideVersions("1.0.0")) {
		t.Fatal("expected a change")
	}
	out, _ := json.Marshal(doc)
	if string(out) != `{"versions":[]}` {
		t.Fatalf("filtered = %s", out)
	}
}
