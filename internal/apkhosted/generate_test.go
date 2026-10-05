package apkhosted

import (
	"bytes"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkpackage"
)

func TestBuildIndex_SkipsUnindexableStoredEntry(t *testing.T) {
	pkg := func(name string, depends ...string) apkpackage.Package {
		return apkpackage.Package{
			Checksum: "Q1abc", SizeBytes: 10,
			Entry: apkfile.IndexEntry{Name: name, Version: "1.0-r0", Arch: "x86_64", Depends: depends},
		}
	}
	ref := apkpackage.RepoRef{Branch: "v3.20", Repo: "main", Arch: "x86_64"}
	got, err := buildIndex(ref, []apkpackage.Package{pkg("good", "libc"), pkg("poisoned", "a b"), pkg("fine")})
	if err != nil {
		t.Fatalf("buildIndex: %v", err)
	}
	idx, err := apkfile.ParseIndex(bytes.NewReader(got.data))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range idx.Entries {
		names = append(names, e.Name)
	}
	if strings.Join(names, ",") != "fine,good" {
		t.Fatalf("indexed %v, want fine and good only", names)
	}
}
