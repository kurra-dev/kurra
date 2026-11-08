package ocibuild

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// Real statements, each the linux/amd64 provenance of a public image, with
// that platform manifest's digest.
var fixtures = []struct{ name, digest string }{
	{"nginx-v02", "sha256:5cb45c65713151f856f6b64f6a9b6a96b74d6a10709a7aa18919a444fd00bffa"},
	{"dockerfile-v1-max", "sha256:7b32114e84ca21aeb2d6f871a0b62b3a0762193f75d9afd048ee4cbe889f3148"},
	{"buildkit-v1-max", "sha256:97719ccb2ac86fb44fd36f330a6d302f63dddd5326f3ada24f9c05ccac0d9098"},
	{"goreleaser-v1-min", "sha256:aa83f6f91cba606bade3f95619a38ba8a8c6317e57fbaf921a90e192390db4f6"},
	{"prometheus-v1-min", "sha256:89c1a644817e9ad70fa2af76c84898e327c1de7063735f962e8313b1e28672c3"},
	{"homeassistant-v1-local", "sha256:078222f9ea47cf47b172a301c2c45a1d2344b9d666827729b71fc3f7d7a57592"},
}

func TestParse_Golden(t *testing.T) {
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			stmt, err := os.ReadFile(filepath.Join("testdata", fx.name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			att, state, err := Parse(stmt, fx.digest)
			if err != nil || state != StateFetched {
				t.Fatalf("Parse = %s, %v", state, err)
			}
			got, err := json.MarshalIndent(att, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			golden := filepath.Join("testdata", fx.name+".golden.json")
			if *update {
				if err := os.WriteFile(golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v; run go test ./internal/ocibuild -run TestParse_Golden -update", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("Parse(%s) differs from %s; run with -update and review the diff:\n%s", fx.name, golden, got)
			}
		})
	}
}

// The fields each fixture exists for, so a golden rewrite cannot quietly
// lose them.
func TestParse_Fixtures(t *testing.T) {
	parse := func(name, digest string) Attestation {
		t.Helper()
		stmt, err := os.ReadFile(filepath.Join("testdata", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		att, state, err := Parse(stmt, digest)
		if err != nil || state != StateFetched {
			t.Fatalf("Parse(%s) = %s, %v", name, state, err)
		}
		return att
	}

	nginx := parse(fixtures[0].name, fixtures[0].digest)
	if nginx.SourceRepository != "https://github.com/nginx/docker-nginx" || nginx.SourceRef != "6fabb4c960a02a1e576d2789974c45f4cd2aa854" || nginx.SourcePath != "mainline/debian/Dockerfile" {
		t.Errorf("nginx source = %q %q %q", nginx.SourceRepository, nginx.SourceRef, nginx.SourcePath)
	}
	if nginx.BuilderID != "https://github.com/docker-library" || !nginx.SubjectMatches || nginx.PredicateType != PredicateSLSAv02 {
		t.Errorf("nginx builder %q subject %v predicate %q", nginx.BuilderID, nginx.SubjectMatches, nginx.PredicateType)
	}
	if !strings.Contains(nginx.Dockerfile, "\nFROM debian:trixie-slim\n") || nginx.DockerfileTruncated {
		t.Errorf("nginx Dockerfile missing its FROM line or truncated")
	}
	frontends := 0
	for _, m := range nginx.Materials {
		if m.Frontend {
			frontends++
			if m.Ref != "tianon/buildkit:0.16" || m.Platform == "" {
				t.Errorf("nginx frontend = %+v", m)
			}
		}
	}
	if frontends != 1 {
		t.Errorf("nginx has %d frontend materials, want 1 (listed twice upstream): %+v", frontends, nginx.Materials)
	}

	df := parse(fixtures[1].name, fixtures[1].digest)
	if df.SourceRef != "468f8d000bafc7ba010fd1ed3b18abf0207a0747" || df.SourcePath != "frontend/dockerfile/cmd/dockerfile-frontend/Dockerfile" || df.PredicateType != PredicateSLSAv1 {
		t.Errorf("docker/dockerfile source = %q %q", df.SourceRef, df.SourcePath)
	}

	min := parse(fixtures[3].name, fixtures[3].digest)
	if min.Dockerfile != "" || min.SourceRepository != "" || len(min.Materials) == 0 {
		t.Errorf("goreleaser (min mode, local context, no vcs) = %+v", min)
	}

	ha := parse(fixtures[5].name, fixtures[5].digest)
	if ha.SourceRepository != "https://github.com/home-assistant/core" || ha.SourceRef != "74cf5a49c63ed8d4d87717844bf14f79c28c9cea" || !strings.Contains(ha.Dockerfile, "FROM ${BUILD_FROM}") {
		t.Errorf("home-assistant source from vcs = %q %q", ha.SourceRepository, ha.SourceRef)
	}
	for _, m := range ha.Materials {
		if m.Frontend != (m.Ref == "docker/dockerfile") {
			t.Errorf("home-assistant material %+v: frontend matched by digest only", m)
		}
	}
}

func TestParse_States(t *testing.T) {
	cases := []struct {
		name string
		stmt string
		want State
	}{
		{"not json", "{", StateMalformed},
		{"no predicate", `{"predicateType":"https://slsa.dev/provenance/v1"}`, StateMalformed},
		{"wrong predicate shape", `{"predicateType":"https://slsa.dev/provenance/v0.2","predicate":[]}`, StateMalformed},
		{"sbom", `{"predicateType":"https://spdx.dev/Document","predicate":{}}`, StateUnsupported},
		{"too large", `{"x":"` + strings.Repeat("a", MaxStatementBytes) + `"}`, StateTooLarge},
		{"empty v1", `{"predicateType":"https://slsa.dev/provenance/v1","predicate":{}}`, StateFetched},
	}
	for _, tc := range cases {
		if _, got, err := Parse([]byte(tc.stmt), "sha256:abc"); got != tc.want || (got == StateFetched) != (err == nil) {
			t.Errorf("%s: Parse = %s, %v; want %s", tc.name, got, err, tc.want)
		}
	}
}

func TestParse_SanitisesUpstreamText(t *testing.T) {
	dockerfile := "FROM alpine\x00\nRUN echo hi\r\n# " + string(rune(0x202e)) + "evil\xff\n"
	stmt := `{"predicateType":"https://slsa.dev/provenance/v1","predicate":{
"buildDefinition":{"externalParameters":{"configSource":{"uri":"https://user:token@github.com/acme/app.git?x=1#main:sub","path":"Dockerfile"}},
 "resolvedDependencies":[{"uri":"pkg:docker/alpine@3.23?platform=linux%2Famd64","digest":{"sha256":"NOTHEX"}},{"uri":"pkg:docker/@"}]},
"runDetails":{"builder":{"id":"b"},"metadata":{"buildkit_metadata":{"source":{"infos":[
 {"filename":"Dockerfile","language":"Dockerfile","data":"` + base64.StdEncoding.EncodeToString([]byte(dockerfile)) + `"}]}}}}}}`
	att, state, err := Parse([]byte(stmt), "")
	if err != nil || state != StateFetched {
		t.Fatalf("Parse = %s, %v", state, err)
	}
	if att.SourceRepository != "https://github.com/acme/app" || att.SourceRef != "main" || att.SourcePath != "sub/Dockerfile" {
		t.Errorf("source = %q %q %q; credentials and query must be stripped", att.SourceRepository, att.SourceRef, att.SourcePath)
	}
	if strings.ContainsAny(att.Dockerfile, "\x00\r"+string(rune(0x202e))) || !utf8.ValidString(att.Dockerfile) || !strings.HasPrefix(att.Dockerfile, "FROM alpine\nRUN echo hi\n") {
		t.Errorf("Dockerfile = %q", att.Dockerfile)
	}
	if len(att.Materials) != 1 || att.Materials[0] != (Material{Ref: "alpine:3.23", Platform: "linux/amd64"}) {
		t.Errorf("materials = %+v; a malformed digest is dropped and an empty name skipped", att.Materials)
	}
}

func TestParse_TruncatesDockerfile(t *testing.T) {
	text := strings.Repeat("é", MaxDockerfileBytes)
	stmt := `{"predicateType":"https://slsa.dev/provenance/v1","predicate":{"runDetails":{"metadata":{"buildkit_metadata":{"source":{"infos":[
{"filename":"Dockerfile","language":"Dockerfile","data":"` + base64.StdEncoding.EncodeToString([]byte(text)) + `"}]}}}}}}`
	att, _, err := Parse([]byte(stmt), "")
	if err != nil {
		t.Fatal(err)
	}
	if !att.DockerfileTruncated || len(att.Dockerfile) > MaxDockerfileBytes || !utf8.ValidString(att.Dockerfile) {
		t.Fatalf("Dockerfile %d bytes, truncated %v, valid %v", len(att.Dockerfile), att.DockerfileTruncated, utf8.ValidString(att.Dockerfile))
	}
}

func FuzzParse(f *testing.F) {
	for _, fx := range fixtures {
		if stmt, err := os.ReadFile(filepath.Join("testdata", fx.name+".json")); err == nil {
			f.Add(stmt)
		}
	}
	f.Add([]byte(`{"predicateType":"https://slsa.dev/provenance/v0.2","predicate":{"materials":[{"uri":"pkg:docker/%zz"}]}}`))
	f.Fuzz(func(t *testing.T, stmt []byte) {
		att, state, err := Parse(stmt, "sha256:5cb45c65713151f856f6b64f6a9b6a96b74d6a10709a7aa18919a444fd00bffa")
		if (state == StateFetched) != (err == nil) {
			t.Fatalf("state %s with err %v", state, err)
		}
		texts := []string{att.PredicateType, att.BuilderID, att.SourceRepository, att.SourceRef, att.SourcePath, att.Dockerfile}
		for _, m := range att.Materials {
			texts = append(texts, m.Ref, m.Digest, m.Platform)
		}
		for _, s := range texts {
			if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
				t.Fatalf("unsanitised text %q", s)
			}
		}
		if len(att.Dockerfile) > MaxDockerfileBytes || len(att.Materials) > maxMaterials {
			t.Fatalf("caps exceeded: Dockerfile %d bytes, %d materials", len(att.Dockerfile), len(att.Materials))
		}
	})
}
