package ocibuild

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/ocimirror"
	"github.com/kurra-dev/kurra/internal/registry"
)

var (
	// ErrNoMirror is a key whose registry is gone, inactive or not a Docker
	// mirror.
	ErrNoMirror = errors.New("ocibuild: not an active Docker mirror")
	// ErrNotCached is a read from the cache only that missed.
	ErrNotCached = errors.New("ocibuild: not in the cache")
	// ErrNotFound is content the upstream says it does not have.
	ErrNotFound = errors.New("ocibuild: not found upstream")
)

// ThrottledError is an upstream read refused for now (rate limit, quota or
// backoff); the read is retried after RetryAfter.
type ThrottledError struct {
	Reason     string
	RetryAfter time.Duration
	Err        error
}

func (e *ThrottledError) Error() string {
	return fmt.Sprintf("ocibuild: upstream %s, retry after %s: %v", e.Reason, e.RetryAfter, e.Err)
}

func (e *ThrottledError) Unwrap() error { return e.Err }

// Source reads a mirror's content for the reader.
type Source interface {
	// Mirror resolves the mirror registry k names, ErrNoMirror when there is
	// no active Docker mirror by that id in k's tenant.
	Mirror(ctx context.Context, k Key) (ocimirror.Mirror, error)
	// Read returns the content at path ("manifests/<digest>" or
	// "blobs/<digest>") of k's repository: from the mirror's cache, or, when
	// fetch is set and the cache misses, from the upstream. It reads at most
	// limit bytes and fails beyond that. ErrNotCached on a miss without
	// fetch.
	Read(ctx context.Context, k Key, m ocimirror.Mirror, path string, limit int64, fetch bool) ([]byte, error)
}

// maxManifestBytes caps an attestation manifest; real ones are under 4 KiB.
const maxManifestBytes = 1 << 20

// Outcome is what one read found.
type Outcome struct {
	State  State
	Reason string
	Att    *Attestation
	// AttestationDigest and StatementDigest are what the read found, as far
	// as it got (see Record).
	AttestationDigest string
	StatementDigest   string
	// Wait reports an outcome that may change shortly: no index lists the
	// image yet, or a client is still pulling what a cache-only read missed.
	Wait bool
}

// Reader reads one platform image's provenance. It knows nothing of the job
// queue, so a caller can run it under its own deadline.
type Reader struct {
	Store  Store
	Source Source
}

// Read finds the image's attestation manifest through the indexes recorded
// for its repository, reads its SLSA provenance layer and parses it. prev is
// the image's row: when its last read found the statement the index still
// links, that statement is parsed again from the cache, with no attestation
// manifest and no upstream request. An error is a failure worth retrying;
// every other result is an Outcome.
func (r *Reader) Read(ctx context.Context, prev Record) (Outcome, error) {
	k := prev.Key
	m, err := r.Source.Mirror(ctx, k)
	if errors.Is(err, ErrNoMirror) {
		return Outcome{State: StateSkipped, Reason: "the registry is no longer an active Docker mirror"}, nil
	}
	if err != nil {
		return Outcome{}, err
	}
	mode := ModeOf(m)
	if mode == ModeOff {
		return Outcome{State: StateSkipped, Reason: "the mirror's build_info setting is off"}, nil
	}

	link, err := r.Store.AttestationFor(ctx, k)
	switch {
	case err != nil:
		return Outcome{}, err
	case !link.ParentSeen:
		return Outcome{State: StateNone, Reason: "no recorded index lists this image", Wait: true}, nil
	case link.Unlinked:
		return Outcome{State: StateUnlinked, Reason: "its index was recorded before kurra linked attestation manifests to the images they describe"}, nil
	case link.AttestationDigest == "":
		return Outcome{State: StateNone, Reason: "the index lists no attestation manifest for this image"}, nil
	}

	if prev.StatementDigest != "" && prev.AttestationDigest == link.AttestationDigest {
		stmt, _, err := r.read(ctx, k, m, "blobs/"+prev.StatementDigest, MaxStatementBytes, false, "statement")
		if err != nil {
			return Outcome{}, err
		}
		if stmt != nil {
			return parsed(stmt, k, link.AttestationDigest, prev.StatementDigest), nil
		}
		// Not in the cache any more, or not what it was: read it afresh.
	}

	fetch := mode == ModeFetch
	body, out, err := r.read(ctx, k, m, "manifests/"+link.AttestationDigest, maxManifestBytes, fetch, "manifest")
	if body == nil {
		out.AttestationDigest = link.AttestationDigest
		return out, err
	}
	layer, out, ok := provenanceLayer(body)
	if !ok {
		out.AttestationDigest = link.AttestationDigest
		return out, nil
	}
	stmt, out, err := r.read(ctx, k, m, "blobs/"+layer.Digest, MaxStatementBytes, fetch, "statement")
	if stmt == nil {
		out.AttestationDigest, out.StatementDigest = link.AttestationDigest, layer.Digest
		return out, err
	}
	return parsed(stmt, k, link.AttestationDigest, layer.Digest), nil
}

