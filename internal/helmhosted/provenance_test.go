package helmhosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

func newSigner(t *testing.T) *openpgp.Entity {
	t.Helper()
	e, err := openpgp.NewEntity("Chart Signer", "", "signer@example.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// register adds the public keys of signers to the registry and returns the
// fingerprint of the first.
func (s *stack) register(reg registries.Registry, signers ...*openpgp.Entity) string {
	s.t.Helper()
	var first string
	for _, signer := range signers {
		var pub bytes.Buffer
		w, err := armor.Encode(&pub, openpgp.PublicKeyType, nil)
		if err != nil {
			s.t.Fatal(err)
		}
		if err := signer.Serialize(w); err != nil {
			s.t.Fatal(err)
		}
		_ = w.Close()
		parsed, err := signingkeys.Parse(pub.Bytes())
		if err != nil {
			s.t.Fatal(err)
		}
		added, err := s.keys.Add(context.Background(), s.tenantID, reg.ID, "release", "user-3", parsed)
		if err != nil {
			s.t.Fatal(err)
		}
		if first == "" {
			first = added[0].Fingerprint
		}
	}
	return first
}

// signedProv is a provenance file as `helm package --sign` writes it: the
// chart's metadata, three dots, and the digest of the named file, clear-signed.
func signedProv(t *testing.T, signer *openpgp.Entity, c chart, file, digest string) string {
	t.Helper()
	text := fmt.Sprintf("apiVersion: v2\nname: %s\nversion: %s\n\n...\nfiles:\n  %s: %s\n", c.name, c.version, file, digest)
	var out bytes.Buffer
	w, err := clearsign.Encode(&out, signer.PrivateKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(text))
	_ = w.Close()
	return out.String()
}

// signed is the chart with a provenance file signed by signer that states the
// chart's own digest.
func signed(t *testing.T, signer *openpgp.Entity, c chart) chart {
	t.Helper()
	return c.withProv(signedProv(t, signer, c, c.name+"-"+c.version+".tgz", sum(c.archive)))
}

func (s *stack) setSignaturePolicy(reg *registries.Registry, policy string) {
	s.t.Helper()
	settings := map[string]any{registries.SettingSignaturePolicy: policy}
	for k, v := range reg.Settings {
		settings[k] = v
	}
	updated, err := s.regs.Update(context.Background(), s.tenantID, reg.ID, registries.Update{Settings: settings})
	if err != nil {
		s.t.Fatalf("set signature policy: %v", err)
	}
	*reg = updated
	s.resolver.Invalidate(updated)
}

type listedProvenance struct {
	State      string `json:"state"`
	KeyID      string `json:"key_id"`
	Reason     string `json:"reason"`
	VerifiedAt string `json:"verified_at"`
}

// provenanceOf is what the admin chart list says about the named chart.
func (s *stack) provenanceOf(reg registries.Registry, name string) listedProvenance {
	s.t.Helper()
	rec := s.api(http.MethodGet, "/registries/"+reg.ID+"/helm-charts", "admin", nil)
	var body struct {
		Data []struct {
			Name       string           `json:"name"`
			Provenance listedProvenance `json:"provenance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
		s.t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	for _, v := range body.Data {
		if v.Name == name {
			return v.Provenance
		}
	}
	s.t.Fatalf("%s is not listed: %s", name, rec.Body)
	return listedProvenance{}
}

func (s *stack) notPublished(reg registries.Registry, name string) {
	s.t.Helper()
	if rec := s.api(http.MethodGet, "/registries/"+reg.ID+"/helm-charts", "admin", nil); strings.Contains(rec.Body.String(), `"name":"`+name+`"`) {
		s.t.Fatalf("%s was published: %s", name, rec.Body)
	}
}

// A chart whose provenance file verifies is accepted, and the list names the
// key that vouched for it.
func TestProvenance_AVerifiedChartRecordsItsKey(t *testing.T) {
	s := newStack(t)
	signer := newSigner(t)
	fingerprint := s.register(s.regA, signer)
	c := signed(t, signer, newChart(t, "mychart", "1.0.0", "a"))

	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	got := s.provenanceOf(s.regA, "mychart")
	if got.State != "verified" || got.KeyID != fingerprint || got.Reason != "" || got.VerifiedAt == "" {
		t.Fatalf("provenance = %+v, want verified by %s", got, fingerprint)
	}
}

// A provenance file that does not hold up refuses the push, whichever way it
// arrives, and nothing is published.
func TestProvenance_AFileThatDoesNotHoldUpRefusesThePush(t *testing.T) {
	s := newStack(t)
	signer, stranger := newSigner(t), newSigner(t)
	s.register(s.regA, signer)
	base := newChart(t, "mychart", "1.0.0", "a")
	file := "mychart-1.0.0.tgz"

	for name, tc := range map[string]struct {
		prov string
		want string
	}{
		"signed by a key that is not registered": {signedProv(t, stranger, base, file, sum(base.archive)), "not registered"},
		"the chart is not what is signed":        {signedProv(t, signer, base, file, sum([]byte("another chart"))), "does not match"},
		"a digest for another file":              {signedProv(t, signer, base, "other-1.0.0.tgz", sum(base.archive)), "does not state a digest"},
		"not a signed document":                  {"files:\n  " + file + ": " + sum(base.archive) + "\n", "signature does not verify"},
	} {
		t.Run(name, func(t *testing.T) {
			wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", base.withProv(tc.prov), created1), http.StatusBadRequest, "MANIFEST_INVALID", tc.want)
			rec := s.adminUpload(s.regA, "admin", base.archive, []byte(tc.prov))
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"validation_error"`) || !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("upload = %d %s, want a 422 refusal mentioning %q", rec.Code, rec.Body, tc.want)
			}
			s.notPublished(s.regA, "mychart")
		})
	}
}

