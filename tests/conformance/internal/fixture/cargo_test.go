package fixture

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type indexLine struct {
	Name    string `json:"name"`
	Vers    string `json:"vers"`
	Cksum   string `json:"cksum"`
	PubTime string `json:"pubtime"`
	Deps    []struct {
		Name string `json:"name"`
		Req  string `json:"req"`
	} `json:"deps"`
}

func cargoIndex(t *testing.T, base, name string) []indexLine {
	t.Helper()
	resp, body := get(t, base+"/"+CargoIndexPath(name))
	if resp.StatusCode != 200 {
		t.Fatalf("index %s status = %d", name, resp.StatusCode)
	}
	var lines []indexLine
	for _, l := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		var line indexLine
		if err := json.Unmarshal([]byte(l), &line); err != nil {
			t.Fatalf("index line %q: %v", l, err)
		}
		lines = append(lines, line)
	}
	return lines
}

func TestCargoIndexPaths(t *testing.T) {
	for name, want := range map[string]string{
		"a": "1/a", "ab": "2/ab", "abc": "3/a/abc", "conf-simple": "co/nf/conf-simple", "Serde": "se/rd/serde",
	} {
		if got := CargoIndexPath(name); got != want {
			t.Errorf("CargoIndexPath(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestCargoConfigAndIndex(t *testing.T) {
	ts := httptest.NewServer(Cargo(CargoDefaultPackages()))
	t.Cleanup(ts.Close)

	resp, body := get(t, ts.URL+"/config.json")
	var cfg map[string]string
	if resp.StatusCode != 200 || json.Unmarshal(body, &cfg) != nil || cfg["dl"] != ts.URL+"/api/v1/crates" {
		t.Fatalf("config = %d %s", resp.StatusCode, body)
	}

	lines := cargoIndex(t, ts.URL, "conf-transitive-t1")
	if len(lines) != 1 || len(lines[0].Deps) != 1 || lines[0].Deps[0].Name != "conf-simple-t1" || lines[0].Deps[0].Req != "^1.0.0" {
		t.Fatalf("transitive index = %+v", lines)
	}

	multi := cargoIndex(t, ts.URL, "conf-versions-t1")
	if len(multi) != 2 {
		t.Fatalf("multi-version index = %+v", multi)
	}
	old, _ := time.Parse(time.RFC3339, multi[0].PubTime)
	fresh, _ := time.Parse(time.RFC3339, multi[1].PubTime)
	if time.Since(old) < 300*24*time.Hour || time.Since(fresh) > 2*time.Hour {
		t.Errorf("pubtimes = %s, %s", multi[0].PubTime, multi[1].PubTime)
	}

	if line := cargoIndex(t, ts.URL, "conf-notime-t1")[0]; line.PubTime != "" {
		t.Errorf("notime index carries a pubtime: %+v", line)
	}
	if resp, _ := get(t, ts.URL+"/"+CargoIndexPath("conf-nothing")); resp.StatusCode != 404 {
		t.Errorf("unknown crate status = %d", resp.StatusCode)
	}
	if resp, _ := get(t, ts.URL+"/zz/zz/conf-simple-t1"); resp.StatusCode != 404 {
		t.Errorf("index at the wrong path status = %d", resp.StatusCode)
	}
}

func TestCargoIndexRevalidates(t *testing.T) {
	ts := httptest.NewServer(Cargo(CargoDefaultPackages()))
	t.Cleanup(ts.Close)
	path := ts.URL + "/" + CargoIndexPath("conf-simple")
	resp, _ := get(t, path)
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Fatal("index carries no ETag")
	}
	if again, _ := get(t, path, "If-None-Match", etag); again.StatusCode != 304 {
		t.Errorf("revalidation status = %d", again.StatusCode)
	}
}

func TestCargoCrateMatchesIndexChecksum(t *testing.T) {
	ts := httptest.NewServer(Cargo(CargoDefaultPackages()))
	t.Cleanup(ts.Close)

	line := cargoIndex(t, ts.URL, "conf-simple-t1")[0]
	resp, crate := get(t, ts.URL+"/api/v1/crates/conf-simple-t1/1.0.0/download")
	if resp.StatusCode != 200 {
		t.Fatalf("download status = %d", resp.StatusCode)
	}
	if sum := sha256.Sum256(crate); hex.EncodeToString(sum[:]) != line.Cksum {
		t.Errorf("cksum %s does not match the crate", line.Cksum)
	}

	gz, err := gzip.NewReader(bytes.NewReader(crate))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err != nil {
			break
		}
		b, _ := io.ReadAll(tr)
		files[hdr.Name] = string(b)
	}
	if files["conf-simple-t1-1.0.0/MARKER"] != CargoMarker("conf-simple-t1", "1.0.0") ||
		!strings.Contains(files["conf-simple-t1-1.0.0/Cargo.toml"], `name = "conf-simple-t1"`) ||
		files["conf-simple-t1-1.0.0/src/lib.rs"] == "" {
		t.Errorf("crate files = %v", files)
	}

	if resp, _ := get(t, ts.URL+"/api/v1/crates/conf-simple-t1/9.9.9/download"); resp.StatusCode != 404 {
		t.Errorf("unknown version status = %d", resp.StatusCode)
	}
}

func TestCargoBadChecksum(t *testing.T) {
	ts := httptest.NewServer(Cargo(CargoDefaultPackages()))
	t.Cleanup(ts.Close)

	line := cargoIndex(t, ts.URL, "conf-invalid-integrity-t1")[0]
	_, crate := get(t, ts.URL+"/api/v1/crates/conf-invalid-integrity-t1/1.0.0/download")
	if sum := sha256.Sum256(crate); hex.EncodeToString(sum[:]) == line.Cksum {
		t.Error("the bad-checksum crate advertises its real checksum")
	}
}
