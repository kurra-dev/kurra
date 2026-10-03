package ociregistry

import (
	"regexp"
	"strings"
)

// Grammar from the OCI Distribution Spec and the image spec's digest rules:
// https://github.com/opencontainers/distribution-spec/blob/main/spec.md
var (
	namePattern   = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*$`)
	tagPattern    = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)
	digestPattern = regexp.MustCompile(`^[a-z0-9]+(?:[+._-][a-z0-9]+)*:[a-zA-Z0-9=_-]+$`)
	sha256Pattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// MaxNameLength is the longest repository name the spec allows.
const MaxNameLength = 255

// ValidName reports whether name is a legal repository name.
func ValidName(name string) bool {
	return len(name) <= MaxNameLength && namePattern.MatchString(name)
}

// ValidTag reports whether tag is a legal tag.
func ValidTag(tag string) bool { return tagPattern.MatchString(tag) }

// ValidDigestSyntax reports whether s has the shape of any digest, whether or
// not kurra supports its algorithm.
func ValidDigestSyntax(s string) bool { return digestPattern.MatchString(s) }

// ValidDigest reports whether s is a sha256 digest, the only algorithm kurra
// stores.
func ValidDigest(s string) bool { return sha256Pattern.MatchString(s) }

// IsDigest reports whether a manifest reference is a digest rather than a tag.
func IsDigest(ref string) bool { return strings.Contains(ref, ":") }

// emptyBlobDigest and emptyBlobSize identify the two-byte "{}" blob that
// artifact manifests use as their empty config.
const (
	emptyBlobDigest = "sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a"
	emptyBlobSize   = 2
)
