package ocibuild

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Predicate types Parse reads.
const (
	PredicateSLSAv02 = "https://slsa.dev/provenance/v0.2"
	PredicateSLSAv1  = "https://slsa.dev/provenance/v1"
)

// Caps on a statement and what is kept from it, in bytes or entries.
const (
	// MaxStatementBytes is the largest statement read; real ones are under
	// 100 KiB.
	MaxStatementBytes = 8 << 20
	// MaxDockerfileBytes is how much Dockerfile text is kept.
	MaxDockerfileBytes = 256 << 10
	maxMaterials       = 256
	maxBuilderBytes    = 512
)

type statement struct {
	PredicateType string `json:"predicateType"`
	Subject       []struct {
		Digest struct {
			SHA256 string `json:"sha256"`
		} `json:"digest"`
	} `json:"subject"`
	Predicate json.RawMessage `json:"predicate"`
}

type configSource struct {
	URI        string `json:"uri"`
	EntryPoint string `json:"entryPoint"`
	Path       string `json:"path"`
	Digest     struct {
		SHA1 string `json:"sha1"`
	} `json:"digest"`
}

type material struct {
	URI    string `json:"uri"`
	Digest struct {
		SHA256 string `json:"sha256"`
		SHA1   string `json:"sha1"`
	} `json:"digest"`
}

type buildkitMetadata struct {
	VCS struct {
		Source   string `json:"source"`
		Revision string `json:"revision"`
	} `json:"vcs"`
	Source struct {
		Infos []struct {
			Filename string `json:"filename"`
			Language string `json:"language"`
			Data     string `json:"data"`
		} `json:"infos"`
	} `json:"source"`
}

type predicateV02 struct {
	Builder struct {
		ID string `json:"id"`
	} `json:"builder"`
	Invocation struct {
		ConfigSource configSource `json:"configSource"`
		Parameters   struct {
			Args map[string]string `json:"args"`
		} `json:"parameters"`
	} `json:"invocation"`
	Materials []material `json:"materials"`
	Metadata  struct {
		BuildKit buildkitMetadata `json:"https://mobyproject.org/buildkit@v1#metadata"`
	} `json:"metadata"`
}

type predicateV1 struct {
	BuildDefinition struct {
		ExternalParameters struct {
			ConfigSource configSource `json:"configSource"`
			Request      struct {
				Args map[string]string `json:"args"`
			} `json:"request"`
		} `json:"externalParameters"`
		ResolvedDependencies []material `json:"resolvedDependencies"`
	} `json:"buildDefinition"`
	RunDetails struct {
		Builder struct {
			ID string `json:"id"`
		} `json:"builder"`
		Metadata struct {
			BuildKit buildkitMetadata `json:"buildkit_metadata"`
		} `json:"metadata"`
	} `json:"runDetails"`
}

