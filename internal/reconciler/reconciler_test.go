package reconciler

import (
	"context"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func fixture() (*fake.Clientset, time.Time) {
	now := time.Date(2025, 1, 10, 0, 0, 0, 0, time.UTC)
	old := metav1.NewTime(now.Add(-48 * time.Hour))
	rep := int32(3)
	prodRep := int32(1)
	c := &corev1.Container{Name: "app"}
	return fake.NewSimpleClientset(&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "expired", CreationTimestamp: old, Labels: map[string]string{"opsguard.io/ttl": "24h"}}, Spec: appsv1.DeploymentSpec{Replicas: &rep, Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{*c}}}}}, &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "prod", CreationTimestamp: old, Labels: map[string]string{"opsguard.io/ttl": "24h", "env": "prod"}}, Spec: appsv1.DeploymentSpec{Replicas: &prodRep, Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{*c}}}}}, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "sandbox", CreationTimestamp: old, Labels: map[string]string{"opsguard.io/ttl": "24h"}}}, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "default", CreationTimestamp: old, Labels: map[string]string{"opsguard.io/ttl": "24h"}}}, &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "pending", CreationTimestamp: old, Labels: map[string]string{"opsguard.io/ttl": "24h"}}, Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending}}), now
}
func TestReconcileDryRun(t *testing.T) {
	c, now := fixture()
	r := Reconciler{Client: c, DryRun: true, Now: func() time.Time { return now }}
	report, e := r.Reconcile(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if len(report.Findings) < 5 {
		t.Fatalf("findings=%d", len(report.Findings))
	}
	for _, f := range report.Findings {
		if f.Evidence == "" || len(f.NextSteps) != 2 {
			t.Fatalf("finding missing evidence/next steps: %+v", f)
		}
	}
	if len(report.SkippedProtected) != 2 {
		t.Fatalf("protected=%v", report.SkippedProtected)
	}
	d, _ := c.AppsV1().Deployments("team").Get(context.Background(), "expired", metav1.GetOptions{})
	if *d.Spec.Replicas != 3 {
		t.Fatal("dry run mutated deployment")
	}
}
func TestReconcileScalesExpiredDeployment(t *testing.T) {
	c, now := fixture()
	r := Reconciler{Client: c, Now: func() time.Time { return now }}
	report, e := r.Reconcile(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	d, _ := c.AppsV1().Deployments("team").Get(context.Background(), "expired", metav1.GetOptions{})
	if *d.Spec.Replicas != 0 {
		t.Fatalf("replicas=%d", *d.Spec.Replicas)
	}
	p, _ := c.AppsV1().Deployments("team").Get(context.Background(), "prod", metav1.GetOptions{})
	if p.Spec.Replicas == nil || *p.Spec.Replicas != 1 {
		t.Fatal("production deployment mutated")
	}
	if len(report.Actions) != 3 {
		t.Fatalf("actions=%v", report.Actions)
	}
}
func TestDoesNotTouchProtectedNamespaceDeployment(t *testing.T) {
	c, now := fixture()
	rep := int32(2)
	_, _ = c.AppsV1().Deployments("default").Create(context.Background(), &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "safe", Labels: map[string]string{"opsguard.io/ttl": "1h"}, CreationTimestamp: metav1.NewTime(now.Add(-time.Hour * 2))}, Spec: appsv1.DeploymentSpec{Replicas: &rep}}, metav1.CreateOptions{})
	r := Reconciler{Client: c, Now: func() time.Time { return now }}
	_, e := r.Reconcile(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	d, _ := c.AppsV1().Deployments("default").Get(context.Background(), "safe", metav1.GetOptions{})
	if *d.Spec.Replicas != 2 {
		t.Fatal("protected deployment mutated")
	}
}
func TestEmptyCluster(t *testing.T) {
	r := Reconciler{Client: fake.NewSimpleClientset(), DryRun: true}
	report, e := r.Reconcile(context.Background())
	if e != nil || len(report.Findings) != 0 {
		t.Fatalf("report=%+v err=%v", report, e)
	}
}
func TestInvalidTTLIgnored(t *testing.T) {
	now := time.Now().UTC()
	c := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "x", CreationTimestamp: metav1.NewTime(now.Add(-time.Hour)), Labels: map[string]string{"opsguard.io/ttl": "nonsense"}}})
	r := Reconciler{Client: c, Now: func() time.Time { return now }}
	rep, e := r.Reconcile(context.Background())
	if e != nil || len(rep.Findings) != 0 {
		t.Fatalf("%+v %v", rep, e)
	}
}

func TestBusinessHoursShieldDefersScaleDown(t *testing.T) {
	c, _ := fixture()
	// Friday 12:00 UTC is inside 09:00-18:00@UTC
	friNoon := time.Date(2025, 1, 10, 12, 0, 0, 0, time.UTC)
	r := Reconciler{
		Client:               c,
		Now:                  func() time.Time { return friNoon },
		DefaultBusinessHours: "09:00-18:00@UTC",
	}
	rep, err := r.Reconcile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.DeferredBusinessHours) != 1 || rep.DeferredBusinessHours[0] != "Deployment/team/expired" {
		t.Fatalf("expected Deployment/team/expired deferred by business hours, got %v", rep.DeferredBusinessHours)
	}
	d, _ := c.AppsV1().Deployments("team").Get(context.Background(), "expired", metav1.GetOptions{})
	if *d.Spec.Replicas != 3 {
		t.Fatalf("business-hours shield should keep replicas=3, got %d", *d.Spec.Replicas)
	}
}

func TestActivityDefersScaleDown(t *testing.T) {
	c, now := fixture()
	r := Reconciler{
		Client: c,
		Now:    func() time.Time { return now },
		ActivityChecker: func(_ context.Context, ns, name string) (bool, error) {
			return ns == "team" && name == "expired", nil
		},
	}
	rep, err := r.Reconcile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.DeferredActiveTraffic) != 1 || rep.DeferredActiveTraffic[0] != "Deployment/team/expired" {
		t.Fatalf("expected Deployment/team/expired deferred by active traffic, got %v", rep.DeferredActiveTraffic)
	}
	d, _ := c.AppsV1().Deployments("team").Get(context.Background(), "expired", metav1.GetOptions{})
	if *d.Spec.Replicas != 3 {
		t.Fatalf("active traffic should keep replicas=3, got %d", *d.Spec.Replicas)
	}
}
