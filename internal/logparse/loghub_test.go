package logparse

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseK8sLogStream_LoghubSample(t *testing.T) {
	p := filepath.Join("..", "..", "testdata", "loghub_k8s_sample.log")
	f, err := os.Open(p)
	if err != nil {
		t.Fatalf("open loghub sample: %v", err)
	}
	defer f.Close()

	findings, err := ParseK8sLogStream(f)
	if err != nil {
		t.Fatalf("ParseK8sLogStream error: %v", err)
	}

	// Expect 4 unique findings: oom_killed (2x), crash_loop_backoff (1x), image_pull_backoff (1x), failed_mount (1x)
	if len(findings) != 4 {
		t.Fatalf("expected 4 findings, got %d: %+v", len(findings), findings)
	}

	byCode := map[string]int{}
	for _, fd := range findings {
		byCode[fd.Code]++
		if fd.Evidence == "" || len(fd.NextSteps) != 2 {
			t.Errorf("finding %s missing evidence or next steps: %+v", fd.Code, fd)
		}
		if fd.Code == "oom_killed" && !strings.Contains(fd.Evidence, "matched 2x") {
			t.Errorf("expected oom_killed deduplicated count 2x, got: %s", fd.Evidence)
		}
	}
	for _, want := range []string{"oom_killed", "crash_loop_backoff", "image_pull_backoff", "failed_mount"} {
		if byCode[want] != 1 {
			t.Errorf("expected finding code %q once, got %d", want, byCode[want])
		}
	}
}

func TestParseK8sLogStream_MaliciousPodRef(t *testing.T) {
	line := "2027-01-01T10:00:00Z kubelet node-01 E pod=--all-namespaces/-f Container crashed: OOMKilled\n"
	findings, err := ParseK8sLogStream(strings.NewReader(line))
	if err != nil {
		t.Fatalf("ParseK8sLogStream error: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(findings))
	}
	f := findings[0]
	if f.Namespace != "default" || f.Name != "unknown" {
		t.Fatalf("expected malicious pod ref to be rejected (default/unknown), got %s/%s", f.Namespace, f.Name)
	}
	for _, step := range f.NextSteps {
		if !strings.Contains(step, " -- ") {
			t.Errorf("expected -- separator before pod name in %q", step)
		}
		if strings.Contains(step, "--all-namespaces") || strings.Contains(step, "-f") {
			t.Errorf("malicious flags leaked into next step: %q", step)
		}
	}
}

func TestParseK8sLogStream_TruncationAndRedaction(t *testing.T) {
	padding := strings.Repeat("x", 220)
	line := "2027-01-01T10:00:00Z kubelet E pod=team/api-1 OOMKilled Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.secret token=tok_live_999 password=mySuperSecret123 " + padding + "\n"
	findings, err := ParseK8sLogStream(strings.NewReader(line))
	if err != nil {
		t.Fatalf("ParseK8sLogStream error: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(findings))
	}
	ev := findings[0].Evidence
	for _, secret := range []string{"eyJhbGciOiJIUzI1NiJ9.secret", "tok_live_999", "mySuperSecret123"} {
		if strings.Contains(ev, secret) {
			t.Errorf("secret %q leaked in evidence: %s", secret, ev)
		}
	}
	if !strings.Contains(ev, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker in evidence: %s", ev)
	}
	idx := strings.Index(ev, "sample: ")
	if idx < 0 {
		t.Fatalf("missing sample prefix in evidence: %s", ev)
	}
	sample := ev[idx+len("sample: "):]
	if len([]rune(sample)) > 200 {
		t.Errorf("expected sample <= 200 runes, got %d: %s", len([]rune(sample)), sample)
	}
}
