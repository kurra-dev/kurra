package registry

import (
	"net/http"
	"testing"
)

func TestMetadataResultFrom_CarriesTheCachingHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	h.Set("ETag", `"abc"`)
	h.Add("Cache-Control", "public")
	h.Add("Cache-Control", "max-age=300")
	h.Set("Age", "12")
	resp := &http.Response{StatusCode: http.StatusOK, Header: h}

	res := MetadataResultFrom(resp, []byte("{}"))
	if res.StatusCode != http.StatusOK || string(res.Body) != "{}" || res.ContentType != "application/json" || res.ETag != `"abc"` {
		t.Fatalf("MetadataResultFrom = %+v", res)
	}
	if res.CacheControl != "public, max-age=300" || res.Age != "12" {
		t.Fatalf("caching headers = %q, Age %q", res.CacheControl, res.Age)
	}

	resp.StatusCode = http.StatusNotModified
	nm := NotModifiedResult(resp)
	if !nm.NotModified || nm.StatusCode != http.StatusNotModified || nm.CacheControl != "public, max-age=300" || nm.Age != "12" || nm.Body != nil {
		t.Fatalf("NotModifiedResult = %+v", nm)
	}
}
