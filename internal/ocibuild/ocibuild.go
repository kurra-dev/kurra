// Package ocibuild records what a platform image pulled through a Docker
// mirror says about its own build: the OCI annotations on the image and its
// index, and the BuildKit SLSA provenance in the attestation manifest the
// index lists. The upstream reports all of it; none of it is verified, and it
// is called build info so it is not confused with a verified build
// attestation (a keyless cosign signature).
//
// Rows are tenant-scoped and keyed by the mirror registry, the repository
// and the platform manifest digest.
package ocibuild

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kurra-dev/kurra/internal/ociimage"
)

// State is where reading a platform image's provenance stands.
type State string

const (
	// StatePending is a row whose provenance has not been read yet.
	StatePending State = "pending"
	// StateFetched is a provenance statement read and parsed.
	StateFetched State = "fetched"
	// StateNone is an image whose index lists no attestation manifest for it,
	// or an attestation manifest with no SLSA provenance.
	StateNone State = "none"
	// StateNotCached is an attestation the mirror may only read from the
	// cache, and no client has pulled it yet. The next pull asks again.
	StateNotCached State = "not_cached"
	// StateUnlinked is an index recorded before kurra kept the link from an
	// attestation manifest to the image it describes.
	StateUnlinked State = "unlinked"
	// StateUnsupported is a provenance predicate type kurra does not read.
	StateUnsupported State = "unsupported"
	// StateTooLarge is a statement over the size cap.
	StateTooLarge State = "too_large"
	// StateMalformed is a statement that does not parse.
	StateMalformed State = "malformed"
	// StateError is a read that failed on its last attempt.
	StateError State = "error"
	// StateSkipped is a mirror whose setting says not to read provenance.
	StateSkipped State = "skipped"
)

// Annotation keys read from an index, its descriptors and a platform
// manifest.
const (
	AnnotationBaseName   = "org.opencontainers.image.base.name"
	AnnotationBaseDigest = "org.opencontainers.image.base.digest"
	AnnotationSource     = "org.opencontainers.image.source"
	AnnotationRevision   = "org.opencontainers.image.revision"
)

// The index descriptor annotations BuildKit links an attestation manifest
// to the platform manifest it describes with.
const (
	AnnotationReferenceType   = "vnd.docker.reference.type"
	AnnotationReferenceDigest = "vnd.docker.reference.digest"
	ReferenceTypeAttestation  = "attestation-manifest"
)

// Media types a platform image's manifest is told apart by.
const (
	MediaTypeOCIConfig    = "application/vnd.oci.image.config.v1+json"
	MediaTypeDockerConfig = "application/vnd.docker.container.image.v1+json"
	MediaTypeInToto       = "application/vnd.in-toto+json"
)

// ParserVersion is the provenance parser's version. Raising it reads every
// image's provenance again the next time it is pulled.
const ParserVersion = 1

// Caps on upstream-controlled annotation values, in bytes.
const (
	maxRefBytes      = 512
	maxSourceBytes   = 2048
	maxRevisionBytes = 256
)

// Key names one platform image.
type Key struct {
	TenantID   string
	RegistryID string
	Name       string
	// Digest is the platform manifest's digest.
	Digest string
}

// Annotations are the build annotations of one platform image, sanitised.
type Annotations struct {
	BaseName   string
	BaseDigest string
	Source     string
	Revision   string
}

// AnnotationsFrom reads the build annotations out of an OCI annotations map.
// Values are capped and stripped of control characters; a base digest that
// is not a well-formed sha256 digest is dropped.
func AnnotationsFrom(m map[string]string) Annotations {
	a := Annotations{
		BaseName:   clean(m[AnnotationBaseName], maxRefBytes),
		BaseDigest: clean(m[AnnotationBaseDigest], maxRefBytes),
		Source:     clean(m[AnnotationSource], maxSourceBytes),
		Revision:   clean(m[AnnotationRevision], maxRevisionBytes),
	}
	if !ociimage.ValidDigest(a.BaseDigest) {
		a.BaseDigest = ""
	}
	return a
}