// Parse reads a BuildKit SLSA provenance statement (a bare in-toto
// statement, v0.2 or v1 predicate) describing the platform manifest digest.
// It returns StateFetched and the attestation, or the state that says why
// not with an error giving the reason. It is pure, and everything it returns
// is capped and sanitised. The caller sets the attestation's manifest and
// statement digests.
func Parse(stmt []byte, digest string) (Attestation, State, error) {
	if len(stmt) > MaxStatementBytes {
		return Attestation{}, StateTooLarge, fmt.Errorf("statement is %d bytes, over the %d byte cap", len(stmt), MaxStatementBytes)
	}
	var s statement
	if err := json.Unmarshal(stmt, &s); err != nil {
		return Attestation{}, StateMalformed, fmt.Errorf("statement: %w", err)
	}
	att := Attestation{PredicateType: s.PredicateType}
	want := strings.TrimPrefix(digest, "sha256:")
	for _, sub := range s.Subject {
		if want != "" && sub.Digest.SHA256 == want {
			att.SubjectMatches = true
			break
		}
	}

	var (
		cs        configSource
		args      map[string]string
		materials []material
		bk        buildkitMetadata
	)
	switch s.PredicateType {
	case PredicateSLSAv02:
		var p predicateV02
		if err := unmarshalPredicate(s.Predicate, &p); err != nil {
			return Attestation{}, StateMalformed, err
		}
		att.BuilderID = p.Builder.ID
		cs, args, materials, bk = p.Invocation.ConfigSource, p.Invocation.Parameters.Args, p.Materials, p.Metadata.BuildKit
		// v0.2 names the Dockerfile in entryPoint; v1 gives its path.
		cs.Path = cs.EntryPoint
	case PredicateSLSAv1:
		var p predicateV1
		if err := unmarshalPredicate(s.Predicate, &p); err != nil {
			return Attestation{}, StateMalformed, err
		}
		ext := p.BuildDefinition.ExternalParameters
		att.BuilderID = p.RunDetails.Builder.ID
		cs, args, materials, bk = ext.ConfigSource, ext.Request.Args, p.BuildDefinition.ResolvedDependencies, p.RunDetails.Metadata.BuildKit
	default:
		return Attestation{}, StateUnsupported, fmt.Errorf("predicate type %q is not SLSA provenance", clean(s.PredicateType, maxRefBytes))
	}

	att.PredicateType = clean(att.PredicateType, maxRefBytes)
	att.BuilderID = clean(att.BuilderID, maxBuilderBytes)
	att.SourceRepository, att.SourceRef, att.SourcePath = source(cs, bk)
	att.Materials = materialsFrom(materials, frontendRef(args))
	att.Dockerfile, att.DockerfileTruncated = dockerfile(bk, path.Base(att.SourcePath))
	return att, StateFetched, nil
}

func unmarshalPredicate(raw json.RawMessage, v any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return errors.New("statement has no predicate")
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("predicate: %w", err)
	}
	return nil
}

// source is where the build came from: the git context's URI for a build
// from a git URL (repo.git#ref[:subdir]), else the VCS metadata BuildKit
// records for a local context. ref is a commit when one is known.
func source(cs configSource, bk buildkitMetadata) (repo, ref, file string) {
	subdir := ""
	if cs.URI != "" {
		u, fragment, _ := strings.Cut(cs.URI, "#")
		ref, subdir, _ = strings.Cut(fragment, ":")
		repo = repoURL(u)
		if isHex(cs.Digest.SHA1, 40) {
			ref = cs.Digest.SHA1
		}
	} else {
		repo, ref = repoURL(bk.VCS.Source), bk.VCS.Revision
	}
	if cs.Path != "" {
		file = path.Join(subdir, cs.Path)
	} else if subdir != "" {
		file = path.Clean(subdir)
	}
	if repo == "" {
		ref = ""
	}
	return repo, clean(ref, maxRevisionBytes), clean(strings.TrimPrefix(file, "/"), maxRefBytes)
}

// repoURL strips credentials, query, fragment and a trailing .git from a
// repository URL.
func repoURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" && u.Host != "" {
		u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
		raw = u.String()
	} else if at := strings.Index(raw, "@"); at >= 0 && !strings.Contains(raw[:at], "/") {
		// scp-like git@host:path
		raw = raw[at+1:]
	}
	raw, _, _ = strings.Cut(raw, "?")
	raw, _, _ = strings.Cut(raw, "#")
	return clean(strings.TrimSuffix(raw, ".git"), maxSourceBytes)
}

// frontend is the BuildKit frontend image a build ran, as its args name it.
type frontend struct{ ref, digest string }

func frontendRef(args map[string]string) frontend {
	raw := args["source"]
	if raw == "" {
		raw = args["cmdline"]
	}
	if raw == "" {
		raw = args["build-arg:BUILDKIT_SYNTAX"]
	}
	if raw == "" {
		return frontend{}
	}
	ref, digest, _ := strings.Cut(raw, "@")
	return frontend{ref: normalImageRef(ref), digest: digest}
}

func (f frontend) matches(m Material) bool {
	if f.digest != "" && m.Digest == f.digest {
		return true
	}
	return f.ref != "" && normalImageRef(m.Ref) == f.ref
}

