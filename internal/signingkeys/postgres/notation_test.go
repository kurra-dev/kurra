package postgres_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// A Notation certificate is stored and read back as one, and the database
// accepts the type: a migration widens the check on key_type for it.
func TestAddNotationCertificateRoundTrip(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	reg := e.registry(t, tenantID, registries.KindHosted)

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "release"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(1, 0, 0),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	pks, err := signingkeys.ParseNotation(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	if err != nil || len(pks) != 1 {
		t.Fatalf("ParseNotation: %v, %v", pks, err)
	}
	pk := pks[0]

	added, err := e.sk.Add(ctx, tenantID, reg.ID, "release CA", "user-1", pks)
	if err != nil || len(added) != 1 {
		t.Fatalf("Add: %v, %v", added, err)
	}
	k := added[0]
	if k.KeyType != signingkeys.KeyTypeNotation || k.Fingerprint != pk.Fingerprint || k.Algorithm != "ecdsa-p256" || k.PublicKey != pk.PublicKey || k.ExpiresAtKey == nil {
		t.Fatalf("Add: unexpected row %+v", k)
	}
	got, err := e.sk.List(ctx, tenantID, reg.ID)
	if err != nil || len(got) != 1 {
		t.Fatalf("List: %+v, %v", got, err)
	}
	if certs, _ := signingkeys.NotationCertificates(got); len(certs) != 1 || len(signingkeys.Active(got, signingkeys.KeyTypeCosign)) != 0 {
		t.Fatal("a Notation certificate is not read as one")
	}
	if _, err := e.sk.Add(ctx, tenantID, reg.ID, "", "", pks); !errors.Is(err, signingkeys.ErrDuplicate) {
		t.Fatalf("re-Add: %v", err)
	}
}
