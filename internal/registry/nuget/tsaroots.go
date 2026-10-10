package nuget

import (
	"crypto/sha256"
	"crypto/x509"
	"embed"
	"encoding/hex"
	"sync"
)

// The timestamp authorities nuget.org signs with are not ones an operating
// system can be relied on to trust: the Symantec/VeriSign root behind every
// repository signature from the first years has been removed from the stores
// of macOS and most Linux distributions, yet those signatures are still good.
// NuGet's own client ships its own list for the same reason. These are the
// roots of the authorities nuget.org has used (VeriSign, then DigiCert) and the
// other DigiCert roots it could move to, each pinned by fingerprint so that a
// replaced file is ignored rather than trusted.
//
//go:embed tsaroots/*.crt
var tsaRootFiles embed.FS

// tsaRootFingerprints are the SHA-256 fingerprints of the roots that may be
// embedded, lowercase hex.
var tsaRootFingerprints = map[string]string{
	"2399561127a57125de8cefea610ddf2fa078b5c8067f4e828290bfb860e84b3c": "VeriSign Universal Root Certification Authority",
	"3e9099b5015e8f486c00bcea9d111ee721faba355a89bcf1df69561e3dc6325c": "DigiCert Assured ID Root CA",
	"4348a0e9444c78cb265e058d5e8944b4d84f9662bd26db257f8934a443c70161": "DigiCert Global Root CA",
	"cb3ccbb76031e5e0138f8dd39a23f9de47ffc35e43c1144cea27d46a5ab1cb5f": "DigiCert Global Root G2",
	"552f7bdcf1a7af9e6ce672017f4f12abf77240c78e761ac203d1d9d20ac89988": "DigiCert Trusted Root G4",
}

var (
	tsaRootsOnce sync.Once
	tsaRootsPool *x509.CertPool
)

// embeddedTimestampRoots is the pool of the embedded roots whose fingerprints
// are pinned.
func embeddedTimestampRoots() *x509.CertPool {
	tsaRootsOnce.Do(func() {
		tsaRootsPool = x509.NewCertPool()
		entries, err := tsaRootFiles.ReadDir("tsaroots")
		if err != nil {
			return
		}
		for _, e := range entries {
			der, err := tsaRootFiles.ReadFile("tsaroots/" + e.Name())
			if err != nil {
				continue
			}
			sum := sha256.Sum256(der)
			if _, pinned := tsaRootFingerprints[hex.EncodeToString(sum[:])]; !pinned {
				continue
			}
			if cert, err := x509.ParseCertificate(der); err == nil {
				tsaRootsPool.AddCert(cert)
			}
		}
	})
	return tsaRootsPool
}
