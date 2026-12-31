package main

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"testing"
)

// Only homebrew/core formulae are kept, in the analytics' order.
func TestHomebrewSource_KeepsCoreFormulae(t *testing.T) {
	c := stub(t, "https://formulae.brew.sh", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/analytics/install-on-request/365d.json" {
			t.Errorf("request %s", r.URL)
		}
		fmt.Fprint(w, `{"category":"formula_install_on_request","items":[
			{"number":1,"formula":"gh","count":"2,293,360"},
			{"number":2,"formula":"anomalyco/tap/opencode","count":"276,176"},
			{"number":3,"formula":"python@3.13","count":"204,684"},
			{"number":4,"formula":"node","count":"9"}]}`)
	})
	got, err := sources["homebrew"].List(context.Background(), c, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"gh", "python@3.13", "node"}; !reflect.DeepEqual(names(got), want) {
		t.Errorf("names = %v, want %v", names(got), want)
	}
	if got[0].Weight != 2293360 {
		t.Errorf("weight = %d", got[0].Weight)
	}
	if got, _ := sources["homebrew"].List(context.Background(), c, 1, 1); !reflect.DeepEqual(names(got), []string{"python@3.13"}) {
		t.Errorf("window = %v", names(got))
	}
}

func TestHomebrewSource_AnUnreadableListIsAnError(t *testing.T) {
	c := stub(t, "https://formulae.brew.sh", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"items":[]}`)
	})
	if _, err := sources["homebrew"].List(context.Background(), c, 0, 10); err == nil {
		t.Error("no error for analytics with no formulae")
	}
}
