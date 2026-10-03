package mavenpackage_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/mavenpackage"
)

// The order Maven documents for its version comparison, lowest first; the
// versions on one line are equal.
// https://maven.apache.org/pom.html#version-order-specification
func TestCompareVersions_DocumentedOrder(t *testing.T) {
	ordered := [][]string{
		{"1-alpha2snapshot"},
		{"1-alpha2"},
		{"1-alpha-123"},
		{"1-beta-2"},
		{"1-beta123"},
		{"1-m2"},
		{"1-m11"},
		{"1-rc"},
		{"1-cr2"},
		{"1-rc123"},
		{"1-SNAPSHOT"},
		{"1", "1-ga", "1-final", "1.0", "1.0.0"},
		{"1-sp"},
		{"1-sp2"},
		{"1-sp123"},
		{"1-abc"},
		{"1-def"},
		{"1-pom-1"},
		{"1-1-snapshot"},
		{"1-1"},
		{"1-2"},
		{"1-123"},
	}
	for i, group := range ordered {
		for _, a := range group {
			for _, b := range group {
				if c := mavenpackage.CompareVersions(a, b); c != 0 {
					t.Errorf("CompareVersions(%q, %q) = %d, want 0", a, b, c)
				}
			}
			for _, later := range ordered[i+1:] {
				for _, b := range later {
					if c := mavenpackage.CompareVersions(a, b); c >= 0 {
						t.Errorf("CompareVersions(%q, %q) = %d, want < 0", a, b, c)
					}
					if c := mavenpackage.CompareVersions(b, a); c <= 0 {
						t.Errorf("CompareVersions(%q, %q) = %d, want > 0", b, a, c)
					}
				}
			}
		}
	}
}

func TestCompareVersions_Common(t *testing.T) {
	less := [][2]string{
		{"1.0", "1.0.1"},
		{"1.9", "1.10"},
		{"1.0-SNAPSHOT", "1.0"},
		{"1.0-alpha-1", "1.0-beta-1"},
		{"1.0-beta-1", "1.0-SNAPSHOT"},
		{"2.0.0-rc1", "2.0.0"},
		{"2.0.0", "2.0.0-sp1"},
		{"1.0", "1.0.0.1"},
		{"4.13", "4.13.2"},
		{"1.2.3", "1.10.0"},
		{"1.0-SNAPSHOT", "1.1-SNAPSHOT"},
	}
	for _, c := range less {
		if got := mavenpackage.CompareVersions(c[0], c[1]); got >= 0 {
			t.Errorf("CompareVersions(%q, %q) = %d, want < 0", c[0], c[1], got)
		}
		if got := mavenpackage.CompareVersions(c[1], c[0]); got <= 0 {
			t.Errorf("CompareVersions(%q, %q) = %d, want > 0", c[1], c[0], got)
		}
	}
}

func TestParseVersion(t *testing.T) {
	cases := []struct {
		in       string
		key      string
		snapshot bool
		bad      bool
	}{
		{in: "1.0", key: "1.0"},
		{in: "1.0.0", key: "1.0.0"}, // a different coordinate from 1.0
		{in: "1.0-SNAPSHOT", key: "1.0-SNAPSHOT", snapshot: true},
		{in: "2.3.4-rc1", key: "2.3.4-rc1"},
		{in: "1.0-snapshot", bad: true},
		{in: "1.0-20260101.120000-3", bad: true},
		{in: "a/b", bad: true},
		{in: "1 0", bad: true},
		{in: "", bad: true},
	}
	for _, tc := range cases {
		key, snapshot, err := mavenpackage.ParseVersion(tc.in)
		if tc.bad {
			if err == nil {
				t.Errorf("ParseVersion(%q) = %q, want an error", tc.in, key)
			}
			continue
		}
		if err != nil || key != tc.key || snapshot != tc.snapshot {
			t.Errorf("ParseVersion(%q) = %q, %v, %v; want %q, %v", tc.in, key, snapshot, err, tc.key, tc.snapshot)
		}
	}
}

