package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func composerP2Versions(t *testing.T, body []byte, name string) (doc map[string]any, versions []map[string]any) {
	t.Helper()
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("p2 body is not JSON: %v\n%s", err, body)
	}
	for _, v := range doc["packages"].(map[string]any)[name].([]any) {
		versions = append(versions, v.(map[string]any))
	}
	return doc, versions
}

func TestComposerMirrorBlocked_MinifiedListKeepsTheOthersWhole(t *testing.T) {
	env := newComposerMirrorEnv(t)
	env.deps.Gateway.Blocklist = blockedVersionList{name: "mid/pkg", versions: []string{"2.0.0"}}
	rec := env.get("/composer/mirror-a/p2/mid/pkg.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	doc, versions := composerP2Versions(t, rec.Body.Bytes(), "mid/pkg")
	if _, minified := doc["minified"]; minified {
		t.Fatalf("minified key kept on an expanded list: %v", doc)
	}
	if len(versions) != 2 || versions[0]["version"] != "3.0.0" || versions[1]["version"] != "1.0.0" {
		t.Fatalf("versions = %v", versions)
	}
	// 1.0.0 follows 2.0.0 in the upstream's list but must still be itself.
	one := versions[1]
	if one["name"] != "mid/pkg" || one["license"] == nil {
		t.Fatalf("1.0.0 lost the fields it inherits: %v", one)
	}
	if _, has := one["description"]; has {
		t.Fatalf("1.0.0 kept a field it unsets: %v", one)
	}
	if urls := composerDistURLs(t, rec.Body.Bytes(), "mid/pkg"); len(urls) != 2 {
		t.Fatalf("dist urls = %v", urls)
	}
}

func TestComposerMirrorBlocked_NothingBlockedIsUnchanged(t *testing.T) {
	plain := newComposerMirrorEnv(t)
	for name, list := range map[string]blockedVersionList{
		"other version": {name: "mid/pkg", versions: []string{"9.9.9"}},
		"other package": {name: "other/pkg", versions: []string{"1.0.0", "2.0.0", "3.0.0"}},
	} {
		env := newComposerMirrorEnv(t)
		env.deps.Gateway.Blocklist = list
		for _, path := range []string{"/composer/mirror-a/p2/mid/pkg.json", "/composer/mirror-a/p2/psr/log.json"} {
			got, want := env.get(path), plain.get(path)
			if got.Code != http.StatusOK || got.Body.String() != want.Body.String() || got.Header().Get("ETag") != want.Header().Get("ETag") {
				t.Fatalf("%s %s changed:\n%s\nwant\n%s", name, path, got.Body.String(), want.Body.String())
			}
		}
	}
}

func TestComposerMirrorBlocked_UnminifiedListDropsTheVersion(t *testing.T) {
	env := newComposerMirrorEnv(t)
	env.deps.Gateway.Blocklist = blockedVersionList{name: "psr/log", versions: []string{"dev-main"}}
	_, versions := composerP2Versions(t, env.get("/composer/mirror-a/p2/psr/log.json").Body.Bytes(), "psr/log")
	if len(versions) != 2 {
		t.Fatalf("a version of the release document was dropped: %v", versions)
	}
	if rec := env.get("/composer/mirror-a/p2/psr/log~dev.json"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	} else if _, left := composerP2Versions(t, rec.Body.Bytes(), "psr/log"); len(left) != 0 {
		t.Fatalf("blocked dev-main still listed: %v", left)
	}
}
