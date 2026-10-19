// Package sigstoreverify checks a Sigstore bundle offline against a pinned
// trust root and reports who signed it. It makes no network call: the public
// good trust root is embedded, and a caller passes any other as bytes.
//
// It proves a bundle is a genuine Sigstore attestation of one exact artifact
// digest (a real signature, a Fulcio certificate chaining to the root, a
// transparency-log entry). It does not decide whether the signer is one worth
// trusting; the Identity it returns is for a policy to judge.
package sigstoreverify

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "embed"

	in_toto "github.com/in-toto/attestation/go/v1"
	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"

	"github.com/kurra-dev/kurra/internal/registry"
)

//go:embed trusted_root.json
var publicGoodTrustedRoot []byte

// ErrInvalid wraps every reason a bundle does not vouch for the artifact: it is
// malformed, its signature or certificate chain does not verify, or it attests
// a different digest.
var ErrInvalid = errors.New("sigstoreverify: bundle does not verify")

// Input is what to verify.
type Input struct {
	// Bundle is the Sigstore bundle JSON.
	Bundle []byte
	// Algorithm and Digest are the artifact's digest ("sha256" and its raw
	// bytes, for instance). The bundle must attest exactly this.
	Algorithm string
	Digest    []byte
	// TrustedRoot is a trust root JSON document; nil means Sigstore's public
	// good instance.
	TrustedRoot []byte
	// ExtraTrustedRoot is a second trust root document that also vouches: a
	// bundle TrustedRoot does not vouch for is tried against it.
	ExtraTrustedRoot []byte
	// ExpectedSubject, when set, requires the bundle's in-toto statement to
	// name a subject whose name equals it AND whose digest (under Algorithm)
	// is Digest — the two bound on the same subject, so a multi-subject
	// statement cannot pair the wanted name with another subject's digest. A
	// message-signature bundle carries no statement and is digest-only, so it
	// is unaffected.
	ExpectedSubject string
}

// Identity is the signer a verified bundle names, read from its Fulcio
// certificate.
type Identity struct {
	// Issuer is the OIDC issuer that vouched for the signer, such as
	// "https://token.actions.githubusercontent.com".
	Issuer string
	// Subject is the certificate's subject alternative name, which for a CI
	// workflow is its workflow URI.
	Subject string
	// Repository, Ref and Workflow locate the build that produced the
	// artifact; Workflow is the workflow file and ref that signed.
	Repository string
	Ref        string
	Workflow   string
	RunURI     string
	// Commit is the source commit the build was based on. BuildConfig is the
	// build definition at that commit, Trigger the event that started the run
	// and Runner where it ran.
	Commit      string
	BuildConfig string
	Trigger     string
	Runner      string
	// PredicateType is the in-toto statement's predicate type.
	PredicateType string
	// LogIndex is the signature's position in the transparency log, and LogV1
	// is true when the log is one a public search page covers. SignedAt is when
	// the log recorded it. HasLog is false when the bundle carries no entry.
	HasLog   bool
	LogIndex int64
	LogV1    bool
	SignedAt time.Time
}

const (
	githubIssuer = "https://token.actions.githubusercontent.com"
	githubHost   = "https://github.com/"
	logSearchURL = "https://search.sigstore.dev/?logIndex="
)

var commitSHA = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// httpsOnly returns s when it is an https URL, else "": a certificate field is
// shown as a link, so nothing else may reach a screen as one.
func httpsOnly(s string) string {
	if strings.HasPrefix(s, "https://") && !strings.ContainsAny(s, " \t\r\n") {
		return s
	}
	return ""
}

