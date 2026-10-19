package sigstoreverify

import (
	"testing"

	in_toto "github.com/in-toto/attestation/go/v1"
)

// namesSubject couples the name and the digest on ONE subject. Because
// WithArtifactDigest pools every subject's digest, a multi-subject statement
// could otherwise pair the wanted name with another subject's served digest.
// Regression guard for the 2026-10-19c security audit Finding 14.
func TestNamesSubject_CouplesNameAndDigestOnOneSubject(t *testing.T) {
	const served = "aabbcc"
	const other = "ddeeff"
	stmt := &in_toto.Statement{Subject: []*in_toto.ResourceDescriptor{
		{Name: "pkg:npm/wanted@1.0.0", Digest: map[string]string{"sha512": other}},
		{Name: "pkg:npm/other@1.0.0", Digest: map[string]string{"sha512": served}},
	}}

	// The exact splice: the wanted name is present, and the served digest is
	// present, but on different subjects — must not match.
	if namesSubject(stmt, "pkg:npm/wanted@1.0.0", "sha512", served) {
		t.Fatal("a split name/digest across two subjects was accepted")
	}
	// The same name with its own subject's digest matches.
	if !namesSubject(stmt, "pkg:npm/wanted@1.0.0", "sha512", other) {
		t.Fatal("the wanted name with its own subject's digest was rejected")
	}
	// A name not present at all never matches.
	if namesSubject(stmt, "pkg:npm/absent@1.0.0", "sha512", served) {
		t.Fatal("a name no subject carries was accepted")
	}
}

// A scoped npm purl is published with the "@" percent-encoded; the statement
// side is unescaped before comparison, so the unescaped expected form matches.
func TestNamesSubject_UnescapesScopedPurl(t *testing.T) {
	const d = "aabbcc"
	stmt := &in_toto.Statement{Subject: []*in_toto.ResourceDescriptor{
		{Name: "pkg:npm/%40scope/pkg@1.0.0", Digest: map[string]string{"sha512": d}},
	}}
	if !namesSubject(stmt, "pkg:npm/@scope/pkg@1.0.0", "sha512", d) {
		t.Fatal("a %40-escaped scoped purl did not match its unescaped expected form")
	}
}

// Digest comparison is case-insensitive on the hex but keyed by algorithm.
func TestNamesSubject_DigestKeyedByAlgorithm(t *testing.T) {
	stmt := &in_toto.Statement{Subject: []*in_toto.ResourceDescriptor{
		{Name: "n", Digest: map[string]string{"sha256": "AABBCC"}},
	}}
	if !namesSubject(stmt, "n", "sha256", "aabbcc") {
		t.Fatal("a case-different hex under the right algorithm did not match")
	}
	if namesSubject(stmt, "n", "sha512", "aabbcc") {
		t.Fatal("a digest under the wrong algorithm matched")
	}
}
