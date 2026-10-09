package registry

// DigestAdapter is implemented by adapters whose registry publishes the
// digest of each artifact in its metadata (npm's dist.integrity). The cache
// gateway uses it to hold bytes fetched from the upstream to that digest
// before storing them, for artifacts whose request does not carry one.
// An adapter that does not implement it is not checked beyond whatever
// ExpectedSHA256/ExpectedSHA512 the request itself set.
type DigestAdapter interface {
	Adapter
	// DigestMetadata names the metadata document that states art's digest,
	// without I/O. ok is false when art is not a package file (a metadata
	// request, say), which has no digest.
	DigestMetadata(art Artifact) (metadata Artifact, ok bool)
	// ExpectedDigests reads art's digests out of body, the document
	// DigestMetadata named. Either may be empty, both when the document
	// states none usable (a digest in an algorithm the cache does not
	// verify, or no entry for art's version).
	ExpectedDigests(art Artifact, body []byte) (sha256Hex, sha512Hex string)
}
