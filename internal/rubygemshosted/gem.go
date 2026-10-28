package rubygemshosted

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/kurra-dev/kurra/internal/rubygemspackage"
)

const (
	// maxMetadataBytes bounds metadata.gz once decompressed: a gemspec with a
	// file list of a large gem is a few hundred KiB.
	maxMetadataBytes = 4 << 20
	// maxChecksumsBytes bounds checksums.yaml.gz once decompressed.
	maxChecksumsBytes = 1 << 20
)

const (
	metadataEntry  = "metadata.gz"
	dataEntry      = "data.tar.gz"
	checksumsEntry = "checksums.yaml.gz"
)

// gemFile is what a pushed .gem says about itself.
type gemFile struct {
	name    string
	version rubygemspackage.Version
}

// readGem validates a .gem and reads the gem's name, version, platform and
// runtime dependencies from its own metadata. A .gem is an uncompressed tar of
// metadata.gz (the gemspec as YAML), data.tar.gz (the files) and
// checksums.yaml.gz (their SHA256 and SHA512). Nothing is extracted. The
// bytes of metadata.gz and data.tar.gz are hashed as they are read and, when
// the gem carries checksums, must match them; a gem without checksums.yaml.gz
// is accepted, as older gems have none. https://guides.rubygems.org/specification-reference/
func readGem(r io.Reader) (gemFile, error) {
	var (
		metadata []byte
		sums     = map[string]*entrySums{}
		checks   map[string]map[string]string
		seen     = map[string]bool{}
	)
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return gemFile{}, fmt.Errorf("the file is not a tar archive: %w", err)
		}
		// RubyGems reads only plain ustar headers: a PAX or GNU extension
		// would let archive/tar name an entry differently from the installer.
		if hdr.Typeflag != tar.TypeReg || hdr.Format != tar.FormatUSTAR || len(hdr.PAXRecords) > 0 {
			return gemFile{}, fmt.Errorf("entry %q in gem is not a plain file", hdr.Name)
		}
		switch hdr.Name {
		case metadataEntry, dataEntry, checksumsEntry:
		case metadataEntry + ".sig", dataEntry + ".sig", checksumsEntry + ".sig":
			// A signed gem carries detached signatures of the three members.
			// kurra does not use them, but they are legitimate top-level
			// entries; skip without reading.
			continue
		default:
			// Any other top-level entry is refused rather than skipped: a
			// plain uncompressed `metadata`/`data.tar`, which RubyGems and
			// Bundler load in preference to metadata.gz, would otherwise give
			// kurra one identity and installers another.
			return gemFile{}, fmt.Errorf("unexpected entry %q in gem", hdr.Name)
		}
		if seen[hdr.Name] {
			return gemFile{}, fmt.Errorf("%s appears twice", hdr.Name)
		}
		seen[hdr.Name] = true

		switch hdr.Name {
		case metadataEntry:
			s := newEntrySums()
			sums[hdr.Name] = s
			metadata, err = readGzipped(io.TeeReader(tr, s), maxMetadataBytes)
			if err != nil {
				return gemFile{}, fmt.Errorf("metadata.gz: %w", err)
			}
			if _, err := io.Copy(io.Discard, io.TeeReader(tr, s)); err != nil {
				return gemFile{}, fmt.Errorf("read metadata.gz: %w", err)
			}
		case dataEntry:
			s := newEntrySums()
			sums[hdr.Name] = s
			tee := io.TeeReader(tr, s)
			zr, err := gzip.NewReader(tee)
			if err != nil {
				return gemFile{}, fmt.Errorf("data.tar.gz is not gzip: %w", err)
			}
			_ = zr.Close()
			if _, err := io.Copy(io.Discard, tee); err != nil {
				return gemFile{}, fmt.Errorf("read data.tar.gz: %w", err)
			}
		case checksumsEntry:
			raw, err := readGzipped(tr, maxChecksumsBytes)
			if err != nil {
				return gemFile{}, fmt.Errorf("checksums.yaml.gz: %w", err)
			}
			if err := yaml.Unmarshal(raw, &checks); err != nil {
				return gemFile{}, fmt.Errorf("checksums.yaml.gz: %w", err)
			}
		}
	}
	if !seen[metadataEntry] || !seen[dataEntry] {
		return gemFile{}, errors.New("missing metadata.gz or data.tar.gz")
	}
	if err := verifyChecksums(checks, sums); err != nil {
		return gemFile{}, err
	}
	return parseSpec(metadata)
}

// readGzipped gunzips r, which must hold one gzip member of at most limit
// decompressed bytes and nothing after it: Ruby's reader stops at the end of
// the first member, compress/gzip would carry on into the next.
func readGzipped(r io.Reader, limit int64) ([]byte, error) {
	br := bufio.NewReader(r)
	zr, err := gzip.NewReader(br)
	if err != nil {
		return nil, fmt.Errorf("not gzip: %w", err)
	}
	defer func() { _ = zr.Close() }()
	zr.Multistream(false)
	data, err := io.ReadAll(io.LimitReader(zr, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("larger than %d bytes once decompressed", limit)
	}
	if _, err := br.Peek(1); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("more than one gzip member or trailing bytes")
	}
	return data, nil
}

// entrySums hashes one archive entry with the two algorithms a gem's
// checksums.yaml.gz uses.
type entrySums struct {
	sha256, sha512 hash.Hash
}

