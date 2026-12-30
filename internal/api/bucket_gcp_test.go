package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/bucket"
)

const (
	testKurraGCPAccount  = "kurra@kurra-prod.iam.gserviceaccount.com"
	testTenantGCPAccount = "storage@acme-prod.iam.gserviceaccount.com"
)

func gcpBucketRequest() putBucketRequest {
	return putBucketRequest{Bucket: "acme-kurra", AuthMode: bucket.AuthModeGCPServiceAccount, ServiceAccount: testTenantGCPAccount}
}

func TestValidatePutBucketRequest_GCP(t *testing.T) {
	deps := Deps{GCPServiceAccount: testKurraGCPAccount}
	if details := validatePutBucketRequest(t.Context(), "org-1", deps, gcpBucketRequest()); len(details) != 0 {
		t.Fatalf("a valid gcp bucket was refused: %+v", details)
	}

	fieldsOf := func(details []FieldError) string {
		var names []string
		for _, d := range details {
			names = append(names, d.Field)
		}
		return strings.Join(names, ",")
	}
	cases := []struct {
		name   string
		deps   Deps
		edit   func(*putBucketRequest)
		fields string
	}{
		{"no deployment account", Deps{}, func(*putBucketRequest) {}, "auth_mode"},
		{"bad service account", deps, func(r *putBucketRequest) { r.ServiceAccount = "storage@example.com" }, "service_account"},
		{"shell characters in the account", deps, func(r *putBucketRequest) { r.ServiceAccount = "a'b@x.iam.gserviceaccount.com" }, "service_account"},
		{"kurra's own account", deps, func(r *putBucketRequest) { r.ServiceAccount = testKurraGCPAccount }, "service_account"},
		{"bad bucket name", deps, func(r *putBucketRequest) { r.Bucket = "Acme Kurra" }, "bucket"},
		{"S3 fields refused", deps, func(r *putBucketRequest) {
			r.Region, r.Endpoint, r.AccessKeyID = "us-east-1", "https://s3.example.com", "AKIA"
		}, "region,endpoint,access_key_id"},
		{"account outside gcp mode", deps, func(r *putBucketRequest) {
			*r = putBucketRequest{Bucket: "b", Region: "us-east-1", AuthMode: bucket.AuthModeStatic, AccessKeyID: "AKIA", SecretAccessKey: "s", ServiceAccount: testTenantGCPAccount}
		}, "service_account"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := gcpBucketRequest()
			tc.edit(&req)
			if got := fieldsOf(validatePutBucketRequest(t.Context(), "org-1", tc.deps, req)); got != tc.fields {
				t.Fatalf("refused fields = %q, want %q", got, tc.fields)
			}
		})
	}
}

