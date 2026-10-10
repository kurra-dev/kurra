package nuget

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	repoCertsTTL   = time.Hour
	repoCertsMax   = 1 << 20
	repoCertsKeep  = 7 * 24 * time.Hour
	repoCertsCache = 256
	// oidSHA256Fingerprint keys a certificate's SHA-256 fingerprint in the list.
	oidSHA256Fingerprint = "2.16.840.1.101.3.4.2.1"
)

// repoCerts are the certificates a feed says it signs its packages with.
type repoCerts struct {
	// fingerprints are the SHA-256 fingerprints, lowercase hex.
	fingerprints map[string]bool
	// allSigned is whether the feed claims every package is signed.
	allSigned bool
}

type repoCertsEntry struct {
	certs repoCerts
	at    time.Time
}

var (
	repoCertsMu    sync.Mutex
	repoCertsStore = map[string]repoCertsEntry{}
)

// parseRepoCerts reads the feed's repository signature document.
func parseRepoCerts(body []byte) (repoCerts, error) {
	var doc struct {
		AllRepositorySigned bool `json:"allRepositorySigned"`
		SigningCertificates []struct {
			Fingerprints map[string]string `json:"fingerprints"`
		} `json:"signingCertificates"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return repoCerts{}, fmt.Errorf("nuget: invalid repository signatures document: %w", err)
	}
	out := repoCerts{fingerprints: map[string]bool{}, allSigned: doc.AllRepositorySigned}
	for _, c := range doc.SigningCertificates {
		if fp := strings.ToLower(strings.TrimSpace(c.Fingerprints[oidSHA256Fingerprint])); fp != "" {
			out.fingerprints[fp] = true
		}
	}
	if len(out.fingerprints) == 0 {
		return repoCerts{}, fmt.Errorf("nuget: the repository signatures document names no certificate")
	}
	return out, nil
}

// repositoryCerts returns the certificates the feed at url signs with. The list
// is the trust anchor, read over the same connection as the feed itself, as
// NuGet's own client does. It is kept for an hour, and the last list read is
// used if a refresh fails, for at most a week: a certificate the feed withdraws
// stays trusted here no longer than that outage lasts.
func (a *Adapter) repositoryCerts(ctx context.Context, url string) (repoCerts, error) {
	repoCertsMu.Lock()
	e, have := repoCertsStore[url]
	repoCertsMu.Unlock()
	if have && time.Since(e.at) < repoCertsTTL {
		return e.certs, nil
	}

	certs, err := a.fetchRepoCerts(ctx, url)
	if err != nil {
		if have && time.Since(e.at) < repoCertsKeep {
			return e.certs, nil
		}
		return repoCerts{}, err
	}
	repoCertsMu.Lock()
	if len(repoCertsStore) >= repoCertsCache {
		clear(repoCertsStore)
	}
	repoCertsStore[url] = repoCertsEntry{certs: certs, at: time.Now()}
	repoCertsMu.Unlock()
	return certs, nil
}

func (a *Adapter) fetchRepoCerts(ctx context.Context, url string) (repoCerts, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return repoCerts{}, err
	}
	resp, err := a.Client.Do(req)
	if err != nil {
		return repoCerts{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return repoCerts{}, fmt.Errorf("nuget: repository signatures: upstream status %d", resp.StatusCode)
	}
	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, repoCertsMax)
	if err != nil {
		return repoCerts{}, err
	}
	return parseRepoCerts(body)
}
