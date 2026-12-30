Output assets/demo.gif
Set Shell "bash"
Set FontSize 14
Set Width 980
Set Height 520
Set Theme "Catppuccin Mocha"
Set Padding 18

Type "go test -race -v ./internal/policy ./internal/reconciler"
Enter
Sleep 4s
Type "yq '.spec.versions[0].schema.openAPIV3Schema.properties.spec.properties | keys' deploy/k8s/crd-ttlpolicy.yaml"
Enter
Sleep 2s
Type "go vet ./... && echo 'kube-opsguard ready!'"
Enter
Sleep 2s
