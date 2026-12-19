# Task completion

After code changes:

1. `make test`
2. `make lint`
3. If CRD types/markers/comments changed: `make generate && make manifests`, then `make helm` and `make doc` as needed
4. If coverage-sensitive: `make test-coverage` (must stay >= `COVERAGE_THRESHOLD`, currently 62)

PRs: tests, coverage gate, lint, generated code current. GitHub only runs Test Coverage, not lint.

If `go vet` fails after a dependency bump, check k8s.io vs controller-runtime vs structured-merge-diff alignment before rewriting tests. See `mem:tech_stack`.

Do not claim done without the commands above succeeding.
