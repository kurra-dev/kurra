package netallowlist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/orgaccess/orgaccesstest"
)

const listPath = "/api/v1/organizations/org1/network-allowlist"

type recordingAudit struct {
	audit.Store
	mu     sync.Mutex
	events []audit.Event
}

func (r *recordingAudit) Record(ctx context.Context, e audit.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	return nil
}

func newAuditedServer(store Store) (http.Handler, *recordingAudit) {
	rec := &recordingAudit{}
	logger := audit.NewLogger(slog.New(slog.DiscardHandler), rec)
	return newServer(store, "org1", orgaccesstest.Owner("org1", testUser), nil, logger), rec
}

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details []struct {
			Field string `json:"field"`
		} `json:"details"`
	} `json:"error"`
}

func decodeError(t *testing.T, body []byte) errorBody {
	t.Helper()
	var e errorBody
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("decode error body %s: %v", body, err)
	}
	return e
}

func TestCreate_Validation(t *testing.T) {
	for name, tc := range map[string]struct {
		req       createEntryRequest
		wantField string
	}{
		"empty prefix":     {createEntryRequest{Prefix: " "}, "prefix"},
		"all of ipv4":      {createEntryRequest{Prefix: "0.0.0.0/0"}, "prefix"},
		"all of ipv6":      {createEntryRequest{Prefix: "::/0"}, "prefix"},
		"public range":     {createEntryRequest{Prefix: "8.8.8.0/24"}, "prefix"},
		"metadata":         {createEntryRequest{Prefix: "169.254.169.254"}, "prefix"},
		"broad link-local": {createEntryRequest{Prefix: "169.254.0.0/16"}, "prefix"},
		"ecs credentials":  {createEntryRequest{Prefix: "169.254.170.0/24"}, "prefix"},
		"aws ipv6 dns":     {createEntryRequest{Prefix: "fd00:ec2::253"}, "prefix"},
		"gce ipv6":         {createEntryRequest{Prefix: "fd20:ce::254"}, "prefix"},
		"azure wireserver": {createEntryRequest{Prefix: "168.63.129.16"}, "prefix"},
		"metadata name":    {createEntryRequest{Prefix: "metadata.google.internal"}, "prefix"},
		"bad host":         {createEntryRequest{Prefix: "bad host!"}, "prefix"},
		"long description": {createEntryRequest{Prefix: "10.1.0.0/16", Description: strings.Repeat("x", MaxDescriptionLength+1)}, "description"},
	} {
		t.Run(name, func(t *testing.T) {
			store := newFakeStore()
			router := newTestServer(store, "org1")
			rec := doRequest(t, router, http.MethodPost, listPath, tc.req)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (%s)", rec.Code, rec.Body.String())
			}
			e := decodeError(t, rec.Body.Bytes())
			if e.Error.Code != "validation_error" || len(e.Error.Details) != 1 || e.Error.Details[0].Field != tc.wantField {
				t.Fatalf("error = %+v, want validation_error on %q", e, tc.wantField)
			}
			if len(store.byOrg["org1"]) != 0 {
				t.Fatalf("an invalid entry must not persist")
			}
		})
	}
}

