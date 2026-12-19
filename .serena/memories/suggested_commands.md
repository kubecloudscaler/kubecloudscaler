# Suggested commands

Run from repo root. Makefile installs tools into `./bin`.

- `make help`
- `make build` — manifests, generate, fmt, vet, `bin/kubecloudscaler`
- `make test` — manifests, generate, fmt, vet, envtest, unit tests excluding e2e; writes `cover.out`
- `make test-coverage` — coverage + HTML; fails below `COVERAGE_THRESHOLD` (default 62)
- `make test-e2e` — Kind cluster `KIND_CLUSTER` (default `test-test-e2e`); needs Kind + Docker
- `make lint` / `make lint-fix` / `make lint-config` — `./bin/golangci-lint` v2
- `make generate` — DeepCopy
- `make manifests` — CRDs, RBAC, webhooks into `config/`
- `make helm` — regenerate `helm/` via helmify
- `make doc` — regenerate `docs/content/docs/api.md`
- `make run` — local manager; generates webhook certs under `tmp/k8s-webhook-server/serving-certs`
- `make install` / `make deploy` / `make undeploy`

Darwin / this environment:

- Git through `rtk git …` (status, diff, log, push). rtk truncates `go vet` output; capture full `go vet` to a file when diagnosing compile errors
- Full compiler/test logs: `rtk proxy` or write to a file if the wrapper truncates
- `gh` for GitHub PRs/CI on `kubecloudscaler/kubecloudscaler`
