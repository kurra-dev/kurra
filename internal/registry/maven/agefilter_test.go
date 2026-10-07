package maven

import (
	"reflect"
	"strings"
	"testing"
)

const filterDoc = `<?xml version="1.0" encoding="UTF-8"?>
<metadata modelVersion="1.1.0">
  <groupId>org.acme</groupId>
  <artifactId>lib</artifactId>
  <x-custom attr="1"><nested>keep</nested></x-custom>
  <versioning>
    <latest>3.0</latest>
    <release>3.0</release>
    <versions>
      <version>1.0</version>
      <version>2.0</version>
      <version>3.0</version>
    </versions>
    <lastUpdated>20260101000000</lastUpdated>
  </versioning>
</metadata>
`

func hideSet(vs ...string) func(string) bool {
	return func(v string) bool {
		for _, h := range vs {
			if v == h {
				return true
			}
		}
		return false
	}
}

func TestMetadataVersions(t *testing.T) {
	if got := MetadataVersions([]byte(filterDoc)); !reflect.DeepEqual(got, []string{"1.0", "2.0", "3.0"}) {
		t.Fatalf("got %v", got)
	}
	if got := MetadataVersions([]byte(groupDoc)); got != nil {
		t.Fatalf("group metadata: got %v", got)
	}
}

func TestFilterMetadata_HidesAndRepoints(t *testing.T) {
	out, changed := FilterMetadata([]byte(filterDoc), hideSet("3.0"))
	if !changed {
		t.Fatal("not changed")
	}
	want := strings.Replace(filterDoc, "      <version>3.0</version>\n", "", 1)
	want = strings.ReplaceAll(want, "<latest>3.0</latest>", "<latest>2.0</latest>")
	want = strings.ReplaceAll(want, "<release>3.0</release>", "<release>2.0</release>")
	if string(out) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestFilterMetadata_HidesMiddleKeepsLatest(t *testing.T) {
	out, changed := FilterMetadata([]byte(filterDoc), hideSet("2.0"))
	want := strings.Replace(filterDoc, "      <version>2.0</version>\n", "", 1)
	if !changed || string(out) != want {
		t.Fatalf("changed = %v, got:\n%s", changed, out)
	}
}

func TestFilterMetadata_NothingHiddenIsIdentical(t *testing.T) {
	out, changed := FilterMetadata([]byte(filterDoc), hideSet())
	if changed || string(out) != filterDoc {
		t.Fatalf("changed = %v", changed)
	}
}

func TestFilterMetadata_AllHiddenRemovesLatestAndRelease(t *testing.T) {
	out, changed := FilterMetadata([]byte(filterDoc), hideSet("1.0", "2.0", "3.0"))
	s := string(out)
	if !changed || strings.Contains(s, "<latest>") || strings.Contains(s, "<release>") || strings.Contains(s, "<version>") {
		t.Fatalf("changed = %v:\n%s", changed, s)
	}
	for _, keep := range []string{"<lastUpdated>20260101000000</lastUpdated>", `<x-custom attr="1"><nested>keep</nested></x-custom>`, "<versions>", "</versions>", "</metadata>"} {
		if !strings.Contains(s, keep) {
			t.Fatalf("lost %q:\n%s", keep, s)
		}
	}
	if got := MetadataVersions(out); len(got) != 0 {
		t.Fatalf("versions left: %v", got)
	}
}

func TestFilterMetadata_LatestSkipsSnapshot(t *testing.T) {
	doc := strings.Replace(filterDoc, "      <version>3.0</version>\n", "      <version>2.5-SNAPSHOT</version>\n      <version>3.0</version>\n", 1)
	out, _ := FilterMetadata([]byte(doc), hideSet("3.0"))
	if !strings.Contains(string(out), "<latest>2.0</latest>") || !strings.Contains(string(out), "<release>2.0</release>") {
		t.Fatalf("got:\n%s", out)
	}
	if !strings.Contains(string(out), "2.5-SNAPSHOT") {
		t.Fatalf("snapshot dropped:\n%s", out)
	}
}

func TestFilterMetadata_LatestNotHiddenIsLeft(t *testing.T) {
	doc := strings.ReplaceAll(filterDoc, "<latest>3.0</latest>", "<latest>1.0</latest>")
	out, _ := FilterMetadata([]byte(doc), hideSet("2.0"))
	if !strings.Contains(string(out), "<latest>1.0</latest>") {
		t.Fatalf("got:\n%s", out)
	}
}

func TestFilterMetadata_SingleLine(t *testing.T) {
	doc := `<metadata><versioning><latest>2</latest><versions><version>1</version><version>2</version></versions></versioning></metadata>`
	out, changed := FilterMetadata([]byte(doc), hideSet("2"))
	want := `<metadata><versioning><latest>1</latest><versions><version>1</version></versions></versioning></metadata>`
	if !changed || string(out) != want {
		t.Fatalf("got %s", out)
	}
}

const groupDoc = `<metadata>
  <plugins>
    <plugin><name>Acme</name><prefix>acme</prefix><artifactId>acme-maven-plugin</artifactId></plugin>
  </plugins>
</metadata>
`

func TestFilterMetadata_GroupAndSnapshotMetadataUntouched(t *testing.T) {
	snapshot := `<metadata><versioning><snapshot><timestamp>20260101.120000</timestamp><buildNumber>1</buildNumber></snapshot><snapshotVersions><snapshotVersion><extension>jar</extension><value>1.0-20260101.120000-1</value></snapshotVersion></snapshotVersions></versioning></metadata>`
	for _, doc := range []string{groupDoc, snapshot, "", "not xml"} {
		out, changed := FilterMetadata([]byte(doc), func(string) bool { return true })
		if changed || string(out) != doc {
			t.Fatalf("changed %q", doc)
		}
	}
}