// Provenance is the identity as a screen shows it: where and how the build
// ran. It returns nil when the certificate names none of it.
func (i Identity) Provenance() *registry.Provenance {
	p := registry.Provenance{
		Issuer:        httpsOnly(i.Issuer),
		Repository:    httpsOnly(i.Repository),
		Ref:           i.Ref,
		Trigger:       i.Trigger,
		Runner:        i.Runner,
		RunURL:        httpsOnly(i.RunURI),
		PredicateType: i.PredicateType,
	}
	if commitSHA.MatchString(i.Commit) {
		p.Commit = i.Commit
	}
	workflow := i.BuildConfig
	if workflow == "" {
		workflow = i.Workflow
	}
	base, _, _ := strings.Cut(workflow, "@")
	inRepo := p.Repository != "" && strings.HasPrefix(base, p.Repository+"/")
	if inRepo {
		base = strings.TrimPrefix(base, p.Repository+"/")
	}
	p.Workflow = base

	// Only GitHub's URL layout is known, so only its links are built.
	if i.Issuer == githubIssuer && strings.HasPrefix(p.Repository, githubHost) && p.Commit != "" {
		p.CommitURL = p.Repository + "/commit/" + p.Commit
		if inRepo {
			p.WorkflowURL = p.Repository + "/blob/" + p.Commit + "/" + p.Workflow
		}
	}
	if i.HasLog {
		index := i.LogIndex
		p.LogIndex = &index
		if i.LogV1 {
			p.LogURL = logSearchURL + strconv.FormatInt(index, 10)
		}
		if !i.SignedAt.IsZero() {
			at := i.SignedAt.UTC()
			p.SignedAt = &at
		}
	}
	if p == (registry.Provenance{}) {
		return nil
	}
	return &p
}

// Label is the identity in one line for a screen or a log: the workflow when
// the certificate names one, else the subject.
func (i Identity) Label() string {
	switch {
	case i.Workflow != "":
		return i.Workflow
	case i.Repository != "":
		return i.Repository
	}
	return i.Subject
}

var (
	defaultRootOnce sync.Once
	defaultRoot     *root.TrustedRoot
	defaultRootErr  error
)

func trustedRoot(raw []byte) (*root.TrustedRoot, error) {
	if raw != nil {
		return root.NewTrustedRootFromJSON(raw)
	}
	defaultRootOnce.Do(func() {
		defaultRoot, defaultRootErr = root.NewTrustedRootFromJSON(publicGoodTrustedRoot)
	})
	return defaultRoot, defaultRootErr
}

type extraRootKey struct{}

// WithExtraTrustedRoot returns ctx carrying a trust root document that
// ExtraTrustedRootFrom hands back, for a verifier to set as Input.ExtraTrustedRoot.
func WithExtraTrustedRoot(ctx context.Context, root []byte) context.Context {
	return context.WithValue(ctx, extraRootKey{}, root)
}

// ExtraTrustedRootFrom is the trust root document WithExtraTrustedRoot put in
// ctx, or nil.
func ExtraTrustedRootFrom(ctx context.Context) []byte {
	root, _ := ctx.Value(extraRootKey{}).([]byte)
	return root
}

// Verify checks in.Bundle attests in.Digest and returns the signer. A bundle
// that does not vouch for the artifact is an error wrapping ErrInvalid. Any
// other error means verification could not run (an unusable trust root), which
// says nothing about the bundle.
//
// A bundle that the root in in.TrustedRoot does not vouch for is tried against
// in.ExtraTrustedRoot, if set, so a second root widens what is trusted without
// narrowing it. An extra root that cannot be used is ignored.
func Verify(in Input) (Identity, error) {
	id, err := verifyAgainst(in, in.TrustedRoot)
	if err == nil || !errors.Is(err, ErrInvalid) || len(in.ExtraTrustedRoot) == 0 {
		return id, err
	}
	if extra, extraErr := verifyAgainst(in, in.ExtraTrustedRoot); extraErr == nil {
		return extra, nil
	}
	return Identity{}, err
}

