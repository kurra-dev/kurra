package apk

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// The repository signs its index, and the index lists the checksum of every
// package's control segment, so a signed index vouches for the packages it
// lists. That checksum is SHA-1, which apk itself accepts but kurra does not
// treat as proof of an unsigned package: the index can only count against a
// package that is signed, by showing it is not the one the repository lists.

// indexOutcome is what the repository's signed index says about one package.
type indexOutcome int

const (
	// indexNoOpinion: there is no index, it is unsigned, it could not be read,
	// it is signed by a key the mirror does not hold, or it does not list the
	// package.
	indexNoOpinion indexOutcome = iota
	// indexVouches: a signed index, verified, lists exactly this package.
	indexVouches
	// indexRefutes: the index does not match its signature, or the package is
	// not the one the verified index lists.
	indexRefutes
)

// indexView is what the adapter keeps of an index: the signature, the bytes it
// covers, and the control checksum listed for each package version.
type indexView struct {
	absent bool
	sig    *apkfile.Signature
	signed []byte
	// listed maps name and version to the C: values the index states.
	listed map[string][]string
}

func listingKey(name, version string) string { return name + "\x00" + version }

// lists reports whether the index lists name at version with checksum.
func (v indexView) lists(name, version, checksum string) bool {
	return slices.Contains(v.listed[listingKey(name, version)], checksum)
}

// indexViewMemo remembers an index by upstream, path and credential, so the
// packages of one install read it once. The signature is checked against the
// mirror's keys each time, because they can change.
var indexViewMemo = registry.NewIndexMemo[indexView](2*time.Minute, 30*time.Second, 16)

// readIndex returns the index at indexPath. A remembered view that does not
// list the package with this checksum is read again once it is old enough, so a
// package republished meanwhile is not judged against the old index.
func (a *Adapter) readIndex(ctx context.Context, indexPath string, cred *registry.Credential, name, version, checksum string) (indexView, error) {
	has := func(v indexView) bool { return v.absent || v.lists(name, version, checksum) }
	return indexViewMemo.Get(registry.MemoKey(a.Upstream, indexPath+"#signature", cred), has, func() (indexView, error) {
		res, err := a.FetchMetadata(ctx, registry.Artifact{Ecosystem: "apk", Path: indexPath}, cred, "")
		if err != nil {
			return indexView{}, err
		}
		switch res.StatusCode {
		case http.StatusOK:
		case http.StatusNotFound, http.StatusGone:
			return indexView{absent: true}, nil
		default:
			return indexView{}, fmt.Errorf("apk: %s: upstream status %d", indexPath, res.StatusCode)
		}
		segs, err := apkfile.ReadIndexSegments(bytes.NewReader(res.Body))
		if err != nil {
			return indexView{}, err
		}
		return indexView{sig: segs.Signature, signed: segs.SignedBytes(), listed: listedChecksums(segs.Text)}, nil
	})
}

// listedChecksums reads the P:, V: and C: of every stanza of an APKINDEX. It
// reads only those fields: the index is a repository's, not ours, and is not
// validated here.
func listedChecksums(text []byte) map[string][]string {
	out := map[string][]string{}
	var name, version, sum string
	flush := func() {
		if name != "" && version != "" && sum != "" {
			k := listingKey(name, version)
			out[k] = append(out[k], sum)
		}
		name, version, sum = "", "", ""
	}
	sc := bufio.NewScanner(bytes.NewReader(text))
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			flush()
			continue
		}
		if len(line) < 2 || line[1] != ':' {
			continue
		}
		switch line[0] {
		case 'P':
			name = line[2:]
		case 'V':
			version = line[2:]
		case 'C':
			sum = line[2:]
		}
	}
	flush()
	return out
}

// judgeIndex says what the repository's signed index says about pkg, the
// package at art.Path. reason explains a refusal.
func (a *Adapter) judgeIndex(ctx context.Context, art registry.Artifact, content registry.ContentFile, keys []signingkeys.Key, pkg *apkfile.Package) (outcome indexOutcome, reason string) {
	if a.Client == nil || a.Upstream == "" {
		return indexNoOpinion, "" // not bound to a repository
	}
	var cred *registry.Credential
	if content.Credential != nil {
		c, err := content.Credential(ctx)
		if err != nil {
			return indexNoOpinion, ""
		}
		cred = c
	}
	indexPath := art.Path[:strings.LastIndex(art.Path, "/")+1] + IndexFile
	sum := pkg.IndexChecksum()
	view, err := a.readIndex(ctx, indexPath, cred, pkg.Info.Name, pkg.Info.Version, sum)
	if err != nil || view.absent || view.sig == nil {
		return indexNoOpinion, ""
	}

	named := signingkeys.RSAKeysNamed(keys, view.sig.KeyName)
	cands := named
	if len(cands) == 0 {
		cands = keys
	}
	_, err = signingkeys.VerifyRSA(cands, view.signed, view.sig.Sig, view.sig.Algo.Hash())
	switch {
	case errors.Is(err, signingkeys.ErrBadSig) && len(named) == 0:
		return indexNoOpinion, "" // signed by a key we were not given
	case err != nil:
		return indexRefutes, "the repository's package index does not match its signature"
	}
	if len(view.listed[listingKey(pkg.Info.Name, pkg.Info.Version)]) == 0 {
		return indexNoOpinion, ""
	}
	if !view.lists(pkg.Info.Name, pkg.Info.Version, sum) {
		return indexRefutes, "the package differs from the one the signed index lists"
	}
	return indexVouches, ""
}
