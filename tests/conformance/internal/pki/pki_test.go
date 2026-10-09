package pki

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"testing"
)

func parse(t *testing.T, l *Leaf) *x509.Certificate {
	t.Helper()
	if _, err := tls.X509KeyPair(l.CertPEM, l.KeyPEM); err != nil {
		t.Fatalf("key pair: %v", err)
	}
	blk, _ := pem.Decode(l.CertPEM)
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestIssueVerifiesAgainstCAOnly(t *testing.T) {
	ca, err := NewCA("test ca")
	if err != nil {
		t.Fatal(err)
	}
	other, _ := NewCA("other ca")
	leaf, err := ca.Issue("kurra", "kurra.conf.test", "*.kurra.conf.test", "localhost", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	c := parse(t, leaf)
	for _, host := range []string{"kurra.conf.test", "foo.kurra.conf.test", "localhost", "127.0.0.1"} {
		if _, err := c.Verify(x509.VerifyOptions{Roots: ca.Pool(), DNSName: host}); err != nil {
			t.Errorf("verify %s: %v", host, err)
		}
	}
	if _, err := c.Verify(x509.VerifyOptions{Roots: other.Pool(), DNSName: "localhost"}); err == nil {
		t.Error("verified against an unrelated CA")
	}
	if _, err := c.Verify(x509.VerifyOptions{Roots: ca.Pool(), DNSName: "registry.npmjs.org"}); err == nil {
		t.Error("verified for a name not in the SANs")
	}
}
