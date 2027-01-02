set shell := ["bash", "-cu"]

check:
    gofmt -w .
    go vet ./...

test:
    go test -race ./...

build:
    go build -o /tmp/kube-opsguard ./cmd/kube-opsguard

validate-k8s:
    for f in deploy/k8s/*.yaml; do yq -e '.' "$f" >/dev/null; done

sec-scan:
    zizmor .github/workflows/ci.yml
    trivy config deploy/k8s

diagram:
    d2 docs/architecture.d2 docs/architecture.svg --theme=200 --pad=24
