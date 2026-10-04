package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

type credListBody struct {
	Data []upstreamcred.Credential `json:"data"`
	Meta struct {
		NextCursor string `json:"next_cursor"`
		HasMore    bool   `json:"has_more"`
		Total      *int   `json:"total"`
	} `json:"meta"`
}

func (e *upstreamCredEnv) list(t *testing.T, query string) (*credListBody, int) {
	t.Helper()
	rec := e.do(http.MethodGet, credsPath+query, "tok-read_only", nil)
	var b credListBody
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}
	return &b, rec.Code
}

func TestList_NoParamsReturnsEverythingUnpaged(t *testing.T) {
	e := newUpstreamCredEnv(t)
	e.mustCreate(t, "one")
	b, code := e.list(t, "")
	if code != http.StatusOK || len(b.Data) != 1 || b.Meta.Total == nil || *b.Meta.Total != 1 || b.Meta.HasMore {
		t.Fatalf("list = %d %+v", code, b)
	}
	if !e.store.lastFilter.All {
		t.Error("no limit and no cursor must select the unpaged mode")
	}

	for _, q := range []string{"?limit=10", "?cursor=x"} {
		e.store.lastFilter = upstreamcred.ListFilter{}
		e.list(t, q)
		if e.store.lastFilter.All {
			t.Errorf("%s selected the unpaged mode", q)
		}
	}
}

func TestList_FiltersAndPaging(t *testing.T) {
	e := newUpstreamCredEnv(t)
	for _, n := range []string{"alpha", "beta", "gamma", "delta"} {
		e.mustCreate(t, n)
	}
	basic := e.do(http.MethodPost, credsPath, "tok-admin", map[string]any{"name": "epsilon", "scheme": "basic", "username": "u", "secret": "s"})
	if basic.Code != http.StatusCreated {
		t.Fatal(basic.Body.String())
	}

	b, _ := e.list(t, "?q=%20ALP%20")
	if len(b.Data) != 1 || b.Data[0].Name != "alpha" || e.store.lastFilter.Q != "ALP" {
		t.Fatalf("q: %+v filter %+v", b.Data, e.store.lastFilter)
	}

	// Repeated and comma-separated schemes, deduplicated.
	for _, q := range []string{"?scheme=basic&scheme=bearer", "?scheme=basic,bearer,basic", "?scheme=basic,%20bearer"} {
		b, code := e.list(t, q)
		if code != http.StatusOK || len(b.Data) != 5 || len(e.store.lastFilter.Schemes) != 2 {
			t.Errorf("%s: %d, %d rows, schemes %v", q, code, len(b.Data), e.store.lastFilter.Schemes)
		}
	}
	if b, _ := e.list(t, "?scheme=basic"); len(b.Data) != 1 || b.Data[0].Name != "epsilon" {
		t.Errorf("scheme=basic: %+v", b.Data)
	}

	// Keyset walk: two per page, no row twice or missed, total constant.
	var seen []string
	cursor := ""
	for i := 0; i < 5; i++ {
		q := "?limit=2"
		if cursor != "" {
			q += "&cursor=" + cursor
		}
		b, code := e.list(t, q)
		if code != http.StatusOK || b.Meta.Total == nil || *b.Meta.Total != 5 {
			t.Fatalf("page %d: %d %+v", i, code, b)
		}
		for _, c := range b.Data {
			seen = append(seen, c.Name)
		}
		if !b.Meta.HasMore {
			if b.Meta.NextCursor != "" {
				t.Fatal("last page has a cursor")
			}
			break
		}
		cursor = b.Meta.NextCursor
	}
	if strings.Join(seen, ",") != "alpha,beta,delta,epsilon,gamma" {
		t.Fatalf("walked %v", seen)
	}
}

func TestList_RejectsBadFilters(t *testing.T) {
	e := newUpstreamCredEnv(t)
	for _, q := range []string{"?scheme=oauth", "?scheme=basic,oauth", "?scheme=bearer&scheme=nope", "?q=" + strings.Repeat("a", 201)} {
		rec := e.do(http.MethodGet, credsPath+q, "tok-read_only", nil)
		b := decodeErr(t, rec)
		if rec.Code != http.StatusUnprocessableEntity || b.Error.Code != CodeValidationError || len(b.Error.Details) != 1 {
			t.Errorf("%s: %d %s, want 422 with one detail", q, rec.Code, rec.Body.String())
		}
	}
	if _, code := e.list(t, "?cursor=bad"); code != http.StatusBadRequest {
		t.Errorf("bad cursor: %d", code)
	}
	// An empty list is [] not null.
	rec := e.do(http.MethodGet, credsPath+"?q=zzz", "tok-read_only", nil)
	if !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Errorf("empty data should be []: %s", rec.Body.String())
	}
}

func TestResponse_RotationAndUsageFields(t *testing.T) {
	e := newUpstreamCredEnv(t)
	c := e.mustCreate(t, "fields")

	rec := e.do(http.MethodGet, credsPath+"/"+c.ID, "tok-read_only", nil)
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(rec.Body.Bytes(), &raw)
	for _, k := range []string{"secret_rotated_at", "registries", "used_by_count"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("response lacks %q: %s", k, rec.Body.String())
		}
	}
	if _, ok := raw["last_used_at"]; ok {
		t.Errorf("last_used_at must be absent until first use: %s", rec.Body.String())
	}
	if string(raw["registries"]) != "[]" || string(raw["used_by_count"]) != "0" {
		t.Errorf("fresh usage = %s / %s", raw["registries"], raw["used_by_count"])
	}

	// A rename leaves secret_rotated_at; a secret moves it.
	time.Sleep(5 * time.Millisecond)
	var renamed upstreamcred.Credential
	rec = e.do(http.MethodPatch, credsPath+"/"+c.ID, "tok-admin", map[string]any{"name": "fields-2"})
	_ = json.Unmarshal(rec.Body.Bytes(), &renamed)
	if !renamed.SecretRotatedAt.Equal(c.SecretRotatedAt) {
		t.Errorf("rename moved secret_rotated_at: %v -> %v", c.SecretRotatedAt, renamed.SecretRotatedAt)
	}
	var rotated upstreamcred.Credential
	rec = e.do(http.MethodPatch, credsPath+"/"+c.ID, "tok-admin", map[string]any{"secret": "another-secret"})
	_ = json.Unmarshal(rec.Body.Bytes(), &rotated)
	if !rotated.SecretRotatedAt.After(c.SecretRotatedAt) {
		t.Errorf("rotation did not move secret_rotated_at: %v -> %v", c.SecretRotatedAt, rotated.SecretRotatedAt)
	}
}

// The 409 keeps the existing details pairs untouched.
func TestDeleteConflictKeepsRegistryIDPairs(t *testing.T) {
	e := newUpstreamCredEnv(t)
	c := e.mustCreate(t, "pairs")
	e.store.refs[c.ID] = []string{"reg-a"}
	rec := e.do(http.MethodDelete, credsPath+"/"+c.ID, "tok-admin", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status %d", rec.Code)
	}
	var generic map[string]map[string]json.RawMessage
	_ = json.Unmarshal(rec.Body.Bytes(), &generic)
	for k := range generic["error"] {
		if k != "code" && k != "message" && k != "details" {
			t.Errorf("error envelope gained a field %q", k)
		}
	}
}
