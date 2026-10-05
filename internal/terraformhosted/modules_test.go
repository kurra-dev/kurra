package terraformhosted_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// tarEntry is one entry of a test module archive.
type tarEntry struct {
	name, body, link string
	typeflag         byte
}

// buildArchive builds a gzip-compressed tar archive of the entries, the shape
// `tar -czf` makes.
func buildArchive(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, e := range entries {
		flag := e.typeflag
		if flag == 0 {
			flag = tar.TypeReg
		}
		hdr := &tar.Header{Name: e.name, Typeflag: flag, Mode: 0o644, Linkname: e.link}
		if flag == tar.TypeReg {
			hdr.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if flag == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// moduleArchive is a valid module whose bytes depend on marker, so two
// uploads of one version can carry different bytes.
func moduleArchive(t *testing.T, marker string) []byte {
	t.Helper()
	return buildArchive(t, []tarEntry{
		{name: "main.tf", body: "output \"hello\" { value = \"" + marker + "\" }\n"},
		{name: "variables.tf", body: "variable \"x\" {}\n"},
	})
}

const (
	nsAcme = "acme"
	modVPC = "vpc"
	sysAWS = "aws"
)

func modulePath(ns, name, system string) string { return ns + "/" + name + "/" + system }

func versionsPath(ns, name, system string) string {
	return "/terraform/modules/v1/" + modulePath(ns, name, system) + "/versions"
}

func downloadPath(ns, name, system, version string) string {
	return "/terraform/modules/v1/" + modulePath(ns, name, system) + "/" + version + "/download"
}

type versionsDoc struct {
	Modules []struct {
		Source   string `json:"source"`
		Versions []struct {
			Version string `json:"version"`
		} `json:"versions"`
	} `json:"modules"`
}

func listVersions(t *testing.T, e *env, reg registries.Registry, ns, name, system string) []string {
	t.Helper()
	rec := e.get(reg, versionsPath(ns, name, system), tokenOwner)
	requireStatus(t, rec, http.StatusOK)
	var doc versionsDoc
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, v := range doc.Modules[0].Versions {
		out = append(out, v.Version)
	}
	return out
}

// archiveLocation requests a module download and returns the location the
// client is told to fetch.
func archiveLocation(t *testing.T, e *env, reg registries.Registry, ns, name, system, version string) string {
	t.Helper()
	rec := e.get(reg, downloadPath(ns, name, system, version), tokenOwner)
	requireStatus(t, rec, http.StatusNoContent)
	loc := rec.Header().Get("X-Terraform-Get")
	if loc == "" {
		t.Fatal("download answered without X-Terraform-Get")
	}
	return loc
}

// The whole read path of a hosted module: versions, the download answer, and
// the archive behind it.
func TestModule_UploadAndInstallFlow(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		archive := moduleArchive(t, "one")
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", archive)
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.10.0", moduleArchive(t, "ten"))
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.2.0", moduleArchive(t, "two"))

		if got := strings.Join(listVersions(t, e, e.hosted, nsAcme, modVPC, sysAWS), ","); got != "1.0.0,1.2.0,1.10.0" {
			t.Fatalf("versions = %s, want them in semantic version order", got)
		}

		loc := archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, "1.0.0")
		u, err := url.Parse(loc)
		if err != nil {
			t.Fatal(err)
		}
		if u.IsAbs() || !strings.HasPrefix(u.Path, "/terraform/modules/v1/archive/acme/vpc/aws/1.0.0/") {
			t.Fatalf("X-Terraform-Get = %q, want a root-relative archive URL", loc)
		}
		q := u.Query()
		if q.Get("archive") != "tar.gz" {
			t.Errorf("archive hint = %q, want tar.gz: without it go-getter cannot unpack an extension-less URL", q.Get("archive"))
		}
		if q.Get("checksum") != "sha256:"+sha256Hex(archive) {
			t.Errorf("checksum = %q, want the sha256 of the uploaded archive", q.Get("checksum"))
		}

		// The archive route carries its own authentication: Terraform sends no
		// credentials to it.
		rec := e.get(e.hosted, loc, "")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), archive) {
			t.Fatal("the served archive is not the uploaded one")
		}
		if rec.Header().Get("Content-Length") == "" || rec.Header().Get("Content-Type") != "application/gzip" {
			t.Errorf("headers = %v, want Content-Length and application/gzip", rec.Header())
		}
		head := e.request(e.hosted, http.MethodHead, loc, "")
		requireStatus(t, head, http.StatusOK)
		if head.Body.Len() != 0 || head.Header().Get("Content-Length") == "" {
			t.Errorf("HEAD: body %d bytes, headers %v; want Content-Length and no body", head.Body.Len(), head.Header())
		}
	})
}

