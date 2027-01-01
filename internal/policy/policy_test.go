package policy

import (
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestParseTTL(t *testing.T) {
	for _, tc := range []struct {
		s    string
		want int64
	}{{"24h", 24}, {"30m", 0}, {"7d", 168}, {"14d", 336}} {
		d, e := ParseTTL(tc.s)
		if e != nil {
			t.Fatalf("%s: %v", tc.s, e)
		}
		if tc.s == "30m" && d != 30*60*1e9 {
			t.Fatalf("unexpected duration %s", d)
		}
		if tc.want > 0 && d.Hours() != float64(tc.want) {
			t.Fatalf("%s: %s", tc.s, d)
		}
	}
	for _, s := range []string{"", "0h", "-1h", "0d", "-5d", "bad", "1d2h"} {
		if _, e := ParseTTL(s); e == nil {
			t.Errorf("ParseTTL(%q) succeeded", s)
		}
	}
}
func TestParseTTLWhitespace(t *testing.T) {
	d, e := ParseTTL(" 2h ")
	if e != nil || d.Hours() != 2 {
		t.Fatalf("duration=%v err=%v", d, e)
	}
}
func TestProtectedNamespaces(t *testing.T) {
	for _, n := range []string{"kube-system", "kube-public", "kube-node-lease", "default", "argocd", "opsguard-system"} {
		if !ProtectedNamespace(n) {
			t.Errorf("%s not protected", n)
		}
	}
	if ProtectedNamespace("sandbox") {
		t.Fatal("sandbox unexpectedly protected")
	}
}
func TestProductionLabels(t *testing.T) {
	for _, k := range []string{"env", "environment", "opsguard.io/env"} {
		if !Production(map[string]string{k: "prod"}) {
			t.Errorf("%s not detected", k)
		}
	}
	if Production(map[string]string{"env": "staging"}) {
		t.Fatal("staging detected as production")
	}
}
func TestProductionLabelCaseInsensitive(t *testing.T) {
	if !Production(map[string]string{"env": "PROD"}) {
		t.Fatal("uppercase prod not detected")
	}
}
func TestMissingResources(t *testing.T) {
	if MissingResources(nil) {
		t.Fatal("nil deployment should not report missing resources")
	}
	d := &appsv1.Deployment{}
	d.Spec.Template.Spec.Containers = []corev1.Container{{Name: "x"}}
	if !MissingResources(d) {
		t.Fatal("missing resources not reported")
	}
	d.Spec.Template.Spec.Containers[0].Resources = corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("64Mi")}, Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("128Mi")}}
	if MissingResources(d) {
		t.Fatal("complete resources reported missing")
	}
}

func TestInBusinessHours(t *testing.T) {
	// 2025-01-10 is Friday; 10:00 UTC == 13:00 Europe/Istanbul (inside 09:00-18:00)
	friMorningUTC := time.Date(2025, 1, 10, 10, 0, 0, 0, time.UTC)
	if ok, err := InBusinessHours("09:00-18:00@Europe/Istanbul", friMorningUTC); err != nil || !ok {
		t.Fatalf("expected inside business hours, got ok=%v err=%v", ok, err)
	}
	// 20:00 UTC == 23:00 Europe/Istanbul (outside)
	friNightUTC := time.Date(2025, 1, 10, 20, 0, 0, 0, time.UTC)
	if ok, err := InBusinessHours("09:00-18:00@Europe/Istanbul", friNightUTC); err != nil || ok {
		t.Fatalf("expected outside business hours, got ok=%v err=%v", ok, err)
	}
	// 2025-01-11 is Saturday (weekend -> never shielded)
	satNoonUTC := time.Date(2025, 1, 11, 12, 0, 0, 0, time.UTC)
	if ok, err := InBusinessHours("09:00-18:00@UTC", satNoonUTC); err != nil || ok {
		t.Fatalf("expected weekend outside business hours, got ok=%v err=%v", ok, err)
	}
	if _, err := InBusinessHours("18:00-09:00@UTC", friMorningUTC); err == nil {
		t.Fatal("expected error for inverted business-hours window")
	}
}

func TestRecentlyActive(t *testing.T) {
	now := time.Date(2025, 1, 10, 12, 0, 0, 0, time.UTC)
	if !RecentlyActive(map[string]string{LastActiveAnnotation: now.Add(-2 * time.Hour).Format(time.RFC3339)}, 24*time.Hour, now) {
		t.Fatal("expected recent activity to defer TTL")
	}
	if RecentlyActive(map[string]string{LastActiveAnnotation: now.Add(-30 * time.Hour).Format(time.RFC3339)}, 24*time.Hour, now) {
		t.Fatal("expected stale activity not to defer TTL")
	}
}
