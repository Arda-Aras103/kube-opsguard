package metrics

import (
	"fmt"
	"net/http"
	"sync/atomic"
)

type Counters struct {
	Runs                  atomic.Uint64
	Findings              atomic.Uint64
	Actions               atomic.Uint64
	DeferredBusinessHours atomic.Uint64
	DeferredActiveTraffic atomic.Uint64
}

func Handler(c *Counters) http.Handler {
	if c == nil {
		c = &Counters{}
	}
	m := http.NewServeMux()
	m.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	m.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_, _ = fmt.Fprintf(w, "# TYPE kube_opsguard_reconcile_runs_total counter\nkube_opsguard_reconcile_runs_total %d\n# TYPE kube_opsguard_findings_total counter\nkube_opsguard_findings_total %d\n# TYPE kube_opsguard_actions_total counter\nkube_opsguard_actions_total %d\n# TYPE kube_opsguard_deferred_business_hours_total counter\nkube_opsguard_deferred_business_hours_total %d\n# TYPE kube_opsguard_deferred_active_traffic_total counter\nkube_opsguard_deferred_active_traffic_total %d\n",
			c.Runs.Load(), c.Findings.Load(), c.Actions.Load(), c.DeferredBusinessHours.Load(), c.DeferredActiveTraffic.Load())
	})
	return m
}