func newEntrySums() *entrySums {
	return &entrySums{sha256: sha256.New(), sha512: sha512.New()}
}

func (s *entrySums) Write(p []byte) (int, error) {
	s.sha256.Write(p)
	s.sha512.Write(p)
	return len(p), nil
}

func (s *entrySums) sum(algorithm string) string {
	switch algorithm {
	case "SHA256":
		return hex.EncodeToString(s.sha256.Sum(nil))
	case "SHA512":
		return hex.EncodeToString(s.sha512.Sum(nil))
	}
	return ""
}

// verifyChecksums compares the SHA256 and SHA512 checksums the gem lists for
// metadata.gz and data.tar.gz with the bytes that were read. A nil checks means
// the gem has no checksums.yaml.gz.
func verifyChecksums(checks map[string]map[string]string, sums map[string]*entrySums) error {
	for algorithm, files := range checks {
		for _, file := range []string{metadataEntry, dataEntry} {
			want, listed := files[file]
			got := sums[file].sum(algorithm)
			if !listed || got == "" {
				continue
			}
			if !strings.EqualFold(want, got) {
				return fmt.Errorf("checksums.yaml.gz: the %s of %s does not match its content", algorithm, file)
			}
		}
	}
	return nil
}

// gemSpec is the subset of a gem's metadata (a YAML-serialized
// Gem::Specification) kurra reads. yaml.v3, unlike goccy/go-yaml, tolerates
// Ruby's "!ruby/object:..." tags. Versions are read as the text of their
// scalar, so an unquoted 2.10 stays 2.10.
type gemSpec struct {
	Name     string    `yaml:"name"`
	Version  yaml.Node `yaml:"version"`
	Platform string    `yaml:"platform"`
	Deps     []struct {
		Name        string    `yaml:"name"`
		Requirement yaml.Node `yaml:"requirement"`
		Type        string    `yaml:"type"`
	} `yaml:"dependencies"`
	RubyVersion yaml.Node `yaml:"required_ruby_version"`
}

// parseSpec reads the gem's identity from its decompressed metadata.gz.
func parseSpec(metadata []byte) (gemFile, error) {
	var spec gemSpec
	if err := yaml.Unmarshal(metadata, &spec); err != nil {
		return gemFile{}, fmt.Errorf("the gem metadata is not valid: %w", err)
	}
	version := gemVersionText(&spec.Version)
	if spec.Name == "" || version == "" {
		return gemFile{}, errors.New("the gem metadata has no name or version")
	}
	v := rubygemspackage.Version{
		Version:     version,
		Platform:    rubygemspackage.NormalizePlatform(spec.Platform),
		RubyVersion: requirementText(&spec.RubyVersion),
	}
	if v.RubyVersion == ">= 0" {
		v.RubyVersion = ""
	}
	if v.RubyVersion != "" && !indexRequirement.MatchString(v.RubyVersion) {
		return gemFile{}, errors.New("the gem's required Ruby version is not valid")
	}
	for _, d := range spec.Deps {
		if d.Type != ":runtime" {
			continue
		}
		dep := rubygemspackage.Dependency{Name: d.Name, Requirements: requirementText(&d.Requirement)}
		// Both are written into the compact index's info document as they
		// are, so they must keep to its syntax.
		if rubygemspackage.ValidateName(dep.Name) != nil || !indexRequirement.MatchString(dep.Requirements) {
			return gemFile{}, fmt.Errorf("the gem has a dependency that is not valid: %q", dep.Name)
		}
		v.Dependencies = append(v.Dependencies, dep)
	}
	return gemFile{name: spec.Name, version: v}, nil
}

// indexRequirement is a requirement as the compact index writes it:
// constraints of an operator and a version, joined with "&".
var indexRequirement = regexp.MustCompile(`^(?:=|!=|>|<|>=|<=|~>) [0-9A-Za-z.\-]+(?:&(?:=|!=|>|<|>=|<=|~>) [0-9A-Za-z.\-]+)*$`)

// deref follows YAML aliases: Ruby's serializer writes an object it has
// already written as *id001.
func deref(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

// field returns the value of key in a YAML mapping node, or nil.
func field(n *yaml.Node, key string) *yaml.Node {
	n = deref(n)
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return deref(n.Content[i+1])
		}
	}
	return nil
}

// gemVersionText is the version of a Gem::Version node ({version: "1.0.0"}).
func gemVersionText(n *yaml.Node) string {
	v := field(n, "version")
	if v == nil || v.Kind != yaml.ScalarNode {
		return ""
	}
	return v.Value
}

// requirementText is a Gem::Requirement node ({requirements: [[">=", {version:
// "2.7"}], ...]}) in compact-index form: constraints joined with "&".
func requirementText(n *yaml.Node) string {
	reqs := field(n, "requirements")
	if reqs == nil || reqs.Kind != yaml.SequenceNode {
		return ""
	}
	var parts []string
	for _, r := range reqs.Content {
		r = deref(r)
		if r == nil || r.Kind != yaml.SequenceNode || len(r.Content) != 2 {
			continue
		}
		op := deref(r.Content[0])
		if op == nil || op.Kind != yaml.ScalarNode {
			continue
		}
		parts = append(parts, op.Value+" "+gemVersionText(r.Content[1]))
	}
	return strings.Join(parts, "&")
}