// Without a provenance file the chart is accepted and listed as unsigned; with
// one but no registered key it is accepted and listed as unverifiable.
func TestProvenance_VerifyAcceptsWhatItCannotCheck(t *testing.T) {
	s := newStack(t)
	signer := newSigner(t)

	plain := newChart(t, "plain", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "plain", plain, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push without provenance = %d %s", rec.Code, rec.Body)
	}
	if got := s.provenanceOf(s.regA, "plain"); got.State != "unsigned" || got.Reason == "" || got.KeyID != "" {
		t.Fatalf("provenance = %+v, want unsigned with a reason", got)
	}

	// No key is registered on regB yet.
	c := signed(t, signer, newChart(t, "mychart", "1.0.0", "a"))
	if rec := s.push(s.regB.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push to a registry without keys = %d %s", rec.Code, rec.Body)
	}
	if got := s.provenanceOf(s.regB, "mychart"); got.State != "unverifiable" || got.Reason == "" || got.KeyID != "" {
		t.Fatalf("provenance = %+v, want unverifiable with a reason", got)
	}
}

// Under the require policy only a chart whose provenance file verified is
// accepted, and a registry without a key accepts none.
func TestProvenance_RequireAcceptsOnlyAVerifiedChart(t *testing.T) {
	s := newStack(t)
	signer := newSigner(t)
	s.setSignaturePolicy(&s.regA, registries.SignaturePolicyRequire)

	c := signed(t, signer, newChart(t, "mychart", "1.0.0", "a"))
	wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", c, created1), http.StatusBadRequest, "MANIFEST_INVALID", "no signing key is registered")
	s.notPublished(s.regA, "mychart")

	s.register(s.regA, signer)
	plain := newChart(t, "plain", "1.0.0", "a")
	wantOCIError(t, s.push(s.regA.Hostname, "member", "plain", plain, created1), http.StatusBadRequest, "MANIFEST_INVALID", "requires signed charts")
	rec := s.adminUpload(s.regA, "admin", plain.archive, nil)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "requires signed charts") {
		t.Fatalf("upload without provenance = %d %s", rec.Code, rec.Body)
	}
	s.notPublished(s.regA, "plain")

	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push of a verified chart = %d %s", rec.Code, rec.Body)
	}
	if got := s.provenanceOf(s.regA, "mychart"); got.State != "verified" {
		t.Fatalf("provenance = %+v", got)
	}

	// The policy is the registry's own: regB still takes unsigned charts.
	if rec := s.push(s.regB.Hostname, "member", "plain", plain, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push to another registry = %d %s", rec.Code, rec.Body)
	}
}

// A key that is revoked no longer vouches for a chart.
func TestProvenance_ARevokedKeyDoesNotVouch(t *testing.T) {
	s := newStack(t)
	signer := newSigner(t)
	s.register(s.regA, signer)
	keys, err := s.keys.List(context.Background(), s.tenantID, s.regA.ID)
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys = %v, %v", keys, err)
	}
	if _, err := s.keys.Revoke(context.Background(), s.tenantID, s.regA.ID, keys[0].ID); err != nil {
		t.Fatal(err)
	}
	c := signed(t, signer, newChart(t, "mychart", "1.0.0", "a"))
	// No active key is left, so the file cannot be checked.
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if got := s.provenanceOf(s.regA, "mychart"); got.State != "unverifiable" {
		t.Fatalf("provenance = %+v, want unverifiable", got)
	}
}