// normalImageRef drops the Docker Hub host and library/ namespace, which
// BuildKit omits from material purls.
func normalImageRef(ref string) string {
	ref = strings.TrimPrefix(ref, "docker.io/")
	return strings.TrimPrefix(ref, "library/")
}

func materialsFrom(in []material, fe frontend) []Material {
	out := make([]Material, 0, min(len(in), maxMaterials))
	seen := make(map[Material]bool, len(in))
	for _, raw := range in {
		if len(out) == maxMaterials {
			break
		}
		m, ok := parseMaterial(raw)
		if !ok {
			continue
		}
		m.Frontend = fe.matches(m)
		if seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	// BuildKit lists the frontend both with and without its platform.
	kept := out[:0]
	for _, m := range out {
		if m.Platform == "" && hasPlatformTwin(out, m) {
			continue
		}
		kept = append(kept, m)
	}
	return kept
}

func hasPlatformTwin(ms []Material, m Material) bool {
	for _, o := range ms {
		if o.Platform != "" && o.Ref == m.Ref && o.Digest == m.Digest {
			return true
		}
	}
	return false
}

// parseMaterial reads a material: a pkg:docker purl
// (pkg:docker/<name>@<version>?digest=…&platform=…) or another URI, such as
// a git context.
func parseMaterial(raw material) (Material, bool) {
	var m Material
	uri := strings.TrimSpace(raw.URI)
	if rest, ok := strings.CutPrefix(uri, "pkg:docker/"); ok {
		rest, query, _ := strings.Cut(rest, "?")
		name, version, _ := strings.Cut(rest, "@")
		name, err := url.PathUnescape(name)
		if err != nil || name == "" {
			return Material{}, false
		}
		version, err = url.PathUnescape(version)
		if err != nil {
			return Material{}, false
		}
		m.Ref = name
		if version != "" {
			m.Ref += ":" + version
		}
		q, _ := url.ParseQuery(query)
		m.Platform = clean(q.Get("platform"), maxRevisionBytes)
		if d := q.Get("digest"); isSHA256Digest(d) {
			m.Digest = d
		}
	} else {
		m.Ref = repoURL(uri)
		if isHex(raw.Digest.SHA1, 40) {
			m.Digest = "sha1:" + raw.Digest.SHA1
		}
	}
	if isHex(raw.Digest.SHA256, 64) {
		m.Digest = "sha256:" + raw.Digest.SHA256
	}
	m.Ref = clean(m.Ref, maxRefBytes)
	return m, m.Ref != ""
}

// dockerfile is the Dockerfile text BuildKit embedded, preferring the one
// named like the source path. truncated reports it was cut to
// MaxDockerfileBytes.
func dockerfile(bk buildkitMetadata, name string) (text string, truncated bool) {
	infos := bk.Source.Infos
	pick := -1
	for i, info := range infos {
		if info.Language != "Dockerfile" {
			continue
		}
		if pick < 0 || path.Base(info.Filename) == name {
			pick = i
		}
		if path.Base(info.Filename) == name {
			break
		}
	}
	if pick < 0 {
		return "", false
	}
	data := infos[pick].Data
	// Decode no more than the cap needs.
	if limit := base64.StdEncoding.EncodedLen(MaxDockerfileBytes + utf8.UTFMax); len(data) > limit {
		data, truncated = data[:limit], true
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return "", false
	}
	return cleanText(raw, MaxDockerfileBytes, truncated)
}

// cleanText keeps tabs and line breaks, drops other control and
// bidirectional-override characters, replaces invalid UTF-8, and cuts to
// limit bytes on a rune boundary.
func cleanText(raw []byte, limit int, truncated bool) (string, bool) {
	s := strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n':
			return r
		case unicode.IsControl(r), isBidiOverride(r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(string(raw), string(utf8.RuneError)))
	if len(s) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s, truncated = s[:cut], true
	}
	return s, truncated
}

func isSHA256Digest(d string) bool {
	hexPart, ok := strings.CutPrefix(d, "sha256:")
	return ok && isHex(hexPart, 64)
}

func isHex(s string, n int) bool {
	if len(s) != n || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
