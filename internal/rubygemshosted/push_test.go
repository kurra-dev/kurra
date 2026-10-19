package rubygemshosted_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// leftoverSpool fails the test if a push left its temporary file behind.
func leftoverSpool(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "kurra-rubygems-push-") {
			t.Errorf("temporary file %s was left behind", e.Name())
		}
	}
}

func TestPush_Validation(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	cases := []struct {
		name string
		gem  []byte
		want string // fragment of the 400 body
	}{
		{"not a tar archive", []byte("this is not a gem"), "tar"},
		{"empty body", nil, "empty"},
		{"no metadata.gz", buildGem(t, gemOpts{omit: []string{"metadata.gz"}, checksums: "none"}), "missing metadata.gz or data.tar.gz"},
		{"no data.tar.gz", buildGem(t, gemOpts{omit: []string{"data.tar.gz"}, checksums: "none"}), "missing metadata.gz or data.tar.gz"},
		{"data.tar.gz is not gzip", buildGem(t, gemOpts{dataBytes: []byte("plain bytes")}), "data.tar.gz is not gzip"},
		{"metadata.gz is not gzip", buildGem(t, gemOpts{metaBytes: []byte("plain bytes")}), "metadata.gz"},
		{"metadata without a name", buildGem(t, gemOpts{metaBytes: gzipBytes(t, []byte("foo: bar\n"))}), "no name or version"},
		{"metadata that is not a gemspec", buildGem(t, gemOpts{metaBytes: gzipBytes(t, []byte("- a\n- b\n"))}), "metadata"},
		{"metadata too large once decompressed", buildGem(t, gemOpts{metaBytes: gzipBytes(t, bytes.Repeat([]byte("x"), 5<<20))}), "decompressed"},
		{"checksum mismatch", buildGem(t, gemOpts{checksums: "bad"}), "does not match"},
		{"checksums.yaml.gz is not gzip", buildGem(t, gemOpts{checksumBytes: []byte("plain bytes")}), "checksums.yaml.gz"},
		{"checksums.yaml.gz is not a mapping", buildGem(t, gemOpts{checksumBytes: gzipBytes(t, []byte("- a\n"))}), "checksums.yaml.gz"},
		{"metadata.gz twice", buildGem(t, gemOpts{duplicate: "metadata.gz"}), "twice"},
		{"a plain metadata entry (install-time identity confusion)", buildGem(t, gemOpts{extraNames: []string{"metadata"}}), "unexpected entry"},
		{"a plain data.tar entry", buildGem(t, gemOpts{extraNames: []string{"data.tar"}}), "unexpected entry"},
		{"name starting with a dash", buildGem(t, gemOpts{name: "-x"}), "start with a letter or digit"},
		{"name of digits only", buildGem(t, gemOpts{name: "123"}), "at least one letter"},
		{"name with a space", buildGem(t, gemOpts{name: "bad name"}), "may only contain"},
		{"name with a slash", buildGem(t, gemOpts{name: "a/b"}), "may only contain"},
		{"name with two dots", buildGem(t, gemOpts{name: "a..b"}), "\"..\""},
		{"name over 255 characters", buildGem(t, gemOpts{name: "a" + strings.Repeat("b", 255)}), "255"},
		{"version that is not a gem version", buildGem(t, gemOpts{version: "abc"}), "version"},
		{"version with a path", buildGem(t, gemOpts{version: "1.0/../x"}), "version"},
		{"platform with a slash", buildGem(t, gemOpts{platform: "linux/evil"}), "platform"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eachStore(t, func(t *testing.T, e *env) {
				router := e.router()
				rec := push(router, hostedURL, tc.gem)
				requireStatus(t, rec, http.StatusBadRequest)
				if !strings.Contains(rec.Body.String(), tc.want) {
					t.Fatalf("body = %q, want it to contain %q", rec.Body.String(), tc.want)
				}
				if all, _ := e.packages.ListAllVersions(t.Context(), e.tenant, e.hosted); len(all) != 0 {
					t.Fatalf("a refused push left %d versions", len(all))
				}
				if e.blobs.Len() != 0 {
					t.Fatalf("a refused push wrote %d objects", e.blobs.Len())
				}
			})
		})
	}
	leftoverSpool(t, tmp)
}

func TestPush_AcceptsGemsWithoutChecksumsAndWithUnquotedVersions(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, buildGem(t, gemOpts{name: "no-sums", checksums: "none"}))
		// An unquoted version stays as written: 2.10 is not 2.1.
		meta := gzipBytes(t, []byte("--- !ruby/object:Gem::Specification\nname: unquoted\nversion: !ruby/object:Gem::Version\n  version: 2.10\nplatform: ruby\ndependencies: []\n"))
		mustPush(t, router, buildGem(t, gemOpts{metaBytes: meta, name: "unquoted"}))
		if info := get(router, hostedURL+"/info/unquoted").Body.String(); !strings.HasPrefix(info, "---\n2.10 |checksum:") {
			t.Fatalf("info = %q", info)
		}
		// A signed gem's detached-signature members are legitimate and skipped.
		mustPush(t, router, buildGem(t, gemOpts{name: "with-sig", extraNames: []string{"metadata.gz.sig", "data.tar.gz.sig", "checksums.yaml.gz.sig"}}))
	})
	leftoverSpool(t, tmp)
}

func TestPush_SizeLimit(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	eachStore(t, func(t *testing.T, e *env) {
		e.handler.MaxPushBytes = 1000
		router := e.router()
		gem := fixture(t)

		// The request says how long it is.
		rec := push(router, hostedURL, gem)
		requireStatus(t, rec, http.StatusRequestEntityTooLarge)
		if !strings.Contains(rec.Body.String(), "1000") {
			t.Errorf("body = %q, want it to name the limit", rec.Body.String())
		}

		// The request does not: the limit is enforced as the bytes arrive.
		req := httptest.NewRequest(http.MethodPost, hostedURL+"/api/v1/gems", io.NopCloser(bytes.NewReader(gem)))
		req.ContentLength = -1
		req.Header.Set("Authorization", "kurra_test")
		unknown := httptest.NewRecorder()
		router.ServeHTTP(unknown, req)
		requireStatus(t, unknown, http.StatusRequestEntityTooLarge)

		// A gem under the limit is fine.
		small := buildGem(t, gemOpts{checksums: "none"})
		if len(small) > 1000 {
			e.handler.MaxPushBytes = int64(len(small))
		}
		mustPush(t, router, small)
		if e.blobs.Len() != 1 {
			t.Errorf("%d objects stored, want 1", e.blobs.Len())
		}
	})
	leftoverSpool(t, tmp)
}
