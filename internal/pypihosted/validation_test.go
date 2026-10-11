package pypihosted_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func del(keys ...string) func(map[string]string) {
	return func(f map[string]string) {
		for _, k := range keys {
			delete(f, k)
		}
	}
}

func set(k, v string) func(map[string]string) {
	return func(f map[string]string) { f[k] = v }
}

// Uploads are validated against PyPI's rules and nothing of a rejected
// upload is stored.
func TestUpload_ValidationTable(t *testing.T) {
	wheel := buildWheel(t, "my_package", "1.0.0", ">=3.8")
	wrongPath := buildWheelWith(t, "other-1.0.0.dist-info/METADATA", "Requires-Python: >=3\n\n")
	bigMetadata := buildWheelWith(t, "my_package-1.0.0.dist-info/METADATA", "Name: x\n\n"+strings.Repeat("x", 10<<20))
	okMetadataAtCap := buildWheelWith(t, "my_package-1.0.0.dist-info/METADATA", "Name: x\n\n"+strings.Repeat("x", 10<<20-12))
	sha, _, _ := digests([]byte("content of my-package-1.0.0.tar.gz"))
	badSum := strings.Repeat("0", len(sha))

	wheelSpec := func(mod func(*uploadSpec)) uploadSpec {
		s := uploadSpec{filetype: "bdist_wheel", content: wheel}
		if mod != nil {
			mod(&s)
		}
		return s
	}

	tests := []struct {
		name string
		spec uploadSpec
		want int
		body string // substring of the response body
	}{
		{"valid sdist", uploadSpec{}, 200, ""},
		{"valid wheel", wheelSpec(nil), 200, ""},
		{"sdist as zip", uploadSpec{filename: "my-package-1.0.0.zip"}, 200, ""},
		{"sdist name with underscore", uploadSpec{filename: "my_package-1.0.0.tar.gz"}, 200, ""},
		{"filename uses another spelling of the version", uploadSpec{version: "1.0", filename: "my-package-1.0.0.tar.gz"}, 200, ""},
		{"version with a v prefix", uploadSpec{version: "v1.0", filename: "my-package-1.0.tar.gz"}, 200, ""},
		{"wheel with a build tag", wheelSpec(func(s *uploadSpec) { s.filename = "my_package-1.0.0-1-py3-none-any.whl" }), 200, ""},
		{"wheel pyversion is one of several tags", wheelSpec(func(s *uploadSpec) {
			s.filename, s.pyversion = "my_package-1.0.0-py2.py3-none-any.whl", "py2"
		}), 200, ""},
		{"wheel for a cpython tag", wheelSpec(func(s *uploadSpec) {
			s.filename, s.pyversion = "my_package-1.0.0-cp311-cp311-linux_x86_64.whl", "cp311"
		}), 200, ""},
		{"wheel with a post version in the filename", wheelSpec(func(s *uploadSpec) {
			s.version, s.filename = "1.0.post1", "my_package-1.0.post1-py3-none-any.whl"
			s.content = buildWheel(t, "my_package", "1.0.post1", ">=3")
		}), 200, ""},
		{"wheel metadata exactly at the cap", wheelSpec(func(s *uploadSpec) { s.content = okMetadataAtCap }), 200, ""},

		{"missing action", uploadSpec{edit: del(":action")}, 400, ":action"},
		{"other action", uploadSpec{edit: set(":action", "submit")}, 400, ":action"},
		{"missing protocol version", uploadSpec{edit: del("protocol_version")}, 400, "protocol_version"},
		{"other protocol version", uploadSpec{edit: set("protocol_version", "2")}, 400, "protocol_version"},
		{"missing name", uploadSpec{edit: del("name")}, 400, "name or version"},
		{"missing version", uploadSpec{edit: del("version")}, 400, "name or version"},
		{"name with a slash", uploadSpec{name: "a/b", filename: "a-b-1.0.0.tar.gz"}, 400, "Invalid project name"},
		{"name starting with a dash", uploadSpec{name: "-bad", filename: "bad-1.0.0.tar.gz"}, 400, "Invalid project name"},
		{"name with a space", uploadSpec{name: "my package", filename: "my-package-1.0.0.tar.gz"}, 400, "Invalid project name"},
		{"traversal in name", uploadSpec{name: "../../../etc/evil", filename: "evil-1.0.0.tar.gz"}, 400, "Invalid project name"},
		{"not a PEP 440 version", uploadSpec{version: "banana", filename: "my-package-banana.tar.gz"}, 400, "Invalid version"},
		{"traversal in version", uploadSpec{version: "../../1.0.0", filename: "my-package-1.0.0.tar.gz"}, 400, "Invalid version"},
		{"missing filetype", uploadSpec{edit: del("filetype")}, 400, "filetype"},
		{"unsupported filetype", uploadSpec{edit: set("filetype", "bdist_egg"), filename: "my-package-1.0.0.egg"}, 400, "filetype"},

		{"sdist pyversion must be source", uploadSpec{pyversion: "py3"}, 400, "'source'"},
		{"wheel needs a pyversion", wheelSpec(func(s *uploadSpec) { s.edit = del("pyversion") }), 400, "Python version is required"},
		{"wheel pyversion not in the filename tags", wheelSpec(func(s *uploadSpec) { s.pyversion = "cp39" }), 400, "python tags"},

		{"sdist with a wheel extension", uploadSpec{filename: "my-package-1.0.0.whl"}, 400, "extension"},
		{"wheel with an sdist extension", wheelSpec(func(s *uploadSpec) { s.filename = "my_package-1.0.0.tar.gz" }), 400, "extension"},
		{"unsupported sdist extension", uploadSpec{filename: "my-package-1.0.0.tar.bz2"}, 400, "extension"},
		{"sdist for another project", uploadSpec{filename: "other-1.0.0.tar.gz"}, 400, "Start filename"},
		{"sdist for another project that merely shares a prefix", uploadSpec{filename: "my-packages-1.0.0.tar.gz"}, 400, "Start filename"},
		{"sdist for another version", uploadSpec{filename: "my-package-2.0.0.tar.gz"}, 400, "Start filename"},
		{"wheel for another project", wheelSpec(func(s *uploadSpec) { s.filename = "other-1.0.0-py3-none-any.whl" }), 400, "Start filename"},
		{"wheel for another version", wheelSpec(func(s *uploadSpec) { s.filename = "my_package-2.0.0-py3-none-any.whl" }), 400, "version"},
		{"wheel with too few filename parts", wheelSpec(func(s *uploadSpec) { s.filename = "my_package-1.0.0.whl" }), 400, "wheel filename"},
		{"filename with traversal", uploadSpec{filename: "my-package-1.0.0..tar.gz"}, 400, "Invalid filename"},

		{"no digest", uploadSpec{edit: del("sha256_digest", "md5_digest", "blake2_256_digest")}, 400, "at least one message digest"},
		{"wrong sha256", uploadSpec{edit: set("sha256_digest", badSum)}, 400, "sha256_digest"},
		{"wrong md5", uploadSpec{edit: set("md5_digest", "deadbeef")}, 400, "md5_digest"},
		{"wrong blake2", uploadSpec{edit: set("blake2_256_digest", badSum)}, 400, "blake2_256_digest"},
		{"only md5 sent and right", uploadSpec{edit: del("sha256_digest", "blake2_256_digest")}, 200, ""},
		{"only blake2 sent and right", uploadSpec{edit: del("sha256_digest", "md5_digest")}, 200, ""},
		{"uppercase digests are accepted", uploadSpec{edit: func(f map[string]string) { f["sha256_digest"] = strings.ToUpper(f["sha256_digest"]) }}, 200, ""},
		{"one right and one wrong digest", uploadSpec{edit: set("md5_digest", "deadbeef")}, 400, "md5_digest"},

		{"wheel that is not a zip", wheelSpec(func(s *uploadSpec) { s.content = []byte("not a zip") }), 400, "not a zip"},
		{"wheel without METADATA at its exact path", wheelSpec(func(s *uploadSpec) { s.content = wrongPath }), 400, "does not contain my_package-1.0.0.dist-info/METADATA"},
		{"wheel with a METADATA over the cap", wheelSpec(func(s *uploadSpec) { s.content = bigMetadata }), 400, "larger than"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			rec := upload(t, e.router(), tc.spec)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.want, rec.Body.String())
			}
			if tc.body != "" && !strings.Contains(rec.Body.String(), tc.body) {
				t.Fatalf("body = %q, want it to mention %q", rec.Body.String(), tc.body)
			}
			if tc.want != http.StatusOK {
				if _, err := e.packages.GetPackage(t.Context(), "t1", hostedID, "my-package"); err == nil {
					t.Fatal("rejected upload created a project")
				}
				if e.blobs.Len() != 0 {
					t.Fatalf("rejected upload left %d objects in storage", e.blobs.Len())
				}
			}
		})
	}
}

