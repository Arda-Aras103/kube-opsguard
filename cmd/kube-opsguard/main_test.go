package main

import (
	"path/filepath"
	"testing"
)

func TestRunLogFile(t *testing.T) {
	sample := filepath.Join("..", "..", "testdata", "loghub_k8s_sample.log")
	report, err := runLogFile(sample)
	if err != nil {
		t.Fatalf("runLogFile failed: %v", err)
	}
	if len(report.Findings) != 4 {
		t.Fatalf("expected 4 findings, got %d", len(report.Findings))
	}
	if report.Timestamp.IsZero() {
		t.Fatal("expected non-zero report timestamp")
	}
}
