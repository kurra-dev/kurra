package cargohosted_test

import (
	"net/http"
	"strings"
	"testing"
)

// Publish validation follows crates.io: crate name rules, a semantic version
// and well-formed dependency and feature objects. Each refusal is a 400 in
// cargo's error shape that names the problem, and nothing is stored.
func TestPublish_ValidationTable(t *testing.T) {
	withDeps := func(deps ...any) map[string]any {
		m := meta("valid", "1.0.0")
		m["deps"] = deps
		return m
	}
	cases := []struct {
		name   string
		meta   map[string]any
		detail string
	}{
		{"name with a slash", meta("a/b", "1.0.0"), "invalid crate name"},
		{"name with traversal", meta("../../../etc/evil", "1.0.0"), "invalid crate name"},
		{"name starting with a digit", meta("1abc", "1.0.0"), "must start with a letter"},
		{"name starting with a hyphen", meta("-abc", "1.0.0"), "must start with a letter"},
		{"name with a dot", meta("foo.bar", "1.0.0"), "may only contain"},
		{"name with a space", meta("foo bar", "1.0.0"), "may only contain"},
		{"non-ASCII name", meta("café", "1.0.0"), "may only contain"},
		{"name too long", meta(strings.Repeat("a", 65), "1.0.0"), "longer than 64"},
		{"reserved name std", meta("std", "1.0.0"), "reserved"},
		{"reserved name with a different spelling", meta("Proc_Macro", "1.0.0"), "reserved"},
		{"reserved keyword", meta("match", "1.0.0"), "reserved"},
		{"reserved device name", meta("nul", "1.0.0"), "reserved"},
		{"empty name", meta("", "1.0.0"), "missing name or vers"},
		{"empty version", meta("ok", ""), "missing name or vers"},
		{"version traversal", meta("evil", "../../../1.0.0"), "invalid version"},
		{"two-part version", meta("ok", "1.0"), "invalid version"},
		{"v prefix", meta("ok", "v1.0.0"), "invalid version"},
		{"leading zero", meta("ok", "01.0.0"), "invalid version"},
		{"not semver", meta("ok", "latest"), "invalid version"},
		{"name not a string", map[string]any{"name": 7, "vers": "1.0.0"}, "missing name or vers"},
		{"version not a string", map[string]any{"name": "ok", "vers": 1}, "missing name or vers"},
		{"deps not a list", map[string]any{"name": "ok", "vers": "1.0.0", "deps": "x"}, "deps must be a list"},
		{"dep not an object", withDeps("x"), "not an object"},
		{"dep without a name", withDeps(map[string]any{"version_req": "^1"}), "has no name"},
		{"dep without a requirement", withDeps(map[string]any{"name": "x"}), "no version_req"},
		{"dep with a bad rename", withDeps(map[string]any{"name": "x", "version_req": "^1", "explicit_name_in_toml": 3}), "explicit_name_in_toml"},
		{"features not an object", map[string]any{"name": "ok", "vers": "1.0.0", "features": []any{"a"}}, "features must be an object"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			router := e.router()
			detail := requireCargoError(t, publish(t, router, publishSpec{meta: tc.meta}), http.StatusBadRequest)
			if !strings.Contains(detail, tc.detail) {
				t.Fatalf("detail = %q, want it to mention %q", detail, tc.detail)
			}
			if e.blobs.Len() != 0 {
				t.Fatalf("%d objects stored by a refused publish", e.blobs.Len())
			}
			if e.fake != nil && len(e.fake.packages) != 0 {
				t.Fatal("a refused publish left a crate row")
			}
		})
	}
}

// Names and versions crates.io accepts are accepted.
func TestPublish_AcceptsRealisticNamesAndVersions(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	for i, c := range []struct{ name, version string }{
		{"serde", "1.0.200"},
		{"serde_json", "1.0.0-alpha.1"},
		{"Tokio-Util", "0.7.0+meta.1"},
		{"a", "0.0.1"},
		{strings.Repeat("x", 64), "10.20.30-rc.1"},
		{"std-ext", "1.0.0"},
	} {
		if rec := publish(t, router, publishSpec{meta: meta(c.name, c.version), crate: []byte{byte(i), 'x'}}); rec.Code != http.StatusOK {
			t.Errorf("publish %s %s: status = %d, body = %s", c.name, c.version, rec.Code, rec.Body.String())
		}
	}
}

func TestPublish_MalformedPayloads(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	frame := func(metaJSON string, crate []byte) []byte {
		out := append(u32(uint32(len(metaJSON))), metaJSON...)
		out = append(out, u32(uint32(len(crate)))...)
		return append(out, crate...)
	}
	whole := frame(`{"name":"ok","vers":"1.0.0"}`, []byte("crate"))
	cases := map[string][]byte{
		"not JSON":              frame("not json", []byte("c")),
		"a JSON array":          frame("[1,2]", []byte("c")),
		"JSON null":             frame("null", []byte("c")),
		"empty metadata":        frame("", []byte("c")),
		"an empty crate":        frame(`{"name":"ok","vers":"1.0.0"}`, nil),
		"a truncated crate":     whole[:len(whole)-2],
		"truncated metadata":    append(u32(100), []byte(`{"name":"ok"`)...),
		"empty body":            nil,
		"metadata nested wrong": frame(`{"name":"ok","vers":"1.0.0","deps":[1]}`, []byte("c")),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rec := doCargoRequest(router, http.MethodPut, hostedURL+"/api/v1/crates/new", "kurra_test", body)
			requireCargoError(t, rec, http.StatusBadRequest)
		})
	}
	if e.blobs.Len() != 0 {
		t.Fatalf("%d objects stored by refused publishes", e.blobs.Len())
	}
}

// The client cannot assert its own checksum: a "cksum" in the metadata is
// dropped and the index carries the digest of the uploaded bytes.
func TestPublish_ClientCksumIsIgnored(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	m := meta("left-pad", "1.0.0")
	m["cksum"] = strings.Repeat("0", 64)
	mustPublish(t, router, publishSpec{meta: m, crate: []byte("real bytes")})

	rec := get(router, hostedURL+"/le/ft/left-pad", "kurra_test")
	if strings.Contains(rec.Body.String(), strings.Repeat("0", 64)) {
		t.Fatalf("the client's cksum reached the index: %s", rec.Body.String())
	}
}
