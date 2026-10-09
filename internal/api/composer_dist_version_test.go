package api

import "testing"

func TestComposerFindDistVersion(t *testing.T) {
	body := []byte(`{"packages":{"acme/lib":[
		{"version":"dev-main","dist":{"url":"u","reference":"abc","type":"zip"}},
		{"version":"v1.2.3","dist":{"url":"u","reference":"abc","type":"zip"}},
		{"version":"v1.2.2","dist":{"url":"u2","reference":"def","type":"zip"}}
	]}}`)
	byRef := func(ref string) func(map[string]any) bool {
		return func(d map[string]any) bool { r, _ := d["reference"].(string); return r == ref }
	}
	if v, ok := composerFindDistVersion(body, "acme/lib", byRef("abc")); !ok || v != "v1.2.3" {
		t.Fatalf("shared commit: got %q, %v; want the release", v, ok)
	}
	if v, ok := composerFindDistVersion(body, "acme/lib", byRef("def")); !ok || v != "v1.2.2" {
		t.Fatalf("got %q, %v", v, ok)
	}
	if _, ok := composerFindDistVersion(body, "acme/lib", byRef("zzz")); ok {
		t.Fatal("unknown reference must not match")
	}
	if _, ok := composerFindDistVersion(body, "other/lib", byRef("abc")); ok {
		t.Fatal("other package must not match")
	}
}
