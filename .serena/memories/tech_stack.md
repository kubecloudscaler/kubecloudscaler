# Tech stack

- Module: `github.com/kubecloudscaler/kubecloudscaler`
- go.mod: `go 1.27.3`. Local Darwin toolchain may be newer (1.27.4)
- controller-runtime `v0.25.3` (targets k8s 0.37). v0.26 targets k8s 0.38 and was unpublished when holds were added
- k8s.io/api, apimachinery, client-go: `v0.37.4`
- kube-openapi pinned `v0.0.0-20260821135717-be32def86098`; structured-merge-diff/`v6` only. k8s 0.38 or newer kube-openapi pulls structured-merge-diff/v7 and breaks vet
- Renovate holds: k8s.io 0.37.x, controller-runtime 0.25.x; kube-openapi and structured-merge-diff updates disabled. kubernetes-group uses globs `k8s.io/**`. Never automerge k8s/sigs/golangci-lint
- Logging: zerolog in app code; zap only as controller-runtime logger. depguard denies logrus and forbids zap as app logger (`Use github.com/rs/zerolog`)
- Metrics: Prometheus namespace `kubecloudscaler` (exported names like `kubecloudscaler_reconcile_total`)
- Tests: Ginkgo v2 + Gomega; testify also present; envtest for API server
- Build tools in `./bin` via Makefile: controller-gen v0.23.0, kustomize, golangci-lint v2.16.0, helmify v0.4.20
- ENVTEST_VERSION derived from controller-runtime minor (`release-0.25`); ENVTEST_K8S_VERSION derived from k8s.io/api minor (`1.37`). Do not request envtest 1.38 while on k8s 0.37
- golangci-lint < v2.14 cannot typecheck this tree on Go 1.27. Use Makefile `./bin/golangci-lint`, not an older PATH binary
- Container: Docker; chart in `helm/`
- Darwin: envtest assets land in `bin/k8s/<ver>-darwin-arm64`. `column -t` is used by `make test-coverage`
- Serena: project `kubecloudscaler`, language server `go` (`gopls` on PATH). Generated `zz_generated*.go`, `docs/`, `helm/`, and `bin/` are ignored by Serena indexing