// The registry never builds a URL from the Host header: the same location
// comes back whatever Host the request carried (the registry itself is
// resolved from it, but only through the registry row).
func TestModule_DownloadLocationIgnoresForwardedHeaders(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "one"))
		req := httpGet(e.hosted.Hostname+":8443", downloadPath(nsAcme, modVPC, sysAWS, "1.0.0"), tokenOwner)
		req.Header.Set("X-Forwarded-Host", "evil.example.com")
		req.Header.Set("X-Forwarded-Proto", "http")
		rec := serve(e.host, req)
		requireStatus(t, rec, http.StatusNoContent)
		if loc := rec.Header().Get("X-Terraform-Get"); !strings.HasPrefix(loc, "/terraform/modules/v1/archive/") {
			t.Fatalf("X-Terraform-Get = %q, want a root-relative URL that names no host", loc)
		}
	})
}

// A duplicate upload in any spelling of the version is refused and never
// touches the original, which keeps being served byte for byte.
func TestModule_DuplicateVersionKeepsTheOriginal(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		original := moduleArchive(t, "original")
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0+first", original)

		for _, version := range []string{"1.0.0+first", "1.0.0+second", "v1.0.0", "1.0.0"} {
			rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, version, moduleArchive(t, "other "+version))
			if rec.Code != http.StatusConflict {
				t.Fatalf("upload of %s over 1.0.0+first: status = %d, want 409 (body %s)", version, rec.Code, rec.Body.String())
			}
		}
		if got := listVersions(t, e, e.hosted, nsAcme, modVPC, sysAWS); len(got) != 1 || got[0] != "1.0.0+first" {
			t.Fatalf("versions = %v, want only the first spelling, 1.0.0+first", got)
		}
		// Any spelling finds the release.
		for _, version := range []string{"1.0.0+first", "1.0.0", "v1.0.0"} {
			loc := archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, version)
			rec := e.get(e.hosted, loc, "")
			requireStatus(t, rec, http.StatusOK)
			if !bytes.Equal(rec.Body.Bytes(), original) {
				t.Fatalf("download via %s: the served archive is not the original", version)
			}
		}
	})
}

func TestModule_VersionValidation(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		archive := moduleArchive(t, "v")
		for _, version := range []string{"1.0", "01.0.0", "1", "latest", "1.0.0.0", "v", "1.0.0/../x", "1.0.0 beta"} {
			rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, version, archive)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("version %q: status = %d, want 400 (body %s)", version, rec.Code, rec.Body.String())
			}
		}
		for _, version := range []string{"1.0.0-rc.1", "2.0.0+build.5", "v3.1.4"} {
			if rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, version, archive); rec.Code != http.StatusCreated {
				t.Errorf("version %q: status = %d, want 201 (body %s)", version, rec.Code, rec.Body.String())
			}
		}
		if got := strings.Join(listVersions(t, e, e.hosted, nsAcme, modVPC, sysAWS), ","); got != "1.0.0-rc.1,2.0.0+build.5,3.1.4" {
			t.Fatalf("versions = %s: a leading v is dropped, build metadata is kept for display", got)
		}
	})
}