func TestCreate_NormalisesAndTrims(t *testing.T) {
	store := newFakeStore()
	router := newTestServer(store, "org1")

	rec := doRequest(t, router, http.MethodPost, listPath, createEntryRequest{Prefix: " 10.20.5.1 ", Description: "  host  "})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	var got entryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Prefix != "10.20.5.1/32" || got.Description != "host" {
		t.Fatalf("entry = %+v, want canonical /32 and trimmed description", got)
	}

	// The same range in another spelling is a duplicate on the prefix field.
	rec = doRequest(t, router, http.MethodPost, listPath, createEntryRequest{Prefix: "10.20.5.1/32"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate status = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
	if e := decodeError(t, rec.Body.Bytes()); len(e.Error.Details) != 1 || e.Error.Details[0].Field != "prefix" {
		t.Fatalf("duplicate error = %+v, want a detail on prefix", e)
	}
}

func TestCreate_EntryCap(t *testing.T) {
	store := newFakeStore()
	for i := range MaxEntriesPerOrganization {
		store.byOrg["org1"] = append(store.byOrg["org1"], Entry{ID: fmt.Sprint("e", i), OrganizationID: "org1", Prefix: fmt.Sprintf("10.%d.0.0/16", i)})
	}
	router := newTestServer(store, "org1")
	rec := doRequest(t, router, http.MethodPost, listPath, createEntryRequest{Prefix: "172.16.0.0/16"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (%s)", rec.Code, rec.Body.String())
	}
	if e := decodeError(t, rec.Body.Bytes()); e.Error.Code != "quota_exceeded" {
		t.Fatalf("code = %q, want quota_exceeded", e.Error.Code)
	}
}

func TestList_ShapeAndOrder(t *testing.T) {
	store := newFakeStore()
	store.byOrg["org1"] = []Entry{{ID: "a", OrganizationID: "org1", Prefix: "10.0.0.0/8", CreatedBy: "u1", CreatedByName: "Ada"}}
	router := newTestServer(store, "org1")
	rec := doRequest(t, router, http.MethodGet, listPath, nil)
	var body struct {
		Data []entryResponse `json:"data"`
		Meta struct {
			Total int `json:"total"`
			Limit int `json:"limit"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Meta.Total != 1 || body.Meta.Limit != MaxEntriesPerOrganization || body.Data[0].CreatedByName != "Ada" {
		t.Fatalf("list = %+v", body)
	}
}

func TestAudit_CreateAndDeleteCarryThePrefix(t *testing.T) {
	store := newFakeStore()
	router, rec := newAuditedServer(store)

	r := doRequest(t, router, http.MethodPost, listPath, createEntryRequest{Prefix: "10.20.0.0/16", Description: "artifactory"})
	if r.Code != http.StatusCreated {
		t.Fatalf("create status = %d (%s)", r.Code, r.Body.String())
	}
	var created entryResponse
	if err := json.Unmarshal(r.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if r := doRequest(t, router, http.MethodDelete, listPath+"/"+created.ID, nil); r.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d", r.Code)
	}

	if len(rec.events) != 2 {
		t.Fatalf("events = %+v, want create then delete", rec.events)
	}
	for i, action := range []string{audit.ActionNetworkAllowlistCreate, audit.ActionNetworkAllowlistDelete} {
		e := rec.events[i]
		if e.Action != action || e.Actor != testUser || e.OrganizationID != "org1" || e.Detail != "10.20.0.0/16" ||
			e.Metadata["prefix"] != "10.20.0.0/16" || e.Metadata["description"] != "artifactory" || e.Metadata["entry_id"] != created.ID {
			t.Fatalf("event %d = %+v", i, e)
		}
	}
}

// fakeProfiles answers ResolveProfile from a map; a user absent from it is
// unknown to the provider, and a user in failing makes the lookup error.
type fakeProfiles struct {
	names   map[string]string
	failing map[string]bool
}

func (f fakeProfiles) ResolveProfile(_ context.Context, userID string) (api.Profile, bool, error) {
	if f.failing[userID] {
		return api.Profile{}, false, errors.New("provider down")
	}
	name, ok := f.names[userID]
	return api.Profile{Name: name}, ok, nil
}

// The store sees core tables only. A creator provisioned by another login
// provider is named through the profile resolver, on list and on create.
func TestCreatedByName_FilledFromTheProfileResolver(t *testing.T) {
	store := newFakeStore()
	store.byOrg["org1"] = []Entry{
		{ID: "a", OrganizationID: "org1", Prefix: "10.0.0.0/8", CreatedBy: "sso-user", CreatedByName: "sso@example.com"},
		{ID: "b", OrganizationID: "org1", Prefix: "10.1.0.0/16", CreatedBy: "unknown-user", CreatedByName: "unknown@example.com"},
		{ID: "c", OrganizationID: "org1", Prefix: "10.2.0.0/16", CreatedBy: "broken-user", CreatedByName: "broken@example.com"},
		{ID: "d", OrganizationID: "org1", Prefix: "10.3.0.0/16"},
	}
	profiles := fakeProfiles{names: map[string]string{"sso-user": "Grace Hopper", testUser: "Ada Lovelace"}, failing: map[string]bool{"broken-user": true}}
	router := newServer(store, "org1", orgaccesstest.Owner("org1", testUser), profiles, nil)

	rec := doRequest(t, router, http.MethodGet, listPath, nil)
	var list struct {
		Data []entryResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range list.Data {
		got = append(got, e.CreatedByName)
	}
	want := []string{"Grace Hopper", "unknown@example.com", "broken@example.com", ""}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("list names = %q, want %q (resolved, kept for an unknown user, kept on a lookup error, empty without a creator)", got, want)
	}

	rec = doRequest(t, router, http.MethodPost, listPath, createEntryRequest{Prefix: "10.9.0.0/16"})
	var created entryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusCreated || created.CreatedByName != "Ada Lovelace" {
		t.Fatalf("create = %d %+v, want 201 named by the resolver", rec.Code, created)
	}
}

func TestAudit_RefusedWritesRecordNothing(t *testing.T) {
	router, rec := newAuditedServer(newFakeStore())
	doRequest(t, router, http.MethodPost, listPath, createEntryRequest{Prefix: "0.0.0.0/0"})
	if len(rec.events) != 0 {
		t.Fatalf("refused writes must not be audited as changes: %+v", rec.events)
	}
}
