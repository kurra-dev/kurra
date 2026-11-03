package registry

import "context"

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

// ListingDigestAdapter is a DigestAdapter whose metadata document also says
// which files exist. A file the document does not list is refused instead of
// being fetched without a digest.
type ListingDigestAdapter interface {
	DigestAdapter
	// ListedDigests is ExpectedDigests plus whether body lists art at all.
	ListedDigests(art Artifact, body []byte) (sha256Hex, sha512Hex string, listed bool)
}

// DigestLookupAdapter is implemented by adapters whose registry publishes a
// package's digest where the request alone cannot name the document: NuGet's
// hash is in a catalog entry that a registration page links to, a second hop
// that has to be read to be found. It does the lookup itself, with the
// credential and rate limit of the request (the cache gateway calls it through
// CallUpstream), and is otherwise used like DigestAdapter: the bytes fetched
// next are held to the digest before they are stored.
type DigestLookupAdapter interface {
	Adapter
	// LooksUpDigest says whether art is a package file that has a digest to
	// look up, without I/O.
	LooksUpDigest(art Artifact) bool
	// LookupDigests reads art's digests from the registry. Either may be empty,
	// both when the registry states none (a feed without the document, a hash
	// in an algorithm the cache does not verify, or no entry for the version):
	// the file is then fetched without one. An error is a lookup that could
	// not be made, and fails the fetch, as for a DigestAdapter.
	LookupDigests(ctx context.Context, art Artifact, cred *Credential) (sha256Hex, sha512Hex string, err error)
}

// ClientVerifier is implemented by adapters whose clients check a file they
// download against a digest they already hold, one that did not come from the
// file's own bytes: an OCI blob's digest, an npm packument's integrity. The
// cache may stream such a file to them while it is still being fetched, since
// a check of kurra's own that fails at the end cuts the stream short, and the
// client would refuse those bytes anyway. A checksum a client only warns about
// does not count.
type ClientVerifier interface {
	Adapter
	// ClientVerifies reports whether the client checks art's bytes. art is as
	// the fill holds it, with the digest its registry's metadata states
	// already looked up.
	ClientVerifies(art Artifact) bool
}

// SelfThrottledLookup marks a DigestLookupAdapter whose lookup reads through
// the cache gateway itself (apt's repository files are fetched by a source the
// mirror binds to the adapter), so every read is already credentialed, rate
// limited and backed off. The cache then calls LookupDigests as it is, with no
// credential, instead of wrapping it in another upstream call.
type SelfThrottledLookup interface {
	DigestLookupAdapter
	LookupThrottlesItself()
}