func TestParsePath(t *testing.T) {
	type want struct {
		kind     mavenpackage.PathKind
		group    string
		artifact string
		version  string
		file     string
		fileKind string
		checksum string
		stamp    string
		number   int
		snapshot bool
	}
	cases := map[string]want{
		"com/acme/billing/1.0.0/billing-1.0.0.jar":                                    {kind: mavenpackage.PathFile, group: "com.acme", artifact: "billing", version: "1.0.0", file: "billing-1.0.0.jar", fileKind: mavenpackage.KindContent},
		"com/acme/billing/1.0.0/billing-1.0.0-sources.jar":                            {kind: mavenpackage.PathFile, group: "com.acme", artifact: "billing", version: "1.0.0", file: "billing-1.0.0-sources.jar", fileKind: mavenpackage.KindContent},
		"com/acme/billing/1.0.0/billing-1.0.0.pom.sha1":                               {kind: mavenpackage.PathFile, group: "com.acme", artifact: "billing", version: "1.0.0", file: "billing-1.0.0.pom", fileKind: mavenpackage.KindContent, checksum: "sha1"},
		"com/acme/billing/1.0.0/billing-1.0.0.jar.asc":                                {kind: mavenpackage.PathFile, group: "com.acme", artifact: "billing", version: "1.0.0", file: "billing-1.0.0.jar.asc", fileKind: mavenpackage.KindSignature},
		"com/acme/billing/1.0.0/billing-1.0.0.jar.asc.sha256":                         {kind: mavenpackage.PathFile, group: "com.acme", artifact: "billing", version: "1.0.0", file: "billing-1.0.0.jar.asc", fileKind: mavenpackage.KindSignature, checksum: "sha256"},
		"com/acme/billing/1.0.0/billing-1.0.0.jar.sigstore.json":                      {kind: mavenpackage.PathFile, group: "com.acme", artifact: "billing", version: "1.0.0", file: "billing-1.0.0.jar.sigstore.json", fileKind: mavenpackage.KindSigstore},
		"com/acme/billing/1.0.0/billing-1.0.0.module":                                 {kind: mavenpackage.PathFile, group: "com.acme", artifact: "billing", version: "1.0.0", file: "billing-1.0.0.module", fileKind: mavenpackage.KindContent},
		"junit/junit/4.13.2/junit-4.13.2.jar":                                         {kind: mavenpackage.PathFile, group: "junit", artifact: "junit", version: "4.13.2", file: "junit-4.13.2.jar", fileKind: mavenpackage.KindContent},
		"io/x/jakarta.servlet-api/6.0.0/jakarta.servlet-api-6.0.0.jar":                {kind: mavenpackage.PathFile, group: "io.x", artifact: "jakarta.servlet-api", version: "6.0.0", file: "jakarta.servlet-api-6.0.0.jar", fileKind: mavenpackage.KindContent},
		"com/acme/billing/1.0-SNAPSHOT/billing-1.0-20260101.120000-3.jar":             {kind: mavenpackage.PathFile, group: "com.acme", artifact: "billing", version: "1.0-SNAPSHOT", file: "billing-1.0-20260101.120000-3.jar", fileKind: mavenpackage.KindContent, stamp: "20260101.120000", number: 3, snapshot: true},
		"com/acme/billing/1.0-SNAPSHOT/billing-1.0-20260101.120000-3-sources.jar.asc": {kind: mavenpackage.PathFile, group: "com.acme", artifact: "billing", version: "1.0-SNAPSHOT", file: "billing-1.0-20260101.120000-3-sources.jar.asc", fileKind: mavenpackage.KindSignature, stamp: "20260101.120000", number: 3, snapshot: true},
		"com/acme/billing/1.0-SNAPSHOT/billing-1.0-SNAPSHOT.jar":                      {kind: mavenpackage.PathFile, group: "com.acme", artifact: "billing", version: "1.0-SNAPSHOT", file: "billing-1.0-SNAPSHOT.jar", fileKind: mavenpackage.KindContent, snapshot: true},
		"com/acme/billing/maven-metadata.xml":                                         {kind: mavenpackage.PathMetadata},
		"com/acme/billing/maven-metadata.xml.sha1":                                    {kind: mavenpackage.PathMetadata, checksum: "sha1"},
		"com/acme/billing/1.0-SNAPSHOT/maven-metadata.xml":                            {kind: mavenpackage.PathMetadata},
		"com/acme/maven-metadata.xml":                                                 {kind: mavenpackage.PathMetadata},
		// Not part of the layout.
		".meta/prefixes.txt":                                              {kind: mavenpackage.PathOther},
		"com/acme/billing/1.0.0/other-1.0.0.jar":                          {kind: mavenpackage.PathOther},
		"com/acme/billing/1.0.0/billing-1.0.0":                            {kind: mavenpackage.PathOther},
		"com/acme/billing/1.0.0/billing-1.0.0x.jar":                       {kind: mavenpackage.PathOther},
		"com/acme/billing/1.0-SNAPSHOT/billing-2.0-20260101.120000-3.jar": {kind: mavenpackage.PathOther},
		"com/acme/billing/1.0-SNAPSHOT/billing-1.0-20260101.120000-0.jar": {kind: mavenpackage.PathOther},
		"com/my.pkg/billing/1.0.0/billing-1.0.0.jar":                      {kind: mavenpackage.PathOther},
		"billing/1.0.0/billing-1.0.0.jar":                                 {kind: mavenpackage.PathOther},
		"com/acme/billing/1.0.0/":                                         {kind: mavenpackage.PathOther},
	}
	for path, w := range cases {
		path = strings.TrimSuffix(path, "/")
		p, err := mavenpackage.ParsePath(path)
		if err != nil {
			t.Errorf("ParsePath(%q): %v", path, err)
			continue
		}
		if p.Kind != w.kind {
			t.Errorf("ParsePath(%q).Kind = %v, want %v", path, p.Kind, w.kind)
			continue
		}
		if p.Checksum != w.checksum {
			t.Errorf("ParsePath(%q).Checksum = %q, want %q", path, p.Checksum, w.checksum)
		}
		if w.kind != mavenpackage.PathFile {
			continue
		}
		if p.GroupID != w.group || p.ArtifactID != w.artifact || p.Version != w.version || p.Filename != w.file ||
			p.FileKind != w.fileKind || p.BuildTimestamp != w.stamp || p.BuildNumber != w.number || p.Snapshot != w.snapshot {
			t.Errorf("ParsePath(%q) = %+v, want %+v", path, p, w)
		}
	}
}