// Overlay returns a with every field over set in over replaced: over is the
// more specific source (a platform manifest over its index descriptor, a
// descriptor over the index).
func (a Annotations) Overlay(over Annotations) Annotations {
	if over.BaseName != "" {
		a.BaseName = over.BaseName
	}
	if over.BaseDigest != "" {
		a.BaseDigest = over.BaseDigest
	}
	if over.Source != "" {
		a.Source = over.Source
	}
	if over.Revision != "" {
		a.Revision = over.Revision
	}
	return a
}

// IsZero reports whether no annotation is set.
func (a Annotations) IsZero() bool { return a == Annotations{} }

// Material is one input the build pulled in, as the provenance lists it.
type Material struct {
	Ref      string `json:"ref"`
	Digest   string `json:"digest,omitempty"`
	Platform string `json:"platform,omitempty"`
	// Frontend marks the BuildKit frontend image (the Dockerfile syntax).
	Frontend bool `json:"frontend,omitempty"`
}

// Attestation is what kurra reads out of one SLSA provenance statement.
type Attestation struct {
	// ManifestDigest is the attestation manifest's digest.
	ManifestDigest string
	// StatementDigest is the provenance layer's digest.
	StatementDigest  string
	PredicateType    string
	BuilderID        string
	SourceRepository string
	SourceRef        string
	SourcePath       string
	Materials        []Material
	// Dockerfile is the embedded Dockerfile text, empty when the provenance
	// carries none.
	Dockerfile          string
	DockerfileTruncated bool
	// SubjectMatches reports whether the statement names the platform
	// manifest's digest as a subject.
	SubjectMatches bool
}

// Record is one platform image's build info.
type Record struct {
	Key
	State  State
	Reason string
	Ann    Annotations
	// Att is set when State is StateFetched.
	Att *Attestation
	// AttestationDigest and StatementDigest are what the last read that got
	// that far found, kept when the row is requested again, so a new parser
	// can read the statement from the cache without the attestation manifest.
	AttestationDigest string
	StatementDigest   string
	Attempts          int
	ParserVersion     int
	RequestedAt       time.Time
	CheckedAt         time.Time
}

// Link is how a platform image's attestation manifest was found.
type Link struct {
	// AttestationDigest is the attestation manifest's digest, empty when
	// none was found.
	AttestationDigest string
	// ParentSeen reports whether an index listing the image is recorded.
	ParentSeen bool
	// Unlinked reports a recorded index that lists attestation manifests
	// without saying which image each describes.
	Unlinked bool
}

// Store keeps build info.
type Store interface {
	// NoteAnnotations records the annotations an index gives each of its
	// children. It fills only annotations a row does not hold yet, since a
	// platform manifest's own annotations are more specific, and never marks
	// a row requested.
	NoteAnnotations(ctx context.Context, tenantID, registryID, name string, children map[string]Annotations) error
	// Request records a pull of the platform image k with its own
	// annotations, which win over the index's. enqueue reports whether the
	// image's provenance should be read now: the row was never requested or
	// was skipped, a pending request went stale, a read that found it not
	// cached or failed is old enough to try again, or the row was read by an
	// older parser.
	Request(ctx context.Context, k Key, ann Annotations, parserVersion int) (enqueue bool, err error)
	// Get returns k's row; found is false when there is none.
	Get(ctx context.Context, k Key) (rec Record, found bool, err error)
	// List returns the tenant's rows for one platform image, one per mirror
	// it was pulled through, ordered by registry id.
	List(ctx context.Context, tenantID, name, digest string) ([]Record, error)
	// AttestationFor finds k's attestation manifest in the indexes recorded
	// for its repository.
	AttestationFor(ctx context.Context, k Key) (Link, error)
	// Save records the outcome of reading k's provenance, keeping the
	// annotations it holds.
	Save(ctx context.Context, rec Record) error
	// ForgetRegistry deletes every row of a purged registry.
	ForgetRegistry(ctx context.Context, tenantID, registryID string) error
}

// clean drops control and bidirectional-override characters (and NUL, which
// PostgreSQL rejects), replaces invalid UTF-8, trims, and cuts s to limit
// bytes on a rune boundary.
func clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || isBidiOverride(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}

func isBidiOverride(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}
