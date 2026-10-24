package jobqueue

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"

	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

type timeoutArgs struct{}

func (timeoutArgs) Kind() string { return "jobqueue_test.timeout" }

type timeoutWorker struct {
	river.WorkerDefaults[timeoutArgs]
	timeout time.Duration
}

func (timeoutWorker) Work(context.Context, *river.Job[timeoutArgs]) error { return nil }

func (w timeoutWorker) Timeout(*river.Job[timeoutArgs]) time.Duration { return w.timeout }

func TestRegister_RecordsWorkerTimeout(t *testing.T) {
	reg := NewRegistry()
	Register(reg, timeoutWorker{timeout: 3 * time.Hour})
	if got := reg.Kinds()[0].Timeout; got != 3*time.Hour {
		t.Errorf("recorded timeout = %s, want 3h", got)
	}
}

func TestBuild_RejectsWorkerTimeoutAtOrAboveRescueWindow(t *testing.T) {
	tests := []struct {
		name    string
		timeout time.Duration
		rescue  time.Duration
		wantErr bool
	}{
		{"above the window", 9 * time.Hour, 8 * time.Hour, true},
		{"equal to the window", 8 * time.Hour, 8 * time.Hour, true},
		{"below the window", 6 * time.Hour, 8 * time.Hour, false},
		{"above River's default window", 2 * time.Hour, 0, true},
		{"default one-minute timeout", 0, 0, false},
		{"no timeout", -1, 8 * time.Hour, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reg := NewRegistry()
			Register(reg, timeoutWorker{timeout: tc.timeout})
			// A nil pool is fine: a rejected registry never reaches the client,
			// and the accepted cases are checked through validateTimeouts.
			err := reg.validateTimeouts(tc.rescue)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateTimeouts err = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr {
				_, buildErr := reg.Build(context.Background(), nil, tracenoop.NewTracerProvider(), nil, Options{RescueStuckJobsAfter: tc.rescue})
				if buildErr == nil || !strings.Contains(buildErr.Error(), "rescue window") {
					t.Errorf("Build err = %v, want a rescue window error", buildErr)
				}
			}
		})
	}
}
