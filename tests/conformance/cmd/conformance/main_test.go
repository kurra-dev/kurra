package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestCSV(t *testing.T) {
	if got := csv(" a, b ,,c "); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("csv = %q", got)
	}
	if got := csv(""); len(got) != 0 {
		t.Fatalf("csv(empty) = %q", got)
	}
}

func TestList(t *testing.T) {
	var out bytes.Buffer
	for arg, want := range map[string]string{
		"ecosystems": "npm",
		"clients":    "npm 11\tnode:24",
		"scenarios":  "cache-hit",
	} {
		out.Reset()
		if err := list([]string{arg}, &out); err != nil {
			t.Fatalf("list %s: %v", arg, err)
		}
		if !strings.Contains(out.String(), want) {
			t.Errorf("list %s lacks %q:\n%s", arg, want, out.String())
		}
	}
	if err := list([]string{"bogus"}, &out); err == nil {
		t.Error("list bogus succeeded")
	}
}

func TestTestRequiresASelection(t *testing.T) {
	var out, errb bytes.Buffer
	err := test(nil, &out, &errb)
	if err == nil || !strings.Contains(err.Error(), "--all") {
		t.Fatalf("err = %v", err)
	}
}

func TestTestRejectsUnknownFormatAndEmptySelection(t *testing.T) {
	var out, errb bytes.Buffer
	if err := test([]string{"--all", "--format", "xml"}, &out, &errb); err == nil || !strings.Contains(err.Error(), "format") {
		t.Errorf("format err = %v", err)
	}
	if err := test([]string{"--ecosystem", "cobol"}, &out, &errb); err == nil || !strings.Contains(err.Error(), "no cells") {
		t.Errorf("selection err = %v", err)
	}
}

func TestRunDispatch(t *testing.T) {
	var out, errb bytes.Buffer
	if err := run(nil, &out, &errb); err == nil {
		t.Error("no args should print usage as an error")
	}
	if err := run([]string{"frobnicate"}, &out, &errb); err == nil {
		t.Error("unknown command accepted")
	}
	if err := run([]string{"help"}, &out, &errb); err != nil || !strings.Contains(out.String(), "conformance test") {
		t.Errorf("help: %v %q", err, out.String())
	}
}