func verifyAgainst(in Input, rootJSON []byte) (Identity, error) {
	tr, err := trustedRoot(rootJSON)
	if err != nil {
		return Identity{}, fmt.Errorf("sigstoreverify: trust root: %w", err)
	}
	var b bundle.Bundle
	if err := b.UnmarshalJSON(in.Bundle); err != nil {
		return Identity{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	// A GitHub Actions attestation carries a short-lived certificate with an
	// SCT and a transparency-log entry, and no separate timestamp.
	sev, err := verify.NewVerifier(tr,
		verify.WithSignedCertificateTimestamps(1),
		verify.WithTransparencyLog(1),
		verify.WithObserverTimestamps(1),
	)
	if err != nil {
		return Identity{}, fmt.Errorf("sigstoreverify: build verifier: %w", err)
	}

	// Any signer is accepted here: which identities are acceptable is a policy
	// decision made on the Identity returned. Matching everything, rather than
	// skipping identity checks, is what makes the verified identity available.
	san, err := verify.NewSANMatcher("", ".*")
	if err != nil {
		return Identity{}, err
	}
	issuer, err := verify.NewIssuerMatcher("", ".*")
	if err != nil {
		return Identity{}, err
	}
	anyone, err := verify.NewCertificateIdentity(san, issuer, certificate.Extensions{})
	if err != nil {
		return Identity{}, err
	}
	policy := verify.NewPolicy(verify.WithArtifactDigest(in.Algorithm, in.Digest), verify.WithCertificateIdentity(anyone))

	res, err := sev.Verify(&b, policy)
	if err != nil {
		return Identity{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}

	// WithArtifactDigest pools every subject's digest, so a bundle can verify
	// for the served digest while naming the served package on a different
	// subject. When a subject is expected, require the served name and the
	// served digest on one and the same subject.
	if in.ExpectedSubject != "" && res.Statement != nil &&
		!namesSubject(res.Statement, in.ExpectedSubject, in.Algorithm, hex.EncodeToString(in.Digest)) {
		return Identity{}, fmt.Errorf("%w: the attestation does not name %s", ErrInvalid, in.ExpectedSubject)
	}

	var id Identity
	if res.Statement != nil {
		id.PredicateType = res.Statement.PredicateType
	}
	// The observed identity is the leaf certificate's; VerifiedIdentity only
	// echoes the catch-all matcher above.
	if res.Signature != nil && res.Signature.Certificate != nil {
		c := res.Signature.Certificate
		id.Issuer = c.Issuer
		id.Subject = c.SubjectAlternativeName
		id.Repository = c.SourceRepositoryURI
		id.Ref = c.SourceRepositoryRef
		id.Workflow = c.BuildSignerURI
		id.RunURI = c.RunInvocationURI
		id.Commit = c.SourceRepositoryDigest
		id.BuildConfig = c.BuildConfigURI
		id.Trigger = c.BuildTrigger
		id.Runner = c.RunnerEnvironment
	}
	if entries, err := b.TlogEntries(); err == nil && len(entries) > 0 {
		id.HasLog, id.LogIndex, id.LogV1 = true, entries[0].LogIndex(), !entries[0].IsRekorV2()
		id.SignedAt = entries[0].IntegratedTime()
	}
	return id, nil
}

// namesSubject reports whether st has a subject called name whose digest under
// algo is hexDigest. A purl's "@" may be percent-encoded ("%40scope"), so the
// statement side is unescaped before comparison.
func namesSubject(st *in_toto.Statement, name, algo, hexDigest string) bool {
	for _, s := range st.GetSubject() {
		got := s.GetName()
		if unescaped, err := url.PathUnescape(got); err == nil {
			got = unescaped
		}
		if got == name && strings.EqualFold(s.GetDigest()[algo], hexDigest) {
			return true
		}
	}
	return false
}

// FileSHA256 is the SHA-256 of the file at path, for Input.Digest.
func FileSHA256(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// FileSHA512 is the SHA-512 of the file at path, for Input.Digest.
func FileSHA512(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	h := sha512.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// DigestFromHex decodes a hex digest for Input.Digest.
func DigestFromHex(s string) ([]byte, error) {
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("sigstoreverify: digest is not hex: %w", err)
	}
	return b, nil
}
