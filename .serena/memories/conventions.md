# Conventions

Subdirectory `CLAUDE.md` files override locally. Root CLAUDE.md is the project contract.

## Go

- 140-char lines (`lll`); gofmt; 1.25+ idioms (`range` ints, `slices`/`maps`/`cmp`, `errors.Join`)
- Wrap errors `%w`; sentinels; `errors.Is`/`As`; no panics
- Handler errors: `CriticalError` (no requeue) vs `RecoverableError` (requeue). See `mem:controllers/core`
- Interfaces at consumer; constructor DI; no globals
- App logs: zerolog JSON. Never log secrets/tokens
- `//nolint:linter // reason` required; nolintlint wants explanation except funlen/lll/gocyclo

## Lint thresholds

- gocyclo 12, gocognit 20, funlen 200 lines / 50 statements, dupl 100, mnd on (tests exempt)
- `.golangci.yml` excludes `test/` path; many linters skipped on `*_test.go`
- Tests: Ginkgo/Gomega; fake client; `zerolog.Nop()`; `suite_test.go` in pkg

## API / CRDs

- Resource kinds only via `common.ResourceKind` constants. See `mem:api/core`
- After CRD comment/type changes: `make generate && make manifests`; sync `helm/templates/*-crd.yaml` and `docs/content/docs/api.md` (`make helm`, `make doc`)
- controller-gen may rewrite CRD YAML (including `controller-gen.kubebuilder.io/version` after a tools bump)

## Git

- Conventional commits: `feat:`, `fix:`, `chore:`, `docs:`, `refactor:`, `test:` (optional scope)
- Do not commit `.serena/`
- Branch namespace often `golgoth31/`