func TestModule_AddressValidationAndCase(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		archive := moduleArchive(t, "v")
		for _, tc := range [][3]string{
			{"", "vpc", "aws"}, {"acme", "", "aws"}, {"acme", "vpc", ""},
			{"ac me", "vpc", "aws"}, {"acme", "v/pc", "aws"}, {"acme", "vpc", "aws.x"}, {"..", "vpc", "aws"},
			{"-acme", "vpc", "aws"}, {"acme", "vpc-", "aws"}, {strings.Repeat("a", 65), "vpc", "aws"},
		} {
			if rec := e.uploadModule(t, e.hosted.ID, tc[0], tc[1], tc[2], "1.0.0", archive); rec.Code != http.StatusBadRequest {
				t.Errorf("address %v: status = %d, want 400", tc, rec.Code)
			}
		}
		// Addresses are case-insensitive: stored lowercase, found in any case.
		e.mustUploadModule(t, "Acme", "My_VPC", "AWS", "1.0.0", archive)
		requireStatus(t, e.get(e.hosted, versionsPath("acme", "my_vpc", "aws"), tokenOwner), http.StatusOK)
		requireStatus(t, e.get(e.hosted, versionsPath("ACME", "My_Vpc", "Aws"), tokenOwner), http.StatusOK)
		if rec := e.uploadModule(t, e.hosted.ID, "acme", "my_vpc", "aws", "1.0.0", archive); rec.Code != http.StatusConflict {
			t.Errorf("the same address in another case: status = %d, want 409", rec.Code)
		}
	})
}

func TestModule_MissingFields(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		if rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", nil); rec.Code != http.StatusBadRequest {
			t.Errorf("no archive: status = %d, want 400", rec.Code)
		}
		if rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "", moduleArchive(t, "v")); rec.Code != http.StatusBadRequest {
			t.Errorf("no version: status = %d, want 400", rec.Code)
		}
		if rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", []byte{}); rec.Code != http.StatusBadRequest {
			t.Errorf("empty archive: status = %d, want 400", rec.Code)
		}
		if got := e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner).Code; got != http.StatusNotFound {
			t.Errorf("a refused upload left a module: versions status = %d", got)
		}
	})
}

func TestModule_ArchiveValidation(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		bad := map[string][]byte{
			"not gzip":              []byte("this is not an archive"),
			"gzip but not tar":      gzipBytes(t, []byte("plain text")),
			"no terraform files":    buildArchive(t, []tarEntry{{name: "README.md", body: "hi"}}),
			"only a nested module":  buildArchive(t, []tarEntry{{name: "mod/main.tf", body: "x"}}),
			"path traversal":        buildArchive(t, []tarEntry{{name: "main.tf", body: "x"}, {name: "../evil.tf", body: "x"}}),
			"absolute path":         buildArchive(t, []tarEntry{{name: "main.tf", body: "x"}, {name: "/etc/evil.tf", body: "x"}}),
			"symlink out of root":   buildArchive(t, []tarEntry{{name: "main.tf", body: "x"}, {name: "link", typeflag: tar.TypeSymlink, link: "../../etc/passwd"}}),
			"absolute symlink":      buildArchive(t, []tarEntry{{name: "main.tf", body: "x"}, {name: "link", typeflag: tar.TypeSymlink, link: "/etc/passwd"}}),
			"hard link out of root": buildArchive(t, []tarEntry{{name: "main.tf", body: "x"}, {name: "link", typeflag: tar.TypeLink, link: "../x"}}),
			"link chain escapes": buildArchive(t, []tarEntry{
				{name: "main.tf", body: "x"},
				{name: "sub", typeflag: tar.TypeSymlink, link: "."},
				{name: "a", typeflag: tar.TypeSymlink, link: "sub/.."},
			}),
			"write through link chain": buildArchive(t, []tarEntry{
				{name: "main.tf", body: "x"},
				{name: "sub", typeflag: tar.TypeSymlink, link: "."},
				{name: "a", typeflag: tar.TypeSymlink, link: "sub/.."},
				{name: "a/pwn", body: "x"},
			}),
			"write through directory link": buildArchive(t, []tarEntry{
				{name: "main.tf", body: "x"},
				{name: "modules/", typeflag: tar.TypeDir},
				{name: "lib", typeflag: tar.TypeSymlink, link: "modules"},
				{name: "lib/extra.tf", body: "x"},
			}),
			"escape via linked directory": buildArchive(t, []tarEntry{
				{name: "main.tf", body: "x"},
				{name: "d/", typeflag: tar.TypeDir},
				{name: "d/up", typeflag: tar.TypeSymlink, link: ".."},
				{name: "out", typeflag: tar.TypeSymlink, link: "d/up/.."},
			}),
			"link loop": buildArchive(t, []tarEntry{
				{name: "main.tf", body: "x"},
				{name: "a", typeflag: tar.TypeSymlink, link: "b"},
				{name: "b", typeflag: tar.TypeSymlink, link: "a"},
			}),
			"hard link through symlink": buildArchive(t, []tarEntry{
				{name: "main.tf", body: "x"},
				{name: "s", typeflag: tar.TypeSymlink, link: "."},
				{name: "h", typeflag: tar.TypeLink, link: "s/../../x"},
			}),
		}
		for name, archive := range bad {
			rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", archive)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s: status = %d, want 400 (body %s)", name, rec.Code, rec.Body.String())
			}
		}
		good := map[string][]byte{
			"json configuration":  buildArchive(t, []tarEntry{{name: "main.tf.json", body: "{}"}}),
			"dot-slash prefix":    buildArchive(t, []tarEntry{{name: "./main.tf", body: "x"}, {name: "./modules/a/main.tf", body: "x"}}),
			"links inside":        buildArchive(t, []tarEntry{{name: "main.tf", body: "x"}, {name: "examples/a/main.tf", typeflag: tar.TypeSymlink, link: "../../main.tf"}}),
			"directories present": buildArchive(t, []tarEntry{{name: "modules/", typeflag: tar.TypeDir}, {name: "main.tf", body: "x"}}),
			"link to a sibling directory": buildArchive(t, []tarEntry{
				{name: "main.tf", body: "x"},
				{name: "modules/", typeflag: tar.TypeDir},
				{name: "modules/a/main.tf", body: "x"},
				{name: "examples/b", typeflag: tar.TypeSymlink, link: "../modules/a"},
				{name: "lib", typeflag: tar.TypeSymlink, link: "modules"},
			}),
		}
		version := 0
		for name, archive := range good {
			version++
			if rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0."+string(rune('0'+version)), archive); rec.Code != http.StatusCreated {
				t.Errorf("%s: status = %d, want 201 (body %s)", name, rec.Code, rec.Body.String())
			}
		}
	})
}

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(data)
	_ = zw.Close()
	return buf.Bytes()
}

