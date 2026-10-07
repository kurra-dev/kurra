package api

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var (
	mavenAgeCutoff = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	mavenAgeTimes  = map[string]time.Time{
		"1.0": mavenAgeCutoff.Add(-48 * time.Hour),
		"2.0": mavenAgeCutoff.Add(-24 * time.Hour),
		"3.0": mavenAgeCutoff.Add(time.Hour),
	}
)

const mavenAgeDoc = `<?xml version="1.0" encoding="UTF-8"?>
<metadata>
  <groupId>org.acme</groupId>
  <artifactId>lib</artifactId>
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

const mavenAgeGroupDoc = `<metadata>
  <groupId>org.acme</groupId>
  <plugins>
    <plugin><name>Acme</name><prefix>acme</prefix><artifactId>lib</artifactId></plugin>
  </plugins>
</metadata>
`

const mavenAgeFiltered = `<?xml version="1.0" encoding="UTF-8"?>
<metadata>
  <groupId>org.acme</groupId>
  <artifactId>lib</artifactId>
  <versioning>
    <latest>2.0</latest>
    <release>2.0</release>
    <versions>
      <version>1.0</version>
      <version>2.0</version>
    </versions>
    <lastUpdated>20260101000000</lastUpdated>
  </versioning>
</metadata>
`

// mavenAgeDigests are the checksum suffixes the fake upstream serves for
// maven-metadata.xml, computed from the unfiltered document.
var mavenAgeDigests = map[string]func([]byte) string{
	"sha1":   func(b []byte) string { s := sha1.Sum(b); return hex.EncodeToString(s[:]) },
	"md5":    func(b []byte) string { s := md5.Sum(b); return hex.EncodeToString(s[:]) },
	"sha256": func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) },
	"sha512": func(b []byte) string { s := sha512.Sum512(b); return hex.EncodeToString(s[:]) },
}

// mavenAgeEnv is a Maven mirror "age" whose upstream lists 1.0, 2.0 and 3.0
// of org.acme:lib, a plugin-list document for org.acme, and the checksums of
// the unfiltered documents.
func mavenAgeEnv(t *testing.T, rule *ageTestRule) *mavenMirrorEnv {
	t.Helper()
	env := newMavenMirrorEnv(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"upstream-etag"`)
		path := strings.TrimPrefix(r.URL.Path, "/")
		docs := map[string]string{
			"org/acme/lib/maven-metadata.xml": mavenAgeDoc,
			"org/acme/maven-metadata.xml":     mavenAgeGroupDoc,
		}
		for p, doc := range docs {
			if path == p {
				w.Header().Set("Content-Type", "application/xml")
				_, _ = w.Write([]byte(doc))
				return
			}
			for algo, sum := range mavenAgeDigests {
				if path == p+"."+algo {
					_, _ = w.Write([]byte(sum([]byte(doc))))
					return
				}
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(up.Close)
	env.addMirror(t, "age", up.URL, "")
	if rule != nil {
		env.deps.Gateway.Age = ageTestChecker{rule: *rule}
	}
	return env
}

func mavenAgeRule() *ageTestRule {
	return &ageTestRule{cutoff: mavenAgeCutoff, times: mavenAgeTimes}
}

func TestMavenAge_MetadataHidesTooNew(t *testing.T) {
	env := mavenAgeEnv(t, mavenAgeRule())
	rec := env.get("/maven/age/org/acme/lib/maven-metadata.xml")
	if rec.Code != http.StatusOK || rec.Body.String() != mavenAgeFiltered {
		t.Fatalf("status = %d body:\n%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/xml") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if rec.Header().Get("ETag") != "" {
		t.Fatalf("a stale validator was relayed: %q", rec.Header().Get("ETag"))
	}
}

func TestMavenAge_ChecksumsMatchFilteredDocument(t *testing.T) {
	env := mavenAgeEnv(t, mavenAgeRule())
	for algo, sum := range mavenAgeDigests {
		rec := env.get("/maven/age/org/acme/lib/maven-metadata.xml." + algo)
		want := sum([]byte(mavenAgeFiltered))
		if rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Fatalf("%s: status = %d body = %q, want %q", algo, rec.Code, rec.Body.String(), want)
		}
		if rec.Body.String() == sum([]byte(mavenAgeDoc)) {
			t.Fatalf("%s: the upstream's checksum of the unfiltered document was served", algo)
		}
	}
}

func TestMavenAge_SignatureOfFilteredDocumentIs404(t *testing.T) {
	env := mavenAgeEnv(t, mavenAgeRule())
	if rec := env.get("/maven/age/org/acme/lib/maven-metadata.xml.asc"); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestMavenAge_NothingHiddenServesUpstreamBytes(t *testing.T) {
	rule := &ageTestRule{cutoff: mavenAgeCutoff.Add(48 * time.Hour), times: mavenAgeTimes}
	env := mavenAgeEnv(t, rule)
	if rec := env.get("/maven/age/org/acme/lib/maven-metadata.xml"); rec.Body.String() != mavenAgeDoc {
		t.Fatalf("body:\n%s", rec.Body.String())
	}
	want := mavenAgeDigests["sha1"]([]byte(mavenAgeDoc))
	if rec := env.get("/maven/age/org/acme/lib/maven-metadata.xml.sha1"); rec.Body.String() != want {
		t.Fatalf("sha1 = %q, want the upstream's %q", rec.Body.String(), want)
	}
}

func TestMavenAge_GroupMetadataUntouched(t *testing.T) {
	env := mavenAgeEnv(t, mavenAgeRule())
	if rec := env.get("/maven/age/org/acme/maven-metadata.xml"); rec.Body.String() != mavenAgeGroupDoc {
		t.Fatalf("body:\n%s", rec.Body.String())
	}
	want := mavenAgeDigests["sha1"]([]byte(mavenAgeGroupDoc))
	if rec := env.get("/maven/age/org/acme/maven-metadata.xml.sha1"); rec.Body.String() != want {
		t.Fatalf("sha1 = %q, want %q", rec.Body.String(), want)
	}
}

func TestMavenAge_AllHidden(t *testing.T) {
	rule := &ageTestRule{cutoff: mavenAgeCutoff.Add(-100 * time.Hour), times: mavenAgeTimes}
	env := mavenAgeEnv(t, rule)
	rec := env.get("/maven/age/org/acme/lib/maven-metadata.xml")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || strings.Contains(body, "<version>") || strings.Contains(body, "<latest>") || strings.Contains(body, "<release>") {
		t.Fatalf("status = %d body:\n%s", rec.Code, body)
	}
	if !strings.Contains(body, "<lastUpdated>20260101000000</lastUpdated>") {
		t.Fatalf("lastUpdated lost:\n%s", body)
	}
}

func TestMavenAge_NoRuleIsUntouched(t *testing.T) {
	env := mavenAgeEnv(t, nil)
	if rec := env.get("/maven/age/org/acme/lib/maven-metadata.xml"); rec.Body.String() != mavenAgeDoc {
		t.Fatalf("no checker: body:\n%s", rec.Body.String())
	}
	env.deps.Gateway.Age = ageTestChecker{}
	rec := env.get("/maven/age/org/acme/lib/maven-metadata.xml")
	if rec.Body.String() != mavenAgeDoc {
		t.Fatalf("nil rule: body:\n%s", rec.Body.String())
	}
	want := mavenAgeDigests["sha1"]([]byte(mavenAgeDoc))
	if rec := env.get("/maven/age/org/acme/lib/maven-metadata.xml.sha1"); rec.Body.String() != want {
		t.Fatalf("sha1 = %q", rec.Body.String())
	}
}

func TestMavenAge_SplitMetadata(t *testing.T) {
	for path, want := range map[string][2]string{
		"org/acme/lib/maven-metadata.xml":        {"org/acme/lib/maven-metadata.xml", ""},
		"org/acme/lib/maven-metadata.xml.sha256": {"org/acme/lib/maven-metadata.xml", "sha256"},
		"maven-metadata.xml.md5":                 {"maven-metadata.xml", "md5"},
		"org/acme/lib/1.0/lib-1.0.jar":           {"", ""},
		".meta/prefixes.txt":                     {"", ""},
	} {
		base, suffix := mavenSplitMetadata(path)
		if base != want[0] || suffix != want[1] {
			t.Fatalf("%s: got %q, %q", path, base, suffix)
		}
	}
}
