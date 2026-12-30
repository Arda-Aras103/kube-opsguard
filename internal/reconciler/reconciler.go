package reconciler

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/Arda-Aras103/kube-opsguard/internal/policy"
)

type Finding struct{ Kind, Namespace, Name, Code, Message string }
type Action struct{ Kind, Namespace, Name, Operation, Result string }
type Report struct {
	Findings              []Finding `json:"findings"`
	Actions               []Action  `json:"actions"`
	SkippedProtected      []string  `json:"skipped_protected"`
	DeferredBusinessHours []string  `json:"deferred_business_hours,omitempty"`
	DeferredActiveTraffic []string  `json:"deferred_active_traffic,omitempty"`
	Timestamp             time.Time `json:"timestamp"`
}

// ActivityChecker reports whether a workload has recent live traffic (e.g. from Prometheus/Ingress).
type ActivityChecker func(ctx context.Context, namespace, name string) (bool, error)

type Reconciler struct {
	Client               kubernetes.Interface
	DryRun               bool
	Now                  func() time.Time
	DefaultBusinessHours string
	ActivityChecker      ActivityChecker
}

func (r *Reconciler) Reconcile(ctx context.Context) (Report, error) {
	report := Report{Timestamp: time.Now().UTC()}
	if r.Now != nil {
		report.Timestamp = r.Now().UTC()
	}
	now := report.Timestamp
	deps, err := r.Client.AppsV1().Deployments(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return report, fmt.Errorf("list deployments: %w", err)
	}
	for i := range deps.Items {
		d := &deps.Items[i]
		ttl, expired := expiredTTL(d.Labels, d.CreationTimestamp.Time, now)
		if policy.MissingResources(d) {
			report.Findings = append(report.Findings, Finding{"Deployment", d.Namespace, d.Name, "missing_resources", "CPU and memory requests and limits are required"})
		}
		if !expired {
			continue
		}
		report.Findings = append(report.Findings, Finding{"Deployment", d.Namespace, d.Name, "expired_ttl", "deployment TTL has expired"})
		key := "Deployment/" + d.Namespace + "/" + d.Name
		if protected(d.Namespace, d.Labels) {
			report.SkippedProtected = append(report.SkippedProtected, key)
			continue
		}
		bhSpec := r.DefaultBusinessHours
		if ann := d.Annotations[policy.BusinessHoursAnnotation]; ann != "" {
			bhSpec = ann
		}
		if shielded, bhErr := policy.InBusinessHours(bhSpec, now); bhErr == nil && shielded {
			report.DeferredBusinessHours = append(report.DeferredBusinessHours, key)
			continue
		}
		active := policy.RecentlyActive(d.Annotations, ttl, now)
		if !active && r.ActivityChecker != nil {
			if live, chkErr := r.ActivityChecker(ctx, d.Namespace, d.Name); chkErr == nil && live {
				active = true
			}
		}
		if active {
			report.DeferredActiveTraffic = append(report.DeferredActiveTraffic, key)
			continue
		}
		if r.DryRun {
			report.Actions = append(report.Actions, Action{"Deployment", d.Namespace, d.Name, "scale-to-zero", "dry-run"})
			continue
		}
		zero := int32(0)
		d.Spec.Replicas = &zero
		if _, err = r.Client.AppsV1().Deployments(d.Namespace).Update(ctx, d, metav1.UpdateOptions{}); err != nil {
			return report, fmt.Errorf("scale deployment %s/%s: %w", d.Namespace, d.Name, err)
		}
		report.Actions = append(report.Actions, Action{"Deployment", d.Namespace, d.Name, "scale-to-zero", "applied"})
	}
	nss, err := r.Client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return report, fmt.Errorf("list namespaces: %w", err)
	}
	for i := range nss.Items {
		n := &nss.Items[i]
		if !expiredAt(n.Labels, n.CreationTimestamp.Time, now) {
			continue
		}
		report.Findings = append(report.Findings, Finding{"Namespace", "", n.Name, "expired_ttl", "namespace TTL has expired"})
		if protected(n.Name, n.Labels) {
			report.SkippedProtected = append(report.SkippedProtected, "Namespace/"+n.Name)
			continue
		}
		report.Actions = append(report.Actions, Action{"Namespace", "", n.Name, "flag-expired", "observed"})
	}
	pvcs, err := r.Client.CoreV1().PersistentVolumeClaims(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return report, fmt.Errorf("list PVCs: %w", err)
	}
	for i := range pvcs.Items {
		p := &pvcs.Items[i]
		if p.Status.Phase != corev1.ClaimPending || !expiredAt(p.Labels, p.CreationTimestamp.Time, now) {
			continue
		}
		report.Findings = append(report.Findings, Finding{"PersistentVolumeClaim", p.Namespace, p.Name, "unbound_expired_ttl", "unbound PVC TTL has expired"})
		if protected(p.Namespace, p.Labels) {
			report.SkippedProtected = append(report.SkippedProtected, "PersistentVolumeClaim/"+p.Namespace+"/"+p.Name)
			continue
		}
		report.Actions = append(report.Actions, Action{"PersistentVolumeClaim", p.Namespace, p.Name, "flag-expired", "observed"})
	}
	return report, nil
}

func expiredTTL(labels map[string]string, created, now time.Time) (time.Duration, bool) {
	raw := labels[policy.TTLLabel]
	if raw == "" || created.IsZero() {
		return 0, false
	}
	ttl, err := policy.ParseTTL(raw)
	if err != nil {
		return 0, false
	}
	return ttl, !now.Before(created.Add(ttl))
}

func expiredAt(labels map[string]string, created, now time.Time) bool {
	_, expired := expiredTTL(labels, created, now)
	return expired
}
func protected(namespace string, labels map[string]string) bool {
	return policy.ProtectedNamespace(namespace) || policy.Production(labels)
}
