// Package result holds what a run leaves behind: the load generator's
// records and summary, the collector's scrapes and the fake upstream's
// series, as files in one directory per run.
package result

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/kurra-dev/kurra/tests/kindfq/internal/fakeup"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/scenario"
)

// File names in a run directory.
const (
	FileScenario = "scenario.json"
	FileDeploy   = "deploy.json"
	FileLoadgen  = "loadgen.json"
	FileRecords  = "records.jsonl.gz"
	FileSeries   = "fake-series.json"
	FileObjects  = "fake-objects.json"
	FileEvents   = "fake-events.json"
	FileSamples  = "fake-samples.json"
	FileScrapes  = "scrapes.jsonl.gz"
	FileNode     = "node.jsonl.gz"
	FileSetup    = "setup.json"
	FileEval     = "eval.json"
	FileEvalText = "eval.txt"
)

// Record is one attempt of one client request.
type Record struct {
	Side   string `json:"side"`
	Runner int    `json:"runner"`
	Kind   string `json:"kind"`
	// Key is the object: a digest, repo:tag or npm name@version.
	Key string `json:"key"`
	// Req numbers the runner's requests; Attempt counts from 1.
	Req     int `json:"req"`
	Attempt int `json:"attempt"`
	// First is when the request's first attempt was sent, Sent this
	// attempt's, both unix ms; TTFB and Total are ms after Sent.
	First  int64 `json:"first"`
	Sent   int64 `json:"sent"`
	TTFB   int64 `json:"ttfb"`
	Total  int64 `json:"total"`
	Status int   `json:"status"`
	Bytes  int64 `json:"bytes"`
	Want   int64 `json:"want,omitempty"`
	// Cache is X-Kurra-Cache; RetryAfter the Retry-After in seconds.
	Cache      string  `json:"cache,omitempty"`
	RetryAfter float64 `json:"retry_after,omitempty"`
	// Body is the start of a refusal's body.
	Body string `json:"body,omitempty"`
	// Err is "timeout", "reset", "eof", "short" (fewer bytes than the
	// object) or another transport error.
	Err string `json:"err,omitempty"`
	// Final marks the request's last attempt.
	Final bool `json:"final,omitempty"`
}

// OK reports a fully served attempt.
func (r Record) OK() bool { return r.Status >= 200 && r.Status < 300 && r.Err == "" }

// Loadgen is the load generator's summary of a run.
type Loadgen struct {
	Run      string `json:"run"`
	Scenario string `json:"scenario"`
	// StartMS and EndMS bound the load phase, unix ms.
	StartMS int64 `json:"start_ms"`
	EndMS   int64 `json:"end_ms"`
	// DoneMS is when the last request finished.
	DoneMS int64 `json:"done_ms"`
	// Images maps an image set to its registered images.
	Images map[string][]fakeup.ImageInfo `json:"images"`
	// Faults records when each fault step was applied, unix ms.
	Faults  []AppliedFault `json:"faults,omitempty"`
	Records int            `json:"records"`
	Warm    map[string]int `json:"warm,omitempty"`
	Errors  []string       `json:"errors,omitempty"`
	Routing string         `json:"routing,omitempty"`
}

// AppliedFault is a fault step as applied.
type AppliedFault struct {
	AtMS int64              `json:"at_ms"`
	Step scenario.FaultStep `json:"step"`
}

// Deploy is the deployment a run ran against: bin/kindfq/state/deploy.json
// as tests/kindfq/kindfq.sh writes it, with the run's routing.
type Deploy struct {
	Edition     string            `json:"edition"`
	Image       string            `json:"image"` // head or base
	Commit      string            `json:"commit"`
	ImageTag    string            `json:"image_tag"`
	AgentTag    string            `json:"agent_tag"`
	Replicas    int               `json:"replicas"`
	Routing     string            `json:"routing"`
	Valkey      bool              `json:"valkey"`
	DevQuota    bool              `json:"devquota"`
	FairQueuing string            `json:"fair_queuing"`
	MemoryLimit string            `json:"memory_limit"`
	SpoolBudget string            `json:"spool_budget"`
	Database    string            `json:"database"`
	Env         map[string]string `json:"env"`
	Kubeconfig  string            `json:"kubeconfig"`
	DeployedAt  int64             `json:"deployed_at_ms"`
}

// WriteJSON writes v to dir/name.
func WriteJSON(dir, name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), b, 0o644)
}

// ReadJSON reads dir/name into v.
func ReadJSON(dir, name string, v any) error {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// ReadRecords reads a gzipped JSON-lines file of records.
func ReadRecords(path string) ([]Record, error) {
	var out []Record
	err := ReadJSONL(path, func(b []byte) error {
		var r Record
		if err := json.Unmarshal(b, &r); err != nil {
			return err
		}
		out = append(out, r)
		return nil
	})
	return out, err
}

// ReadJSONL calls fn for each line of a gzipped JSON-lines file.
func ReadJSONL(path string, fn func([]byte) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	sc := bufio.NewScanner(gz)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		if err := fn(sc.Bytes()); err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	return nil
}

// JSONLWriter writes gzipped JSON lines.
type JSONLWriter struct {
	f  *os.File
	gz *gzip.Writer
	bw *bufio.Writer
	n  int
}

// CreateJSONL creates path.
func CreateJSONL(path string) (*JSONLWriter, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	gz := gzip.NewWriter(f)
	return &JSONLWriter{f: f, gz: gz, bw: bufio.NewWriterSize(gz, 256<<10)}, nil
}

// Write appends v as one line.
func (w *JSONLWriter) Write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	w.n++
	if _, err := w.bw.Write(append(b, '\n')); err != nil {
		return err
	}
	return nil
}

// Lines is the number of lines written.
func (w *JSONLWriter) Lines() int { return w.n }

// Flush flushes buffered lines to the gzip stream.
func (w *JSONLWriter) Flush() error {
	if err := w.bw.Flush(); err != nil {
		return err
	}
	return w.gz.Flush()
}

// Close flushes and closes the file.
func (w *JSONLWriter) Close() error {
	if err := w.bw.Flush(); err != nil {
		return err
	}
	if err := w.gz.Close(); err != nil {
		return err
	}
	return w.f.Close()
}