func newUploadRequestWithoutContent(t *testing.T) *http.Request {
	t.Helper()
	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	for k, v := range map[string]string{":action": "file_upload", "protocol_version": "1", "name": "my-package", "version": "1.0.0", "filetype": "sdist", "pyversion": "source"} {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/pypi/main/legacy/", body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.SetBasicAuth("__token__", "kurra_test")
	return req
}

// An upload without a content part is rejected.
func TestUpload_MissingContentPart(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	req := newUploadRequestWithoutContent(t)
	rec := serve(router, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "content") {
		t.Fatalf("status = %d, body = %s, want 400 naming the content field", rec.Code, rec.Body.String())
	}
}

// Wheel METADATA from a real wheel (pip 25.2) is read at its exact path and
// its Requires-Python lands on the file.
func TestUpload_RealWheelMetadata(t *testing.T) {
	wheel, err := os.ReadFile(filepath.Join("testdata", "pip-25.2-py3-none-any.whl"))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{name: "pip", version: "25.2", filetype: "bdist_wheel", content: wheel})

	doc := getIndex(t, e, "/pypi/main/simple/pip/", "kurra_test")
	if len(doc.Files) != 1 || doc.Files[0].RequiresPython != ">=3.9" || doc.Files[0].CoreMetadata["sha256"] == "" {
		t.Fatalf("index = %+v, want requires-python >=3.9 and a core-metadata hash", doc.Files)
	}
	rec := get(router, "/pypi/main/files/pip/pip-25.2-py3-none-any.whl.metadata", "kurra_test")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Name: pip") {
		t.Fatalf(".metadata: status = %d, body prefix %q", rec.Code, rec.Body.String()[:min(80, rec.Body.Len())])
	}
}
