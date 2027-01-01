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
