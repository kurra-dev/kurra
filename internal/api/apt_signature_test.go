package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

const aptPackagesIndexRel = "main/binary-amd64/Packages"

// signedAptEnv is mirror-a whose upstream publishes a clear-signed InRelease
// listing a Packages index that lists aptBashDeb, signed by the returned key.
func signedAptEnv(t *testing.T, register bool) (*aptMirrorEnv, []byte) {
	t.Helper()
	aptSuiteSightings = &aptSightings{seen: map[string]map[string]time.Time{}}

	signer, err := openpgp.NewEntity("Archive", "", "archive@example.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	deb := []byte("!<arch> the real bash package")
	sum := sha256.Sum256(deb)
	packages := []byte(fmt.Sprintf("Package: bash\nFilename: %s\nSHA256: %s\n\n", aptBashDeb, hex.EncodeToString(sum[:])))
	psum := sha256.Sum256(packages)
	release := fmt.Sprintf("Suite: stable\nComponents: main\nSHA256:\n %s %d %s\n", hex.EncodeToString(psum[:]), len(packages), aptPackagesIndexRel)

	var inRelease bytes.Buffer
	w, err := clearsign.Encode(&inRelease, signer.PrivateKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(release))
	_ = w.Close()

	env := newAptMirrorEnv(t)
	env.a.set(aptInRelease, inRelease.Bytes())
	env.a.set("dists/stable/"+aptPackagesIndexRel, packages)
	env.a.set(aptBashDeb, deb)
	env.deps.Gateway.Signatures = signature.New(nil)
	env.deps.Registries = env.store

	var keys []signingkeys.Key
	if register {
		var pub bytes.Buffer
		aw, _ := armor.Encode(&pub, openpgp.PublicKeyType, nil)
		_ = signer.Serialize(aw)
		_ = aw.Close()
		parsed, err := signingkeys.Parse(pub.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		keys = []signingkeys.Key{{KeyType: signingkeys.KeyTypeOpenPGP, PublicKey: parsed[0].PublicKey, Fingerprint: parsed[0].Fingerprint, KeyID: parsed[0].KeyID}}
	}
	env.deps.SigningKeys = staticKeyStore{keys: keys}
	return env, deb
}

func aptStoredRecord(t *testing.T, env *aptMirrorEnv) (signature.Record, bool) {
	t.Helper()
	page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.regA.ID), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range page.Objects {
		if rec, ok, _ := env.deps.Gateway.Signatures.Stored(context.Background(), "t1", o.Key); ok {
			return rec, true
		}
	}
	return signature.Record{}, false
}

// apt updates before it installs, so by the time a package is asked for the
// mirror has served the suite's Release.
func TestAptMirror_PackageIsVerifiedAgainstTheSignedRepository(t *testing.T) {
	env, deb := signedAptEnv(t, true)
	if rec := env.get("/apt/mirror-a/" + aptInRelease); rec.Code != http.StatusOK {
		t.Fatalf("InRelease: status %d", rec.Code)
	}
	if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), deb) {
		t.Fatalf("package: status %d", rec.Code)
	}
	got, ok := aptStoredRecord(t, env)
	if !ok || got.State != signature.StateVerified || got.KeyID == "" {
		t.Fatalf("record = %+v, %v", got, ok)
	}
}

func TestAptMirror_APackageAskedForBeforeAnyReleaseCannotBeChecked(t *testing.T) {
	env, _ := signedAptEnv(t, true)
	if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusOK {
		t.Fatalf("package: status %d", rec.Code)
	}
	got, ok := aptStoredRecord(t, env)
	if !ok || got.State != signature.StateUnverifiable {
		t.Fatalf("record = %+v, %v", got, ok)
	}
}

func TestAptMirror_NoKeysRegisteredRecordsThatItCouldNotCheck(t *testing.T) {
	env, _ := signedAptEnv(t, false)
	_ = env.get("/apt/mirror-a/" + aptInRelease)
	if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusOK {
		t.Fatalf("package: status %d", rec.Code)
	}
	if got, ok := aptStoredRecord(t, env); !ok || got.State != signature.StateUnverifiable || got.Reason == "" {
		t.Fatalf("record = %+v, %v", got, ok)
	}
}

// What the upstream sends for the package is not what its signed index lists:
// it is refused before it is stored, so there is no stored copy to judge.
func TestAptMirror_ASwappedPackageIsRefused(t *testing.T) {
	env, _ := signedAptEnv(t, true)
	env.a.set(aptBashDeb, []byte("!<arch> a different package"))
	_ = env.get("/apt/mirror-a/" + aptInRelease)
	if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusBadGateway {
		t.Fatalf("package: status %d, want 502", rec.Code)
	}
	if _, ok := aptStoredRecord(t, env); ok || env.storage.Len() != 0 {
		t.Fatalf("a refused package left %d objects in the store", env.storage.Len())
	}
}

// The index chain holds a package to what the Release lists whatever the
// Release's signature says; a Release that was altered after it was signed is
// the signature's to catch, and is recorded against the stored package.
func TestAptMirror_APackageOfAnAlteredReleaseIsRecordedInvalid(t *testing.T) {
	env, _ := signedAptEnv(t, true)
	altered := bytes.Replace([]byte(env.a.body(aptInRelease)), []byte("Suite: stable"), []byte("Suite: stablf"), 1)
	env.a.set(aptInRelease, altered)
	_ = env.get("/apt/mirror-a/" + aptInRelease)
	if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusOK {
		t.Fatalf("package: status %d", rec.Code)
	}
	if got, ok := aptStoredRecord(t, env); !ok || got.State != signature.StateInvalid {
		t.Fatalf("record = %+v, %v", got, ok)
	}
}
