package reporting

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/redact"
)

func sample() []engine.Result {
	redact.Reset()
	redact.Register("kurra_tok_123456")
	return []engine.Result{
		{Ecosystem: "npm", Client: "npm", Version: "11", Scenario: "install-package", Category: "install", Status: engine.StatusPass, Duration: 2 * time.Second},
		{Ecosystem: "npm", Client: "npm", Version: "10", Scenario: "install-package", Category: "install", Status: engine.StatusPass, Duration: time.Second},
		{Ecosystem: "npm", Client: "npm", Version: "10", Scenario: "cache-hit", Category: "cache", Status: engine.StatusFail, Duration: time.Second,
			Message: "\nExpected:\n  token kurra_tok_123456 <ok>\n", Artifacts: "out/x"},
		{Ecosystem: "npm", Client: "npm", Version: "11", Scenario: "cache-hit", Category: "cache", Status: engine.StatusSkip, Message: "client lacks capability: auth"},
	}
}

func TestCountAndSummary(t *testing.T) {
	rs := sample()
	if got := Count(rs); got != (Totals{Passed: 2, Failed: 1, Skipped: 1}) {
		t.Fatalf("Count = %+v", got)
	}
	s := Summary(rs)
	for _, want := range []string{"Passed: 2", "Failed: 1", "Skipped: 1", "npm/npm@10", "cache-hit", "artifacts: out/x"} {
		if !strings.Contains(s, want) {
			t.Errorf("summary lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "kurra_tok_123456") {
		t.Errorf("summary leaks a secret:\n%s", s)
	}
}

func TestSummaryOmitsFailuresWhenGreen(t *testing.T) {
	s := Summary([]engine.Result{{Status: engine.StatusPass}})
	if strings.Contains(s, "Failures") {
		t.Fatalf("unexpected failures section:\n%s", s)
	}
}

func TestWriteJSON(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteJSON(&buf, sample()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "kurra_tok_123456") {
		t.Fatal("JSON leaks a secret")
	}
	var rep JSONReport
	if err := json.Unmarshal(buf.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Totals.Failed != 1 || len(rep.Results) != 4 {
		t.Fatalf("report = %+v", rep.Totals)
	}
	// npm 10 sorts before npm 11.
	if rep.Results[0].Version != "10" || rep.Results[len(rep.Results)-1].Version != "11" {
		t.Fatalf("results not ordered by version: %+v", rep.Results)
	}
}

func TestWriteJUnit(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteJUnit(&buf, sample()); err != nil {
		t.Fatal(err)
	}
	var doc junitSuites
	if err := xml.Unmarshal(buf.Bytes(), &doc); err != nil {
		t.Fatalf("invalid XML: %v\n%s", err, buf.String())
	}
	if doc.Tests != 4 || doc.Failed != 1 || doc.Skipped != 1 || len(doc.Suites) != 2 {
		t.Fatalf("doc = %+v", doc)
	}
	if doc.Suites[0].Name != "npm/npm@10" {
		t.Fatalf("suite order: %s", doc.Suites[0].Name)
	}
	var failure *junitFailure
	for _, c := range doc.Suites[0].Cases {
		if c.Failure != nil {
			failure = c.Failure
		}
	}
	if failure == nil || failure.Message != "Expected:" {
		t.Fatalf("failure = %+v", failure)
	}
	if strings.Contains(buf.String(), "kurra_tok_123456") {
		t.Fatal("JUnit leaks a secret")
	}
}

func TestMatrix(t *testing.T) {
	text := Matrix(sample(), false)
	for _, want := range []string{"scenario", "npm/npm@10", "npm/npm@11", "install-package", "PASS", "FAIL", "skip"} {
		if !strings.Contains(text, want) {
			t.Errorf("matrix lacks %q:\n%s", want, text)
		}
	}
	md := Matrix(sample(), true)
	if !strings.HasPrefix(md, "| scenario | npm/npm@10 | npm/npm@11 |") {
		t.Errorf("markdown header:\n%s", md)
	}
	if !strings.Contains(md, "| cache-hit | FAIL | skip |") {
		t.Errorf("markdown row:\n%s", md)
	}
}

func TestCertification(t *testing.T) {
	got := Certification(sample())
	if !strings.Contains(got, "npm/npm@10") || !strings.Contains(got, "FAIL (1/2 scenarios)") {
		t.Errorf("npm 10 line wrong:\n%s", got)
	}
	if !strings.Contains(got, "PASS (1/1 scenarios)") {
		t.Errorf("npm 11 line wrong (skips must not count):\n%s", got)
	}
}