// A hosted registry answers for what was published to it and nothing else: a
// module or version it does not have is a 404, the protocols' errors body is
// used, and no request reaches registry.terraform.io.
func TestModule_HostedMissIsA404AndNeverReachesUpstream(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "v"))
		for _, path := range []string{
			versionsPath("hashicorp", "consul", "aws"),
			downloadPath("hashicorp", "consul", "aws", "1.0.0"),
			downloadPath(nsAcme, modVPC, sysAWS, "9.9.9"),
			downloadPath(nsAcme, modVPC, sysAWS, "not-a-version"),
			versionsPath(nsAcme, modVPC, "azurerm"),
		} {
			rec := e.get(e.hosted, path, tokenOwner)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s: status = %d, want 404", path, rec.Code)
			}
			var doc struct {
				Errors []string `json:"errors"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || len(doc.Errors) != 1 {
				t.Errorf("%s: body %q is not the protocols' errors shape", path, rec.Body.String())
			}
		}
		if hits := e.upstreamHits.Load(); hits != 0 {
			t.Fatalf("%d requests reached the upstream, want none", hits)
		}
	})
}

// The mirror registry of the same tenant keeps live-proxying its upstream, and
// a hosted module of the tenant is not visible through it.
func TestModule_MirrorKeepsItsOwnPath(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "v"))
		rec := e.get(e.mirror, versionsPath("hashicorp", "consul", "aws"), tokenOwner)
		requireStatus(t, rec, http.StatusOK)
		if e.upstreamHits.Load() != 1 {
			t.Fatalf("upstream hits = %d, want the mirror's own request", e.upstreamHits.Load())
		}
	})
}

// Each hosted registry holds its own modules.
func TestModule_RegistriesAreIndependent(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "first"))
		requireStatus(t, e.get(e.second, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner), http.StatusNotFound)
		requireStatus(t, e.uploadModule(t, e.second.ID, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "second")), http.StatusCreated)

		rec := e.get(e.second, archiveLocation(t, e, e.second, nsAcme, modVPC, sysAWS, "1.0.0"), "")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), moduleArchive(t, "second")) {
			t.Fatal("the second registry serves another registry's archive")
		}
		// An archive URL issued by one registry does not work on the other.
		loc := archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, "1.0.0")
		requireStatus(t, e.get(e.second, loc, ""), http.StatusUnauthorized)
	})
}

func TestModule_ArchiveTokenBindsTheArtifact(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "v1"))
		e.mustUploadModule(t, nsAcme, "other", sysAWS, "1.0.0", moduleArchive(t, "secret"))
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "2.0.0", moduleArchive(t, "v2"))
		loc := archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, "1.0.0")
		u, _ := url.Parse(loc)
		token := u.Path[strings.LastIndex(u.Path, "/")+1:]

		// One leaked URL fetches that one artifact and nothing else.
		for name, path := range map[string]string{
			"another module":   "/terraform/modules/v1/archive/acme/other/aws/1.0.0/" + token,
			"another version":  "/terraform/modules/v1/archive/acme/vpc/aws/2.0.0/" + token,
			"another system":   "/terraform/modules/v1/archive/acme/vpc/azurerm/1.0.0/" + token,
			"a tampered token": "/terraform/modules/v1/archive/acme/vpc/aws/1.0.0/" + token + "x",
		} {
			if rec := e.get(e.hosted, path, ""); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s: status = %d, want 401", name, rec.Code)
			}
		}
		requireStatus(t, e.get(e.hosted, loc, ""), http.StatusOK)
	})
}

func TestModule_AuthAndTenants(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "v"))
		path := versionsPath(nsAcme, modVPC, sysAWS)

		requireStatus(t, e.get(e.hosted, path, ""), http.StatusUnauthorized)
		requireStatus(t, e.get(e.hosted, path, "cg_nonsense"), http.StatusUnauthorized)
		// A token of another tenant is valid for kurra but not for this registry.
		requireStatus(t, e.get(e.hosted, path, tokenOther), http.StatusForbidden)
		requireStatus(t, e.get(e.hosted, downloadPath(nsAcme, modVPC, sysAWS, "1.0.0"), tokenOther), http.StatusForbidden)
		// A read-only member of the tenant can read.
		requireStatus(t, e.get(e.hosted, path, tokenReader), http.StatusOK)

		// Unknown hosts are 404, whichever token is sent.
		ghost := registries.Registry{Hostname: "nobody." + baseDomain}
		requireStatus(t, e.get(ghost, path, tokenOwner), http.StatusNotFound)
	})
}

func TestModule_UploadRouteAuthAndRegistryChecks(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		archive := moduleArchive(t, "v")
		fields := [][2]string{{"namespace", nsAcme}, {"name", modVPC}, {"system", sysAWS}, {"version", "1.0.0"}}
		files := []file{{"archive", "m.tar.gz", archive}}

		requireStatus(t, e.post(t, "cg_nonsense", e.moduleUploadPath(e.hosted.ID), fields, files), http.StatusUnauthorized)
		if rec := e.post(t, tokenReader, e.moduleUploadPath(e.hosted.ID), fields, files); rec.Code != http.StatusForbidden {
			t.Errorf("a read-only member uploading: status = %d, want 403", rec.Code)
		}
		if rec := e.post(t, tokenOther, e.moduleUploadPath(e.hosted.ID), fields, files); rec.Code == http.StatusCreated {
			t.Errorf("another tenant's member uploaded to this tenant's registry")
		}
		// A mirror cannot be uploaded to; an unknown registry is a 404.
		requireStatus(t, e.post(t, tokenOwner, e.moduleUploadPath(e.mirror.ID), fields, files), http.StatusConflict)
		requireStatus(t, e.post(t, tokenOwner, e.moduleUploadPath("00000000-0000-4000-8000-0000000000ff"), fields, files), http.StatusNotFound)
		requireStatus(t, e.post(t, tokenOwner, e.moduleUploadPath("not-a-uuid"), fields, files), http.StatusNotFound)
		requireStatus(t, e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner), http.StatusNotFound)
	})
}

// An upload is refused once the organization's hosted-registry license lapses,
// and what was already published keeps being served.
func TestModule_LapsedLicenseRefusesUploadsOnly(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		archive := moduleArchive(t, "v")
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", archive)

		e.ent.licensed.Store(false)
		if rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.1.0", archive); rec.Code != http.StatusForbidden {
			t.Fatalf("upload after the lapse: status = %d, want 403", rec.Code)
		}
		if got := listVersions(t, e, e.hosted, nsAcme, modVPC, sysAWS); len(got) != 1 {
			t.Fatalf("versions after the lapse = %v, want the published one", got)
		}
		loc := archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, "1.0.0")
		rec := e.get(e.hosted, loc, "")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), archive) {
			t.Fatal("the archive is not served after the lapse")
		}
	})
}

// A removed registry answers 404 for everything, its archive URLs included,
// and still never reaches an upstream.
func TestModule_RemovedRegistryIs404(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "v"))
		loc := archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, "1.0.0")
		e.removeRegistry()
		requireStatus(t, e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner), http.StatusNotFound)
		requireStatus(t, e.get(e.hosted, loc, ""), http.StatusNotFound)
		requireStatus(t, e.get(e.hosted, "/.well-known/terraform.json", ""), http.StatusNotFound)
		if e.upstreamHits.Load() != 0 {
			t.Fatal("a removed registry reached an upstream")
		}
	})
}

// A removed release is never uploaded again, in any spelling.
func TestModule_TombstonedVersionCannotBePublishedAgain(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.tombstoneModule(nsAcme, modVPC, sysAWS, "1.0.0")
		for _, version := range []string{"1.0.0", "v1.0.0", "1.0.0+rebuild"} {
			if rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, version, moduleArchive(t, "v")); rec.Code != http.StatusConflict {
				t.Errorf("republish of %s: status = %d, want 409 (body %s)", version, rec.Code, rec.Body.String())
			}
		}
		requireStatus(t, e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner), http.StatusNotFound)
		requireStatus(t, e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.1", moduleArchive(t, "v")), http.StatusCreated)
	})
}

// Of N racing uploads of one release with different bytes exactly one wins and
// is the one served.
func TestModule_ConcurrentSameVersionKeepsTheWinner(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		const n = 8
		archives := make([][]byte, n)
		for i := range n {
			archives[i] = moduleArchive(t, "uploader "+string(rune('a'+i)))
		}
		codes := make([]int, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes[i] = e.uploadModule(t, e.hosted.ID, nsAcme, "race", sysAWS, "1.0.0", archives[i]).Code
			}()
		}
		close(start)
		wg.Wait()

		created, winner := 0, -1
		for i, code := range codes {
			switch code {
			case http.StatusCreated:
				created++
				winner = i
			case http.StatusConflict:
			default:
				t.Fatalf("uploader %d: status = %d, want 201 or 409", i, code)
			}
		}
		if created != 1 {
			t.Fatalf("created = %d of %d, want exactly 1 (codes %v)", created, n, codes)
		}
		rec := e.get(e.hosted, archiveLocation(t, e, e.hosted, nsAcme, "race", sysAWS, "1.0.0"), "")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), archives[winner]) {
			t.Fatalf("the served archive is not uploader %d's, the 201 winner's", winner)
		}
	})
}

// Concurrent first uploads of different versions of a new module all succeed.
func TestModule_ConcurrentFirstUploadsOfNewModule(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		const n = 6
		codes := make([]int, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i] = e.uploadModule(t, e.hosted.ID, nsAcme, "fresh", sysAWS, "1.0."+string(rune('0'+i)), moduleArchive(t, "x")).Code
			}()
		}
		wg.Wait()
		for i, code := range codes {
			if code != http.StatusCreated {
				t.Fatalf("first upload %d: status = %d, want 201", i, code)
			}
		}
		if got := listVersions(t, e, e.hosted, nsAcme, "fresh", sysAWS); len(got) != n {
			t.Fatalf("versions = %v, want %d", got, n)
		}
	})
}

// The purge hook of a registry removes its rows through the stores the
// handler reads from.
func TestModule_PurgeHookDeletesRows(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "v"))
		hook := terraformpackage.NewPurgeHook(e.modules, e.providers)
		if err := hook.PurgeRegistry(context.Background(), e.hosted); err != nil {
			t.Fatal(err)
		}
		requireStatus(t, e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner), http.StatusNotFound)
	})
}
