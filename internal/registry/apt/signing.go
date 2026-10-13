package apt

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// A .deb carries no signature of its own. It is vouched for by a chain: the
// repository signs its Release file, Release lists the SHA-256 of each Packages
// index, and each index lists the SHA-256 of every package it holds. A package
// is verified when that chain, from a key the tenant registered on the mirror,
// reaches its exact bytes.
//
// Which suite lists a package is not in its path, so the suites checked are the
// ones this mirror has served a Release or index for (Adapter.Suites).

// MetadataSource fetches a repository-relative metadata file, through whatever
// cache and credential the caller has. found is false for a file the upstream
// does not have.
type MetadataSource func(ctx context.Context, path string) (body []byte, found bool, err error)

// maxReleaseBytes bounds a Release file read for verification.
const maxReleaseBytes = 16 << 20

var _ registry.ContentVerifier = (*Adapter)(nil)

// VerifiesContent implements registry.ContentVerifier for binary packages.
func (a *Adapter) VerifiesContent(art registry.Artifact) bool {
	return Classify(art.Path) == KindBinary
}

// VerificationScheme implements registry.ContentVerifier.
func (a *Adapter) VerificationScheme() string { return registry.SchemeSignature }

// VerifyContent implements registry.ContentVerifier.
func (a *Adapter) VerifyContent(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeSignature}
	fail := func(state registry.VerificationState, reason string) registry.Verification {
		v.State, v.Reason = state, reason
		return v
	}

	if a.Keys == nil || a.Metadata == nil {
		return fail(registry.VerificationNotApplicable, "")
	}
	all, err := a.Keys(ctx)
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the mirror's signing keys could not be read")
	}
	keys := signingkeys.Active(all, signingkeys.KeyTypeOpenPGP)
	if len(keys) == 0 {
		return fail(registry.VerificationUnverifiable, "no signing keys are registered on this mirror, so its packages cannot be checked")
	}
	if len(a.Suites) == 0 {
		return fail(registry.VerificationUnverifiable, "no Release file has been fetched through this mirror yet, so it is not known which suite lists this package")
	}

	digest, err := fileSHA256Hex(content.Path)
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the package could not be read to check it")
	}

	var (
		unknownKey bool
		unreadable bool
		listed     bool
	)
	for _, dir := range a.Suites {
		rel, signer, outcome := a.signedRelease(ctx, keys, dir)
		switch outcome {
		case releaseAbsent:
			continue
		case releaseUnknownKey:
			unknownKey = true
			continue
		case releaseBad:
			return fail(registry.VerificationInvalid, "a Release file of this mirror does not match its signature")
		case releaseUnreadable:
			unreadable = true
			continue
		}
		sums, readable := a.listedSHA256(ctx, dir, rel, art.Path)
		if !readable {
			unreadable = true
		}
		if len(sums) == 0 {
			continue
		}
		listed = true
		if slices.Contains(sums, digest) {
			v.State, v.KeyID = registry.VerificationVerified, signer
			return v
		}
	}

	switch {
	case listed:
		return fail(registry.VerificationInvalid, "the package differs from the one the signed repository lists")
	case unreadable:
		return fail(registry.VerificationUnverifiable, "the repository's signed indexes could not be read to check this package")
	case unknownKey:
		return fail(registry.VerificationUnverifiable, "the repository is signed by a key that is not registered on this mirror")
	}
	return fail(registry.VerificationUnverifiable, "the signed repository metadata this mirror has served does not list this package")
}

type releaseOutcome int

const (
	releaseOK releaseOutcome = iota
	releaseAbsent
	releaseUnknownKey
	releaseBad
	releaseUnreadable
)

// signedRelease returns the verified text of dir's Release and the key that
// signed it: from InRelease, else from Release and Release.gpg.
func (a *Adapter) signedRelease(ctx context.Context, keys []signingkeys.Key, dir string) (text []byte, signer string, outcome releaseOutcome) {
	classify := func(err error) releaseOutcome {
		switch {
		case errors.Is(err, signingkeys.ErrUnknownSign):
			return releaseUnknownKey
		default:
			return releaseBad
		}
	}

	in, found, err := a.Metadata(ctx, join(dir, "InRelease"))
	if err != nil {
		return nil, "", releaseUnreadable
	}
	if found {
		text, ver, err := signingkeys.VerifyClearSigned(keys, in)
		if err != nil {
			return nil, "", classify(err)
		}
		return text, ver.SignerFingerprint, releaseOK
	}

	rel, found, err := a.Metadata(ctx, join(dir, "Release"))
	if err != nil {
		return nil, "", releaseUnreadable
	}
	if !found {
		return nil, "", releaseAbsent
	}
	sig, found, err := a.Metadata(ctx, join(dir, "Release.gpg"))
	if err != nil {
		return nil, "", releaseUnreadable
	}
	if !found {
		return nil, "", releaseBad // an unsigned Release proves nothing
	}
	ver, err := signingkeys.VerifyDetached(keys, rel, sig)
	if err != nil {
		return nil, "", classify(err)
	}
	return rel, ver.SignerFingerprint, releaseOK
}

type releaseFile struct {
	sha256 string
}

// parseRelease reads the SHA256 listing and the component list out of a
// verified Release file.
func parseRelease(text []byte) (files map[string]releaseFile, components []string, byHash bool) {
	files = map[string]releaseFile{}
	sc := bufio.NewScanner(bytes.NewReader(text))
	sc.Buffer(make([]byte, 0, 64<<10), maxReleaseBytes)
	inSHA256 := false
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			if !inSHA256 {
				continue
			}
			if f := strings.Fields(line); len(f) == 3 && len(f[0]) == 64 {
				files[f[2]] = releaseFile{sha256: strings.ToLower(f[0])}
			}
			continue
		}
		inSHA256 = false
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch name {
		case "SHA256":
			inSHA256 = true
		case "Components":
			components = strings.Fields(value)
		case "Acquire-By-Hash":
			byHash = strings.EqualFold(strings.TrimSpace(value), "yes")
		}
	}
	return files, components, byHash
}

