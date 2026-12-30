# kube-opsguard

A small Kubernetes FinOps and TTL guardrail controller. It reports expired resources and missing workload resource budgets, and can scale expired non-production Deployments to zero after an operator explicitly disables dry run.

```mermaid
flowchart LR
  API[Kubernetes API] --> Client[client-go]
  Client --> Policy[TTL and safety policy]
  Policy --> Reconciler[Reconciler]
  Reconciler --> Report[Findings and actions]
  Reconciler -->|opt-in only| Mutate[Scale Deployment to zero]
  Metrics[/healthz and /metrics/] --> Reconciler
```

## Safety

- Dry run defaults to `true`; mutations require `--dry-run=false`.
- `kube-system`, `kube-public`, `kube-node-lease`, `default`, `argocd`, and `opsguard-system` are protected.
- Resources labeled `env=prod`, `environment=prod`, or `opsguard.io/env=prod` are never auto-mutated.
- Expired namespaces and unbound PVCs are reported only. Deployments are the only resource that can be changed, by scaling replicas to zero.

TTL values use Go durations (`24h`, `30m`) or day suffixes (`7d`, `14d`) in the `opsguard.io/ttl` label. The controller checks Deployments, Namespaces, and pending PVCs, and reports Deployments without CPU and memory requests and limits.

## Local use

```sh
go test -race ./...
go vet ./...
go run ./cmd/kube-opsguard --kubeconfig ~/.kube/config --once --json
go run ./cmd/kube-opsguard --kubeconfig ~/.kube/config --dry-run=false
```

## Kubernetes

Build and publish the image referenced by `deploy/k8s/deployment.yaml`, then apply the manifests:

```sh
kubectl apply -k deploy/k8s
kubectl -n opsguard-system logs deploy/kube-opsguard
```

The deployment starts in dry-run mode. RBAC grants read access to namespaces and PVCs and allows Deployment updates for opt-in scaling. The `TTLPolicy` CRD includes `businessHours` shielding (`opsguard.io/business-hours: "09:00-18:00@Europe/Istanbul"` or `--business-hours`) and `activityProbe` / `opsguard.io/last-active` deferral so active or business-hour workloads are not scaled down prematurely.

## Demo

![kube-opsguard demo](assets/demo.gif)

## Troubleshooting & Architectural Trade-offs

- **Fake-Client Nil Replicas Edge Case:** `client-go`'s `fake.NewSimpleClientset()` leaves `Deployment.Spec.Replicas` as `nil` when omitted, which differs from API-server defaulting (`1`). Explicit pointer initialization in tests and nil-safe checks in reconciliation prevented false positives on protected production workloads.
- **Business-Hours Shielding & Activity Deferral Over Blind TTL:** Wall-clock TTL alone disrupts active developer sandboxes during work hours. Evaluating `opsguard.io/business-hours` (IANA timezone + weekday guard) and `opsguard.io/last-active` / `ActivityChecker` before scaling eliminates surprise mid-day teardowns while still reclaiming overnight waste.
- **Scale-to-Zero vs. Delete:** Only Deployments are scaled to `0` replicas (never deleted); expired Namespaces and pending PVCs are flagged as findings only, preserving auditability and instant rollback.

## Teardown / Cleanup

```sh
kubectl delete -k deploy/k8s
```