func TestParsePath_RejectsUnsafePaths(t *testing.T) {
	for _, path := range []string{
		"",
		"com//acme/billing/1.0/billing-1.0.jar",
		"com/./acme/billing/1.0/billing-1.0.jar",
		"com/../acme/billing/1.0/billing-1.0.jar",
		"com/acme/billing/1.0/billing-1.0.jar?x=1",
		"com/acme/billing/1.0/billing-1.0.jar#frag",
		"com/acme/billing/1.0/billing%2e1.0.jar",
		"com/acme/billing/1.0/bill ing-1.0.jar",
		"com/acme/billing/1.0/billing-1.0\x00.jar",
		"com/acme\\billing/1.0/billing-1.0.jar",
		"com/acme/billing/1.0-snapshot/billing-1.0-snapshot.jar",
	} {
		if p, err := mavenpackage.ParsePath(path); !errors.Is(err, mavenpackage.ErrBadPath) {
			t.Errorf("ParsePath(%q) = %+v, %v; want ErrBadPath", path, p, err)
		}
	}
}

func TestFileServed(t *testing.T) {
	ready := mavenpackage.Version{State: mavenpackage.StateReady}
	staged := mavenpackage.Version{State: mavenpackage.StateStaged}
	complete := mavenpackage.File{State: mavenpackage.FileStateComplete}
	cases := []struct {
		name string
		v    mavenpackage.Version
		f    mavenpackage.File
		want bool
	}{
		{"complete in a ready version", ready, complete, true},
		{"complete in a staged version", staged, complete, false},
		{"pending in a ready version", ready, mavenpackage.File{State: mavenpackage.FileStatePending}, false},
		{"in a ready build", ready, mavenpackage.File{State: mavenpackage.FileStateComplete, BuildID: "b", BuildState: mavenpackage.BuildReady}, true},
		{"in a staged build", ready, mavenpackage.File{State: mavenpackage.FileStateComplete, BuildID: "b", BuildState: mavenpackage.BuildStaged}, false},
		{"in a removed version", mavenpackage.Version{State: mavenpackage.StateRemoved}, complete, false},
	}
	for _, tc := range cases {
		if got := tc.f.Served(tc.v); got != tc.want {
			t.Errorf("%s: Served = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestBlobKeyIsUnderTheRegistryPrefix(t *testing.T) {
	const registryID = "00000000-0000-0000-0000-00000000a001"
	if got, want := mavenpackage.BlobKey(registryID, "abc"), registryID+"/maven/blobs/sha256/abc"; got != want {
		t.Fatalf("BlobKey = %q, want %q", got, want)
	}
}
