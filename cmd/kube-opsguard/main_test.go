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

func TestValidateBusinessHours(t *testing.T) {
	if err := validateBusinessHours(""); err != nil {
		t.Fatalf("empty spec should be valid: %v", err)
	}
	if err := validateBusinessHours("09:00-18:00@Europe/Istanbul"); err != nil {
		t.Fatalf("valid spec rejected: %v", err)
	}
	if err := validateBusinessHours("bad-window"); err == nil {
		t.Fatal("expected error for invalid business-hours spec")
	}
}
