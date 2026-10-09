// Package reporting renders conformance results for people and CI.
package reporting

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/redact"
)

// Totals counts results by status.
type Totals struct {
	Passed  int `json:"passed"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
}

// Count tallies results.
func Count(results []engine.Result) Totals {
	var t Totals
	for _, r := range results {
		switch r.Status {
		case engine.StatusPass:
			t.Passed++
		case engine.StatusFail:
			t.Failed++
		default:
			t.Skipped++
		}
	}
	return t
}

func suiteName(r engine.Result) string { return r.Ecosystem + "/" + r.Client + "@" + r.Version }

// ordered returns results sorted by ecosystem, client, version (numeric
// where possible), then scenario, keeping scenario order stable otherwise.
func ordered(results []engine.Result) []engine.Result {
	out := append([]engine.Result(nil), results...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Ecosystem != b.Ecosystem {
			return a.Ecosystem < b.Ecosystem
		}
		if a.Client != b.Client {
			return a.Client < b.Client
		}
		if a.Version != b.Version {
			return versionLess(a.Version, b.Version)
		}
		return false
	})
	return out
}

func versionLess(a, b string) bool {
	var an, bn int
	if _, err := fmt.Sscanf(a, "%d", &an); err == nil {
		if _, err := fmt.Sscanf(b, "%d", &bn); err == nil && an != bn {
			return an < bn
		}
	}
	return a < b
}

// JSONReport is the machine-readable report.
type JSONReport struct {
	Totals  Totals          `json:"totals"`
	Results []engine.Result `json:"results"`
}

// WriteJSON writes results as indented JSON. Log and message text is
// redacted again on the way out.
func WriteJSON(w io.Writer, results []engine.Result) error {
	rs := ordered(results)
	for i := range rs {
		rs[i].Message = redact.String(rs[i].Message)
		rs[i].Log = redact.String(rs[i].Log)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(JSONReport{Totals: Count(rs), Results: rs})
}

type junitSuites struct {
	XMLName xml.Name     `xml:"testsuites"`
	Tests   int          `xml:"tests,attr"`
	Failed  int          `xml:"failures,attr"`
	Skipped int          `xml:"skipped,attr"`
	Time    string       `xml:"time,attr"`
	Suites  []junitSuite `xml:"testsuite"`
}

type junitSuite struct {
	Name    string      `xml:"name,attr"`
	Tests   int         `xml:"tests,attr"`
	Failed  int         `xml:"failures,attr"`
	Skipped int         `xml:"skipped,attr"`
	Time    string      `xml:"time,attr"`
	Cases   []junitCase `xml:"testcase"`
}

type junitCase struct {
	Name      string        `xml:"name,attr"`
	Classname string        `xml:"classname,attr"`
	Time      string        `xml:"time,attr"`
	Failure   *junitFailure `xml:"failure,omitempty"`
	Skipped   *junitSkipped `xml:"skipped,omitempty"`
	SystemOut string        `xml:"system-out,omitempty"`
}

type junitFailure struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

type junitSkipped struct {
	Message string `xml:"message,attr"`
}

func seconds(d time.Duration) string { return fmt.Sprintf("%.3f", d.Seconds()) }

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if s == "" {
		return "failed"
	}
	return s
}

// WriteJUnit writes results as JUnit XML, one testsuite per
// ecosystem/client@version.
func WriteJUnit(w io.Writer, results []engine.Result) error {
	var doc junitSuites
	var total time.Duration
	index := map[string]int{}
	var suiteTime = map[string]time.Duration{}
	for _, r := range ordered(results) {
		name := suiteName(r)
		i, ok := index[name]
		if !ok {
			i = len(doc.Suites)
			index[name] = i
			doc.Suites = append(doc.Suites, junitSuite{Name: name})
		}
		s := &doc.Suites[i]
		tc := junitCase{Name: r.Scenario, Classname: name + "." + r.Category, Time: seconds(r.Duration)}
		switch r.Status {
		case engine.StatusFail:
			msg := redact.String(r.Message)
			tc.Failure = &junitFailure{Message: firstLine(msg), Text: msg}
			s.Failed++
		case engine.StatusSkip:
			tc.Skipped = &junitSkipped{Message: r.Message}
			s.Skipped++
		}
		if r.Log != "" {
			tc.SystemOut = redact.String(r.Log)
		}
		s.Tests++
		s.Cases = append(s.Cases, tc)
		suiteTime[name] += r.Duration
		total += r.Duration
	}
	for i := range doc.Suites {
		s := &doc.Suites[i]
		s.Time = seconds(suiteTime[s.Name])
		doc.Tests += s.Tests
		doc.Failed += s.Failed
		doc.Skipped += s.Skipped
	}
	doc.Time = seconds(total)
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}

// Summary renders totals, then failures grouped by ecosystem, client and
// version.
func Summary(results []engine.Result) string {
	t := Count(results)
	var b strings.Builder
	fmt.Fprintf(&b, "Passed: %d\nFailed: %d\nSkipped: %d\n", t.Passed, t.Failed, t.Skipped)
	if t.Failed == 0 {
		return b.String()
	}
	b.WriteString("\nFailures:\n")
	last := ""
	for _, r := range ordered(results) {
		if r.Status != engine.StatusFail {
			continue
		}
		if s := suiteName(r); s != last {
			fmt.Fprintf(&b, "\n  %s\n", s)
			last = s
		}
		fmt.Fprintf(&b, "    - %s: %s\n", r.Scenario, firstLine(redact.String(r.Message)))
		if r.Artifacts != "" {
			fmt.Fprintf(&b, "        artifacts: %s\n", r.Artifacts)
		}
	}
	return b.String()
}

// Matrix renders the compatibility grid: scenarios down, client versions
// across. Markdown selects a markdown table over fixed-width text.
func Matrix(results []engine.Result, markdown bool) string {
	var cols []string
	colIdx := map[string]int{}
	var rows []string
	rowIdx := map[string]int{}
	cell := map[[2]int]string{}
	for _, r := range ordered(results) {
		c := suiteName(r)
		ci, ok := colIdx[c]
		if !ok {
			ci = len(cols)
			colIdx[c] = ci
			cols = append(cols, c)
		}
		ri, ok := rowIdx[r.Scenario]
		if !ok {
			ri = len(rows)
			rowIdx[r.Scenario] = ri
			rows = append(rows, r.Scenario)
		}
		cell[[2]int{ri, ci}] = symbol(r.Status)
	}
	var b strings.Builder
	if markdown {
		b.WriteString("| scenario | " + strings.Join(cols, " | ") + " |\n")
		b.WriteString("|---|" + strings.Repeat("---|", len(cols)) + "\n")
		for ri, row := range rows {
			b.WriteString("| " + row)
			for ci := range cols {
				b.WriteString(" | " + orDash(cell[[2]int{ri, ci}]))
			}
			b.WriteString(" |\n")
		}
		return b.String()
	}
	width := len("scenario")
	for _, r := range rows {
		width = max(width, len(r))
	}
	fmt.Fprintf(&b, "%-*s", width, "scenario")
	for _, c := range cols {
		fmt.Fprintf(&b, "  %s", c)
	}
	b.WriteByte('\n')
	for ri, row := range rows {
		fmt.Fprintf(&b, "%-*s", width, row)
		for ci, c := range cols {
			fmt.Fprintf(&b, "  %-*s", len(c), orDash(cell[[2]int{ri, ci}]))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func symbol(s engine.Status) string {
	switch s {
	case engine.StatusPass:
		return "PASS"
	case engine.StatusFail:
		return "FAIL"
	}
	return "skip"
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// Certification renders one line per client version: PASS only when every
// executed scenario passed.
func Certification(results []engine.Result) string {
	type agg struct{ pass, fail int }
	byClient := map[string]*agg{}
	var names []string
	for _, r := range ordered(results) {
		if r.Status == engine.StatusSkip {
			continue
		}
		n := suiteName(r)
		a, ok := byClient[n]
		if !ok {
			a = &agg{}
			byClient[n] = a
			names = append(names, n)
		}
		if r.Status == engine.StatusPass {
			a.pass++
		} else {
			a.fail++
		}
	}
	var b strings.Builder
	for _, n := range names {
		a := byClient[n]
		status := "PASS"
		if a.fail > 0 {
			status = "FAIL"
		}
		fmt.Fprintf(&b, "%-24s %s (%d/%d scenarios)\n", n, status, a.pass, a.pass+a.fail)
	}
	return b.String()
}
