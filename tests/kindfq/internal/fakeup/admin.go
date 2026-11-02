package fakeup

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
)

const maxAdminBody = 64 << 20

var safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBody)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		http.Error(w, "bad JSON: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// SeriesResponse is GET /admin/series.
type SeriesResponse struct {
	NowMS   int64          `json:"now_ms"`
	Series  []SeriesExport `json:"series"`
	Sources []SeriesExport `json:"sources"`
}

// Admin is the admin API:
//
//	GET    /healthz
//	GET    /admin/now                       the server's clock, unix ms
//	GET    /admin/hosts                     hosts, their config and rules
//	PUT    /admin/hosts/{host}              a host's config (creates it)
//	PUT    /admin/hosts/{host}/rules        replace a host's fault rules
//	DELETE /admin/hosts/{host}/rules        clear them
//	POST   /admin/images                    register images ({"images":[...]})
//	POST   /admin/reset?images=1            clear counters, rules (and images)
//	GET    /admin/series?since=<unix s>     per-second series
//	GET    /admin/samples?since_ms=<ms>     open artifact calls per identity, every 100 ms
//	GET    /admin/objects                   per-object request counts
//	GET    /admin/events?since_ms=<unix ms> refusals, arrivals while told to wait, black holes
//	POST   /admin/close-idle                close idle client connections, so kurra's
//	                                        connection goroutines end before a leak check
//	PUT    /admin/results/{run}/{name}      store a load generator result
//	GET    /admin/results/{run}/{name}      read it back
func (s *Server) Admin() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /admin/now", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]int64{"now_ms": s.Now().UnixMilli()})
	})
	mux.HandleFunc("GET /admin/hosts", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, s.State.Hosts()) })
	mux.HandleFunc("PUT /admin/hosts/{host}", func(w http.ResponseWriter, r *http.Request) {
		var cfg HostConfig
		if !readJSON(w, r, &cfg) {
			return
		}
		if err := s.State.SetHost(r.PathValue("host"), cfg); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("PUT /admin/hosts/{host}/rules", func(w http.ResponseWriter, r *http.Request) {
		var rules []*Rule
		if !readJSON(w, r, &rules) {
			return
		}
		if err := s.State.SetRules(r.PathValue("host"), rules); err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /admin/hosts/{host}/rules", func(w http.ResponseWriter, r *http.Request) {
		if err := s.State.SetRules(r.PathValue("host"), nil); err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /admin/images", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Images []ImageSpec `json:"images"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		infos, err := s.State.Register(req.Images)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]any{"images": infos})
	})
	mux.HandleFunc("POST /admin/reset", func(w http.ResponseWriter, r *http.Request) {
		s.State.Reset(r.URL.Query().Get("images") == "1")
		s.Rec.Reset()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /admin/series", func(w http.ResponseWriter, r *http.Request) {
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		series, sources := s.Rec.Export(since)
		writeJSON(w, SeriesResponse{NowMS: s.Now().UnixMilli(), Series: series, Sources: sources})
	})
	mux.HandleFunc("GET /admin/samples", func(w http.ResponseWriter, r *http.Request) {
		since, _ := strconv.ParseInt(r.URL.Query().Get("since_ms"), 10, 64)
		writeJSON(w, s.Rec.Samples(since))
	})
	mux.HandleFunc("GET /admin/objects", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, s.State.Objects()) })
	mux.HandleFunc("GET /admin/events", func(w http.ResponseWriter, r *http.Request) {
		since, _ := strconv.ParseInt(r.URL.Query().Get("since_ms"), 10, 64)
		writeJSON(w, s.State.Events(since))
	})
	mux.HandleFunc("POST /admin/close-idle", func(w http.ResponseWriter, _ *http.Request) {
		if s.CloseIdle != nil {
			s.CloseIdle()
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("PUT /admin/results/{run}/{name}", s.putResult)
	mux.HandleFunc("GET /admin/results/{run}/{name}", s.getResult)
	return mux
}

func (s *Server) resultPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	run, name := r.PathValue("run"), r.PathValue("name")
	if s.ResultsDir == "" || !safeName.MatchString(run) || !safeName.MatchString(name) {
		http.Error(w, "bad result name", http.StatusBadRequest)
		return "", false
	}
	return filepath.Join(s.ResultsDir, run, name), true
}

func (s *Server) putResult(w http.ResponseWriter, r *http.Request) {
	p, ok := s.resultPath(w, r)
	if !ok {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	f, err := os.Create(p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer func() { _ = f.Close() }()
	if _, err := io.Copy(f, http.MaxBytesReader(w, r.Body, 1<<30)); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getResult(w http.ResponseWriter, r *http.Request) {
	p, ok := s.resultPath(w, r)
	if !ok {
		return
	}
	http.ServeFile(w, r, p)
}
