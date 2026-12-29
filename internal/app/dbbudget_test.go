package app

import (
	"strings"
	"testing"
)

func TestPoolBudgetWarning(t *testing.T) {
	pools := map[string]int{"requests": 64, "ingestion": 12, "job_queue": 4}
	if got := poolBudgetWarning(pools, 76); !strings.Contains(got, "open 80 connections") || !strings.Contains(got, "accepts 76") {
		t.Errorf("80 over 76: %q", got)
	}
	if got := poolBudgetWarning(pools, 80); got != "" {
		t.Errorf("80 within 80: %q, want none", got)
	}
}
