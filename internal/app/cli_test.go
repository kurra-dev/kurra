package app

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunCommand(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		done     bool
		code     int
		stdout   string
		stderr   string
		noStdout bool
	}{
		{args: nil, done: false},
		{args: []string{"version"}, done: true, stdout: "kurra 1.2.3\n"},
		{args: []string{"--version"}, done: true, stdout: "kurra 1.2.3\n"},
		{args: []string{"--help"}, done: true, stdout: "usage: kurra"},
		{args: []string{"-h"}, done: true, stdout: "usage: kurra"},
		{args: []string{"help"}, done: true, stdout: "usage: kurra"},
		{args: []string{"serve"}, done: true, code: 2, stderr: `unknown command "serve"`, noStdout: true},
		{args: []string{"config", "help"}, done: true, stdout: "usage: kurra config"},
	} {
		var stdout, stderr bytes.Buffer
		code, done := runCommand(tc.args, "1.2.3", &stdout, &stderr)
		if done != tc.done || code != tc.code {
			t.Errorf("%v: code %d done %v, want %d %v", tc.args, code, done, tc.code, tc.done)
		}
		if !strings.Contains(stdout.String(), tc.stdout) || !strings.Contains(stderr.String(), tc.stderr) {
			t.Errorf("%v: stdout %q stderr %q", tc.args, stdout.String(), stderr.String())
		}
		if tc.noStdout && stdout.Len() > 0 {
			t.Errorf("%v: wrote %q to stdout", tc.args, stdout.String())
		}
	}
}