func TestPutBucket_GCPNeedsTheClaim(t *testing.T) {
	t.Run("a missing claim refuses the save", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		store := &fakeBucketStore{}
		tester := &fakeBucketTester{claimErr: bucket.ErrClaimMissing}
		deps := Deps{Buckets: store, BucketTester: tester, TenantContent: fakeContentChecker{}, Audit: auditLogger, GCPServiceAccount: testKurraGCPAccount}

		rec := bucketAdminRequest(putBucketHandler(deps), http.MethodPut, gcpBucketRequest())
		requireBucketError(t, rec, http.StatusUnprocessableEntity, CodeValidationError)
		if !strings.Contains(rec.Body.String(), bucket.ClaimKey) {
			t.Errorf("body doesn't name the claim object: %s", rec.Body.String())
		}
		if _, err := store.GetBucket(t.Context(), "t1"); !errors.Is(err, bucket.ErrNotFound) {
			t.Fatalf("a refused PUT stored a bucket: %v", err)
		}
		if len(tester.claimed) != 1 || tester.claimed[0].ServiceAccount != testTenantGCPAccount || tester.claimed[0].Name != "acme-kurra" {
			t.Fatalf("claim checked with %+v", tester.claimed)
		}
		if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionBucketRefused {
			t.Fatalf("audit events = %+v, want one refusal", auditStore.events)
		}
	})

	t.Run("a matching claim saves, and an unchanged re-save doesn't check again", func(t *testing.T) {
		store := &fakeBucketStore{}
		tester := &fakeBucketTester{}
		deps := Deps{Buckets: store, BucketTester: tester, TenantContent: fakeContentChecker{}, GCPServiceAccount: testKurraGCPAccount}

		rec := bucketAdminRequest(putBucketHandler(deps), http.MethodPut, gcpBucketRequest())
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d (body: %s)", rec.Code, rec.Body.String())
		}
		var got bucketResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.ServiceAccount != testTenantGCPAccount || got.GCPSetup == nil || got.GCPSetup.ClaimValue != "t1" {
			t.Fatalf("response = %+v", got)
		}
		if rec := bucketAdminRequest(putBucketHandler(deps), http.MethodPut, gcpBucketRequest()); rec.Code != http.StatusOK {
			t.Fatalf("re-save: status = %d (body: %s)", rec.Code, rec.Body.String())
		}
		if len(tester.claimed) != 1 {
			t.Fatalf("claim checked %d times, want once", len(tester.claimed))
		}

		changed := gcpBucketRequest()
		changed.ServiceAccount = "other@acme-prod.iam.gserviceaccount.com"
		if rec := bucketAdminRequest(putBucketHandler(deps), http.MethodPut, changed); rec.Code != http.StatusOK {
			t.Fatalf("changed account: status = %d (body: %s)", rec.Code, rec.Body.String())
		}
		if len(tester.claimed) != 2 {
			t.Fatalf("a changed service account wasn't checked again")
		}
	})

	t.Run("another tenant's GCS bucket is refused before any claim check", func(t *testing.T) {
		store := &fakeBucketStore{byTenant: map[string]bucket.Bucket{
			"t2": {TenantID: "t2", Name: "acme-kurra", AuthMode: bucket.AuthModeGCPServiceAccount, ServiceAccount: testTenantGCPAccount},
		}}
		tester := &fakeBucketTester{}
		deps := Deps{Buckets: store, BucketTester: tester, TenantContent: fakeContentChecker{}, GCPServiceAccount: testKurraGCPAccount}
		requireBucketError(t, bucketAdminRequest(putBucketHandler(deps), http.MethodPut, gcpBucketRequest()), http.StatusConflict, CodeConflict)
		if len(tester.claimed) != 0 {
			t.Fatalf("claim checked for a bucket another tenant uses")
		}
	})
}

func TestGCPSetup(t *testing.T) {
	deps := Deps{GCPServiceAccount: testKurraGCPAccount}
	rec := bucketAdminRequest(gcpSetupHandler(deps), http.MethodPost, gcpSetupRequest{Bucket: "acme-kurra", ServiceAccount: testTenantGCPAccount})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (body: %s)", rec.Code, rec.Body.String())
	}
	var got gcpSetupResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"gcloud iam service-accounts add-iam-policy-binding " + testTenantGCPAccount + " --project=acme-prod --member=serviceAccount:" + testKurraGCPAccount + " --role=roles/iam.serviceAccountTokenCreator",
		"gcloud storage buckets add-iam-policy-binding gs://acme-kurra --member=serviceAccount:" + testTenantGCPAccount + " --role=roles/storage.objectUser",
		"printf '%s' 't1' | gcloud storage cp - gs://acme-kurra/.kurra/claim",
	}
	if strings.Join(got.Commands, "\n") != strings.Join(want, "\n") || got.ClaimValue != "t1" || got.KurraServiceAccount != testKurraGCPAccount {
		t.Fatalf("setup = %+v", got)
	}

	requireBucketError(t, bucketAdminRequest(gcpSetupHandler(Deps{}), http.MethodPost, gcpSetupRequest{Bucket: "acme-kurra", ServiceAccount: testTenantGCPAccount}),
		http.StatusUnprocessableEntity, CodeValidationError)
	requireBucketError(t, bucketAdminRequest(gcpSetupHandler(deps), http.MethodPost, gcpSetupRequest{Bucket: "acme;rm", ServiceAccount: testTenantGCPAccount}),
		http.StatusUnprocessableEntity, CodeValidationError)
	requireBucketError(t, bucketAdminRequest(gcpSetupHandler(deps), http.MethodPost, gcpSetupRequest{Bucket: "acme-kurra", ServiceAccount: testKurraGCPAccount}),
		http.StatusUnprocessableEntity, CodeValidationError)
}

func TestDescribeMarkerError_Claim(t *testing.T) {
	if msg := describeMarkerError(bucket.ErrClaimMismatch); !strings.Contains(msg, "another tenant") {
		t.Errorf("mismatch: %q", msg)
	}
	if msg := describeBucketTestError(errors.New("impersonate: status code 403: denied")); !strings.Contains(msg, "serviceAccountTokenCreator") {
		t.Errorf("impersonation: %q", msg)
	}
}
