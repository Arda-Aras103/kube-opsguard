package reconciler

import (
	"context"
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/Arda-Aras103/kube-opsguard/internal/policy"
)

type Finding struct {
	Kind      string   `json:"kind"`
	Namespace string   `json:"namespace,omitempty"`
	Name      string   `json:"name"`
	Code      string   `json:"code"`
	Message   string   `json:"message"`
	Evidence  string   `json:"evidence,omitempty"`
	NextSteps []string `json:"next_steps,omitempty"`
}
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
	var errs []error
	deps, err := r.Client.AppsV1().Deployments(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return report, fmt.Errorf("list deployments: %w", err)
	}
	for i := range deps.Items {
		d := &deps.Items[i]
		ttl, expired := expiredTTL(d.Labels, d.CreationTimestamp.Time, now)
		if policy.MissingResources(d) {
			report.Findings = append(report.Findings, Finding{
				Kind:      "Deployment",
				Namespace: d.Namespace,
				Name:      d.Name,
				Code:      "missing_resources",
				Message:   "CPU and memory requests and limits are required",
				Evidence:  fmt.Sprintf("Deployment/%s/%s has container(s) missing CPU/memory requests or limits", d.Namespace, d.Name),
				NextSteps: []string{
					fmt.Sprintf("kubectl -n %s describe deploy %s", d.Namespace, d.Name),
					fmt.Sprintf("kubectl -n %s get deploy %s -o yaml | grep -A8 resources", d.Namespace, d.Name),
				},
			})
		}
		if !expired {
			continue
		}
		report.Findings = append(report.Findings, Finding{
			Kind:      "Deployment",
			Namespace: d.Namespace,
			Name:      d.Name,
			Code:      "expired_ttl",
			Message:   "deployment TTL has expired",
			Evidence:  fmt.Sprintf("Deployment/%s/%s created=%s ttl=%s exceeded at %s", d.Namespace, d.Name, d.CreationTimestamp.UTC().Format(time.RFC3339), ttl, now.Format(time.RFC3339)),
			NextSteps: []string{
				fmt.Sprintf("kubectl -n %s describe deploy %s", d.Namespace, d.Name),
				fmt.Sprintf("kubectl -n %s logs deploy/%s --tail=50", d.Namespace, d.Name),
			},
		})
		key := "Deployment/" + d.Namespace + "/" + d.Name
		if protected(d.Namespace, d.Labels) {
			report.SkippedProtected = append(report.SkippedProtected, key)
			continue
		}
		if d.Spec.Replicas != nil && *d.Spec.Replicas == 0 {
			continue
		}
		bhSpec := r.DefaultBusinessHours
		if ann := d.Annotations[policy.BusinessHoursAnnotation]; ann != "" {
			bhSpec = ann
		}
		shielded, bhErr := policy.InBusinessHours(bhSpec, now)
		if bhErr != nil {
			report.Findings = append(report.Findings, Finding{
				Kind:      "Deployment",
				Namespace: d.Namespace,
				Name:      d.Name,
				Code:      "invalid_business_hours",
				Message:   "invalid business-hours specification; skipping scale-down (fail-closed)",
				Evidence:  fmt.Sprintf("Deployment/%s/%s business-hours=%q error=%v", d.Namespace, d.Name, bhSpec, bhErr),
				NextSteps: []string{
					fmt.Sprintf("kubectl -n %s describe deploy %s", d.Namespace, d.Name),
					fmt.Sprintf("kubectl -n %s annotate deploy %s %s=09:00-18:00@UTC --overwrite", d.Namespace, d.Name, policy.BusinessHoursAnnotation),
				},
			})
			errs = append(errs, fmt.Errorf("business hours for deployment %s/%s: %w", d.Namespace, d.Name, bhErr))
			continue
		}
		if shielded {
			report.DeferredBusinessHours = append(report.DeferredBusinessHours, key)
			continue
		}
		active := policy.RecentlyActive(d.Annotations, ttl, now)
		if !active && r.ActivityChecker != nil {
			live, chkErr := r.ActivityChecker(ctx, d.Namespace, d.Name)
			if chkErr != nil {
				report.Findings = append(report.Findings, Finding{
					Kind:      "Deployment",
					Namespace: d.Namespace,
					Name:      d.Name,
					Code:      "activity_check_failed",
					Message:   "activity check failed; skipping scale-down (fail-closed)",
					Evidence:  fmt.Sprintf("Deployment/%s/%s activity check error=%v", d.Namespace, d.Name, chkErr),
					NextSteps: []string{
						fmt.Sprintf("kubectl -n %s describe deploy %s", d.Namespace, d.Name),
						fmt.Sprintf("kubectl -n %s logs deploy/%s --tail=50", d.Namespace, d.Name),
					},
				})
				errs = append(errs, fmt.Errorf("activity check for deployment %s/%s: %w", d.Namespace, d.Name, chkErr))
				continue
			}
			if live {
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
			errs = append(errs, fmt.Errorf("scale deployment %s/%s: %w", d.Namespace, d.Name, err))
			continue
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
		report.Findings = append(report.Findings, Finding{
			Kind:    "Namespace",
			Name:    n.Name,
			Code:    "expired_ttl",
			Message: "namespace TTL has expired",
			Evidence: fmt.Sprintf("Namespace/%s created=%s ttl=%s exceeded at %s",
				n.Name, n.CreationTimestamp.UTC().Format(time.RFC3339), n.Labels[policy.TTLLabel], now.Format(time.RFC3339)),
			NextSteps: []string{
				fmt.Sprintf("kubectl describe ns %s", n.Name),
				fmt.Sprintf("kubectl get all -n %s", n.Name),
			},
		})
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
		report.Findings = append(report.Findings, Finding{
			Kind:      "PersistentVolumeClaim",
			Namespace: p.Namespace,
			Name:      p.Name,
			Code:      "unbound_expired_ttl",
			Message:   "unbound PVC TTL has expired",
			Evidence: fmt.Sprintf("PVC/%s/%s phase=Pending created=%s ttl=%s exceeded at %s",
				p.Namespace, p.Name, p.CreationTimestamp.UTC().Format(time.RFC3339), p.Labels[policy.TTLLabel], now.Format(time.RFC3339)),
			NextSteps: []string{
				fmt.Sprintf("kubectl -n %s describe pvc %s", p.Namespace, p.Name),
				fmt.Sprintf("kubectl -n %s get events --field-selector involvedObject.name=%s", p.Namespace, p.Name),
			},
		})
		if protected(p.Namespace, p.Labels) {
			report.SkippedProtected = append(report.SkippedProtected, "PersistentVolumeClaim/"+p.Namespace+"/"+p.Name)
			continue
		}
		report.Actions = append(report.Actions, Action{"PersistentVolumeClaim", p.Namespace, p.Name, "flag-expired", "observed"})
	}
	return report, errors.Join(errs...)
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
