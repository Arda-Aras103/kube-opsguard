package metrics

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthz(t *testing.T) {
	w := httptest.NewRecorder()
	Handler(&Counters{}).ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "ok" {
		t.Fatalf("status=%d body=%q", w.Code, w.Body.String())
	}
}
func TestMetricsExposeCounters(t *testing.T) {
	c := &Counters{}
	c.Runs.Store(2)
	c.Findings.Store(5)
	c.Actions.Store(3)
	w := httptest.NewRecorder()
	Handler(c).ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	for _, s := range []string{"kube_opsguard_reconcile_runs_total 2", "kube_opsguard_findings_total 5", "kube_opsguard_actions_total 3"} {
		if !strings.Contains(w.Body.String(), s) {
			t.Errorf("missing %q", s)
		}
	}
}

func TestHandlerNilCounters(t *testing.T) {
	h := Handler(nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "kube_opsguard_reconcile_runs_total 0") {
		t.Fatalf("status=%d body=%q", w.Code, w.Body.String())
	}
}