// listedSHA256 returns the SHA-256 values the signed indexes of dir list for
// the package at pkgPath. readable is false when an index that should have been
// consulted could not be.
func (a *Adapter) listedSHA256(ctx context.Context, dir string, release []byte, pkgPath string) (sums []string, readable bool) {
	files, components, byHash := parseRelease(release)
	readable = true
	for _, idx := range indexCandidates(files, components, pkgPath, dir != "" && strings.HasPrefix(dir, "dists/")) {
		body, ok := a.signedIndex(ctx, dir, idx, files[idx].sha256, byHash)
		if !ok {
			readable = false
			continue
		}
		s, err := packageSHA256(body, dir, pkgPath)
		if err != nil {
			readable = false
			continue
		}
		sums = append(sums, s...)
	}
	return sums, readable
}

// signedIndex fetches the index at idx (relative to dir) and returns it only if
// it hashes to the value the signed Release lists. A by-hash copy is tried
// first when the repository has them: it cannot change underneath the check.
func (a *Adapter) signedIndex(ctx context.Context, dir, idx, want string, byHash bool) ([]byte, bool) {
	try := func(p string) ([]byte, bool) {
		body, found, err := a.Metadata(ctx, join(dir, p))
		if err != nil || !found {
			return nil, false
		}
		sum := sha256.Sum256(body)
		return body, hex.EncodeToString(sum[:]) == want
	}
	if byHash {
		d := path.Dir(idx)
		if body, ok := try(join(d, "by-hash/SHA256/"+want)); ok {
			return body, true
		}
	}
	return try(idx)
}

// indexCandidates lists the Packages indexes of a Release that can hold pkgPath,
// best compression first.
func indexCandidates(files map[string]releaseFile, components []string, pkgPath string, suiteLayout bool) []string {
	exts := []string{".xz", ".gz", ".bz2", ""}
	if !suiteLayout {
		for _, e := range exts {
			if _, ok := files["Packages"+e]; ok {
				return []string{"Packages" + e}
			}
		}
		return nil
	}

	var comps []string
	seen := map[string]bool{}
	add := func(c string) {
		if c != "" && !seen[c] {
			seen[c] = true
			comps = append(comps, c)
		}
	}
	if segs := strings.Split(pkgPath, "/"); segs[0] == "pool" && len(segs) >= 4 {
		add(segs[1])
		add(segs[1] + "/" + segs[2])
	}
	for _, c := range components {
		add(c)
	}

	arch := debArch(pkgPath)
	var out []string
	for _, c := range comps {
		arches := []string{arch}
		if arch == "all" || arch == "" {
			arches = archesOf(files, c)
		}
		for _, ar := range arches {
			for _, e := range exts {
				if p := c + "/binary-" + ar + "/Packages" + e; hasFile(files, p) {
					out = append(out, p)
					break
				}
			}
			if arch == "all" || arch == "" {
				break // an architecture-independent package is in every index
			}
		}
	}
	return out
}

func hasFile(files map[string]releaseFile, p string) bool {
	_, ok := files[p]
	return ok
}

// archesOf lists the architectures that have a Packages index for component.
func archesOf(files map[string]releaseFile, component string) []string {
	var out []string
	prefix := component + "/binary-"
	for p := range files {
		if rest, ok := strings.CutPrefix(p, prefix); ok {
			if ar, _, ok := strings.Cut(rest, "/"); ok {
				out = append(out, ar)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// debArch is the architecture in a package file name: name_version_arch.deb.
func debArch(p string) string {
	base := path.Base(p)
	for _, ext := range []string{".deb", ".udeb", ".ddeb"} {
		if trimmed, ok := strings.CutSuffix(base, ext); ok {
			base = trimmed
			break
		}
	}
	if i := strings.LastIndex(base, "_"); i >= 0 {
		return base[i+1:]
	}
	return ""
}

// packageSHA256 returns the SHA-256 values an index lists for the package at
// pkgPath. In a suite layout Filename is relative to the repository root; in a
// flat repository, to the directory of the Release file.
func packageSHA256(index []byte, dir, pkgPath string) ([]string, error) {
	var out []string
	err := scanIndexSHA256(index, dir, func(filename, sum string) {
		if filename == pkgPath {
			out = append(out, sum)
		}
	})
	return out, err
}

// scanIndexSHA256 calls visit with the repository-rooted file name and SHA-256
// of every package a Packages index lists.
func scanIndexSHA256(index []byte, dir string, visit func(filename, sum string)) error {
	r, err := OpenIndex(bytes.NewReader(index))
	if err != nil {
		return err
	}
	rooted := func(fn string) string {
		fn = path.Clean(fn)
		if strings.HasPrefix(dir, "dists/") || dir == "" {
			return fn
		}
		return path.Join(dir, fn)
	}

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	var filename, sum string
	flush := func() {
		if filename != "" && sum != "" {
			visit(rooted(filename), sum)
		}
		filename, sum = "", ""
	}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "Filename:"):
			filename = strings.TrimSpace(strings.TrimPrefix(line, "Filename:"))
		case strings.HasPrefix(line, "SHA256:"):
			sum = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "SHA256:")))
		}
	}
	flush()
	if err := sc.Err(); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func join(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

func fileSHA256Hex(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