// parsed is the outcome of parsing the statement of an attestation manifest.
func parsed(stmt []byte, k Key, attestationDigest, statementDigest string) Outcome {
	out := Outcome{AttestationDigest: attestationDigest, StatementDigest: statementDigest}
	att, state, err := Parse(stmt, k.Digest)
	if err != nil {
		out.State, out.Reason = state, err.Error()
		return out
	}
	att.ManifestDigest, att.StatementDigest = attestationDigest, statementDigest
	out.State, out.Att = StateFetched, &att
	return out
}

// read reads path and checks it hashes to its digest. A nil body comes with
// the outcome or error that ends the read.
func (r *Reader) read(ctx context.Context, k Key, m ocimirror.Mirror, path string, limit int64, fetch bool, kind string) ([]byte, Outcome, error) {
	body, err := r.Source.Read(ctx, k, m, path, limit, fetch)
	switch {
	case errors.Is(err, ErrNotCached):
		return nil, Outcome{State: StateNotCached, Reason: "no client has pulled the " + kind + " through this mirror, and the mirror reads build info from its cache only", Wait: true}, nil
	case errors.Is(err, ErrNotFound):
		return nil, Outcome{State: StateError, Reason: "the upstream does not have the " + kind}, nil
	case errors.Is(err, registry.ErrTooLarge):
		return nil, Outcome{State: StateTooLarge, Reason: fmt.Sprintf("the %s is over the %d byte cap", kind, limit)}, nil
	case err != nil:
		return nil, Outcome{}, err
	}
	_, digest, _ := strings.Cut(path, "/")
	if sum := sha256.Sum256(body); "sha256:"+hex.EncodeToString(sum[:]) != digest {
		return nil, Outcome{State: StateMalformed, Reason: "the " + kind + " does not match its digest"}, nil
	}
	return body, Outcome{}, nil
}

type attestationManifest struct {
	Layers []struct {
		MediaType   string            `json:"mediaType"`
		Digest      string            `json:"digest"`
		Size        int64             `json:"size"`
		Annotations map[string]string `json:"annotations"`
	} `json:"layers"`
}

type layerRef struct{ Digest string }

// provenanceLayer picks the SLSA provenance layer of an attestation
// manifest. ok is false with the outcome when there is none to read.
func provenanceLayer(body []byte) (layerRef, Outcome, bool) {
	var am attestationManifest
	if err := json.Unmarshal(body, &am); err != nil {
		return layerRef{}, Outcome{State: StateMalformed, Reason: "the attestation manifest does not parse"}, false
	}
	for _, l := range am.Layers {
		pt := l.Annotations["in-toto.io/predicate-type"]
		if l.MediaType != MediaTypeInToto || (pt != PredicateSLSAv02 && pt != PredicateSLSAv1) {
			continue
		}
		if !ociimage.ValidDigest(l.Digest) {
			return layerRef{}, Outcome{State: StateMalformed, Reason: "the provenance layer's digest is not a sha256 digest"}, false
		}
		if l.Size > MaxStatementBytes {
			return layerRef{}, Outcome{State: StateTooLarge, Reason: fmt.Sprintf("the provenance is %d bytes, over the %d byte cap", l.Size, MaxStatementBytes)}, false
		}
		return layerRef{Digest: l.Digest}, Outcome{}, true
	}
	return layerRef{}, Outcome{State: StateNone, Reason: "the attestation manifest has no SLSA provenance"}, false
}
