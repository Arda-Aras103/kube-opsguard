package logparse

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/Arda-Aras103/kube-opsguard/internal/reconciler"
)

type rule struct {
	code    string
	message string
	pattern *regexp.Regexp
}

// maxSampleRunes caps the log evidence sample length to prevent unbounded output.
const maxSampleRunes = 200

var (
	podRefRe       = regexp.MustCompile(`(?:^|\s)pod=([a-z0-9](?:[a-z0-9.-]*[a-z0-9])?)/([a-z0-9](?:[a-z0-9.-]*[a-z0-9])?)(?:\s|$|[,;:\)\]"'])`)
	bearerSecretRe = regexp.MustCompile(`(?i)\bBearer\s+\S+`)
	kvSecretRe     = regexp.MustCompile(`(?i)\b(token|password|passwd|secret|api[_-]?key)\s*([=:])\s*\S+`)
	rules          = []rule{
		{
			code:    "oom_killed",
			message: "container terminated due to OOMKilled (memory limit exceeded)",
			pattern: regexp.MustCompile(`(?i)\bOOMKilled\b|Out of memory`),
		},
		{
			code:    "crash_loop_backoff",
			message: "pod is stuck in CrashLoopBackOff",
			pattern: regexp.MustCompile(`(?i)\bCrashLoopBackOff\b`),
		},
		{
			code:    "image_pull_backoff",
			message: "container image pull failed (ImagePullBackOff/ErrImagePull)",
			pattern: regexp.MustCompile(`(?i)\b(ImagePullBackOff|ErrImagePull)\b`),
		},
		{
			code:    "failed_mount",
			message: "volume mount failed (FailedMount / MountVolume.SetUp)",
			pattern: regexp.MustCompile(`(?i)\bFailedMount\b|MountVolume\.SetUp failed`),
		},
	}
)

type aggKey struct {
	ns   string
	pod  string
	code string
}

type aggEntry struct {
	finding reconciler.Finding
	count   int
	sample  string
}

// ParseK8sLogStream scans a Loghub-style kubelet/container log stream and returns
// deduplicated reconciler.Finding records with occurrence counts and kubectl next steps.
func ParseK8sLogStream(r io.Reader) ([]reconciler.Finding, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	order := []aggKey{}
	seen := map[aggKey]*aggEntry{}

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		ns, pod := "default", "unknown"
		if m := podRefRe.FindStringSubmatch(line); len(m) == 3 {
			ns, pod = m[1], m[2]
		}
		for _, rl := range rules {
			if !rl.pattern.MatchString(line) {
				continue
			}
			k := aggKey{ns: ns, pod: pod, code: rl.code}
			if ent, ok := seen[k]; ok {
				ent.count++
			} else {
				order = append(order, k)
				seen[k] = &aggEntry{
					count:  1,
					sample: line,
					finding: reconciler.Finding{
						Kind:      "Pod",
						Namespace: ns,
						Name:      pod,
						Code:      rl.code,
						Message:   rl.message,
						NextSteps: []string{
							fmt.Sprintf("kubectl -n %s describe pod -- %s", ns, pod),
							fmt.Sprintf("kubectl -n %s logs --previous --tail=50 -- %s", ns, pod),
						},
					},
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan log stream: %w", err)
	}

	findings := make([]reconciler.Finding, 0, len(order))
	for _, k := range order {
		ent := seen[k]
		ent.finding.Evidence = fmt.Sprintf("matched %dx in log stream; sample: %s", ent.count, sanitizeSample(ent.sample))
		findings = append(findings, ent.finding)
	}
	return findings, nil
}

func sanitizeSample(s string) string {
	s = bearerSecretRe.ReplaceAllString(s, "Bearer [REDACTED]")
	s = kvSecretRe.ReplaceAllString(s, "${1}${2}[REDACTED]")
	runes := []rune(s)
	if len(runes) > maxSampleRunes {
		return string(runes[:maxSampleRunes-3]) + "..."
	}
	return s
}
