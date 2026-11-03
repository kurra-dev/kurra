package apt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

var (
	_ registry.SelfThrottledLookup = (*Adapter)(nil)
	_ registry.ClientVerifier      = (*Adapter)(nil)
)

// ClientVerifies implements registry.ClientVerifier: apt checks an index file
// named by its hash against the hash the signed Release lists for it. A
// package is checked too, but its own file is read for the facts it states
// before it is served, so it is never streamed early and is left out here.
func (a *Adapter) ClientVerifies(art registry.Artifact) bool {
	return Classify(art.Path) == KindByHash && (art.ExpectedSHA256 != "" || art.ExpectedSHA512 != "")
}

// listingMemo remembers what a Packages index lists, by the SHA-256 the Release
// names for that index. The index is keyed by its content, so a remembered
// listing can never be stale; the memo only keeps one from being read, decoded
// and scanned again for every package of a burst. A listing is a few megabytes
// for a large component, so few are kept.
var listingMemo = registry.NewIndexMemo[map[string]string](10*time.Minute, 0, 4)

// errIndexUnusable is an index that is absent or does not match the hash its
// Release lists. It is not remembered, so the next package looks again.
var errIndexUnusable = errors.New("apt: package index missing or not the one the Release lists")

// LooksUpDigest implements registry.DigestLookupAdapter: a binary package of a
// mirror that has served a Release has a digest to look up.
func (a *Adapter) LooksUpDigest(art registry.Artifact) bool {
	return Classify(art.Path) == KindBinary && a.Metadata != nil && len(a.Suites) > 0
}

// LookupThrottlesItself implements registry.SelfThrottledLookup: the files are
// read through Metadata, which is the mirror's credentialed, rate-limited
// source.
func (a *Adapter) LookupThrottlesItself() {}

// LookupDigests implements registry.DigestLookupAdapter with the SHA-256 the
// repository's Packages index lists for the package: the Release of each suite
// this mirror has served names the index's own SHA-256, and the index is used
// only if it hashes to that. The Release's signature is not judged here (that
// is the package's verification, which runs after the fetch and needs the
// mirror's keys); this holds the package to what the repository's own index
// chain says, so a corrupted or substituted pool file is refused whether or not
// keys are registered.
//
// A package no suite lists, an index that does not match its Release (a
// repository caught mid-sync), or a package listed with two different hashes
// has no digest, and is served as before. A file that could not be read is an
// error, so a package is not stored unchecked because the repository was
// failing when it was asked for.
func (a *Adapter) LookupDigests(ctx context.Context, art registry.Artifact, _ *registry.Credential) (sha256Hex, sha512Hex string, err error) {
	var sums []string
	for _, dir := range a.Suites {
		got, err := a.listedInSuite(ctx, dir, art.Path)
		if err != nil {
			return "", "", err
		}
		sums = append(sums, got...)
	}
	slices.Sort(sums)
	if sums = slices.Compact(sums); len(sums) != 1 {
		return "", "", nil
	}
	return sums[0], "", nil
}

// listedInSuite returns the SHA-256 values the Packages indexes of dir's
// Release list for the package at pkgPath.
func (a *Adapter) listedInSuite(ctx context.Context, dir, pkgPath string) ([]string, error) {
	release, found, err := a.releaseText(ctx, dir)
	if err != nil || !found {
		return nil, err
	}
	files, components, byHash := parseRelease(release)

	var out []string
	for _, idx := range indexCandidates(files, components, pkgPath, strings.HasPrefix(dir, "dists/")) {
		want := files[idx].sha256
		listing, err := listingMemo.Get(registry.MemoKey(a.Upstream, path.Join(dir, idx)+"\x00"+want, nil), nil, func() (map[string]string, error) {
			body, ok, err := a.indexByRelease(ctx, dir, idx, want, byHash)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, errIndexUnusable
			}
			return listIndex(body, dir)
		})
		if errors.Is(err, errIndexUnusable) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if sum := listing[pkgPath]; sum != "" {
			out = append(out, sum)
		}
	}
	return out, nil
}

// releaseText returns the text of dir's Release, from InRelease or else
// Release, without judging its signature. found is false when the repository
// has neither.
func (a *Adapter) releaseText(ctx context.Context, dir string) (text []byte, found bool, err error) {
	for _, name := range []string{"InRelease", "Release"} {
		body, ok, err := a.Metadata(ctx, join(dir, name))
		if err != nil {
			return nil, false, err
		}
		if ok {
			return body, true, nil
		}
	}
	return nil, false, nil
}

// indexByRelease fetches the index at idx (relative to dir) and returns it only
// if it hashes to want, the value the Release lists. A by-hash copy is tried
// first when the repository has them. ok is false for an index that is absent
// or does not match.
func (a *Adapter) indexByRelease(ctx context.Context, dir, idx, want string, byHash bool) (body []byte, ok bool, err error) {
	try := func(p string) ([]byte, bool, error) {
		body, found, err := a.Metadata(ctx, join(dir, p))
		if err != nil || !found {
			return nil, false, err
		}
		sum := sha256.Sum256(body)
		return body, hex.EncodeToString(sum[:]) == want, nil
	}
	if byHash {
		if body, ok, err := try(join(path.Dir(idx), "by-hash/SHA256/"+want)); err == nil && ok {
			return body, true, nil
		}
	}
	return try(idx)
}

// listIndex maps the repository-rooted file name of every package a Packages
// index lists to its SHA-256. A name listed twice with different hashes is left
// unmapped: the repository does not say which one the file is.
func listIndex(index []byte, dir string) (map[string]string, error) {
	out := map[string]string{}
	err := scanIndexSHA256(index, dir, func(filename, sum string) {
		if prev, seen := out[filename]; seen && prev != sum {
			out[filename] = ""
			return
		}
		out[filename] = sum
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
