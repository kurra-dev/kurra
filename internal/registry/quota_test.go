package registry

import (
	"context"
	"net/http"
	"testing"
)

type recordingQuotaObserver struct{ lastHeaders http.Header }

func (r *recordingQuotaObserver) ObserveQuota(headers http.Header) { r.lastHeaders = headers }

func TestQuotaObserverFromContext_RoundTrip(t *testing.T) {
	observer := &recordingQuotaObserver{}
	ctx := WithQuotaObserver(context.Background(), observer)

	got, ok := QuotaObserverFromContext(ctx)
	if !ok {
		t.Fatal("QuotaObserverFromContext: ok=false, want true")
	}
	h := make(http.Header)
	h.Set("RateLimit-Remaining", "1;w=60")
	got.ObserveQuota(h)
	if observer.lastHeaders.Get("RateLimit-Remaining") != "1;w=60" {
		t.Fatal("ObserveQuota didn't reach the original observer through the context round-trip")
	}
}

func TestQuotaObserverFromContext_AbsentByDefault(t *testing.T) {
	_, ok := QuotaObserverFromContext(context.Background())
	if ok {
		t.Fatal("QuotaObserverFromContext on a plain context: ok=true, want false")
	}
}
