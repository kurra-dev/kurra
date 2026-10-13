//go:build enterprise

package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/enterprise/licensecompliance"
	"github.com/kurra-dev/kurra/internal/registry/composer"
)

// packagistBaseURL is the public Composer repository the license check reads.
const packagistBaseURL = "https://repo.packagist.org"

// maxPackagistDocument bounds a package document: the largest are a few
// megabytes (every version of a package with a long history).
const maxPackagistDocument int64 = 32 << 20

// packagistLicenseFetcher implements licensecompliance.LicenseFetcher for
// Composer from Packagist's own package documents (p2/<vendor>/<package>.json),
// the first-party source: Composer requires a package's license to be SPDX
// identifiers (or "proprietary"), so no normalizing aggregator is needed. Like
// the other fetchers it reads the public registry anonymously, because its
// result feeds a cache that every tenant's request reads. A package that
// exists only on a private repository has no license here and is not evaluated.
//
// A package's tagged releases are in one document and its branches (dev-main,
// 1.x-dev) in a second, "<package>~dev.json"; the release document is read first.
type packagistLicenseFetcher struct {
	client  *http.Client
	baseURL string // packagistBaseURL in production; overridden by tests.
}

// newPackagistLicenseFetcher builds the fetcher; timeout <= 0 uses
// defaultDepsDevTimeout, the bound for any one external license request.
func newPackagistLicenseFetcher(timeout time.Duration) *packagistLicenseFetcher {
	if timeout <= 0 {
		timeout = defaultDepsDevTimeout
	}
	return &packagistLicenseFetcher{client: &http.Client{Timeout: timeout}, baseURL: packagistBaseURL}
}

// FetchLicense implements licensecompliance.LicenseFetcher. A document or
// version that is not there, or states no license, is found=false and no error:
// nothing to evaluate. Several licenses are joined with " OR ", as Composer
// means them (the package may be used under any one).
func (f *packagistLicenseFetcher) FetchLicense(ctx context.Context, name, version string) (string, bool, error) {
	vendor, pkg, ok := strings.Cut(strings.ToLower(strings.TrimSpace(name)), "/")
	if !ok || vendor == "" || pkg == "" || strings.Contains(pkg, "/") {
		return "", false, nil
	}
	for _, suffix := range []string{"", "~dev"} {
		doc := fmt.Sprintf("%s/p2/%s/%s%s.json", f.baseURL, url.PathEscape(vendor), url.PathEscape(pkg), suffix)
		body, status, err := f.get(ctx, doc)
		if err != nil {
			return "", false, err
		}
		if status != http.StatusOK {
			continue
		}
		licenses, found, err := composer.Licenses(body, vendor+"/"+pkg, version)
		if err != nil {
			return "", false, fmt.Errorf("licensecompliance: %w", err)
		}
		if found {
			return strings.Join(licenses, " OR "), true, nil
		}
	}
	return "", false, nil
}

func (f *packagistLicenseFetcher) get(ctx context.Context, target string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("licensecompliance: build packagist request: %w", err)
	}
	res, err := f.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("licensecompliance: packagist fetch: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, res.StatusCode, nil
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxPackagistDocument))
	if err != nil {
		return nil, 0, fmt.Errorf("licensecompliance: read packagist response: %w", err)
	}
	return body, res.StatusCode, nil
}

var _ licensecompliance.LicenseFetcher = (*packagistLicenseFetcher)(nil)
