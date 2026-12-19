# Controllers

Three reconcilers: `internal/controller/k8s`, `gcp`, `flow`.

## k8s / gcp chain

`FetchHandler -> FinalizerHandler -> AuthHandler -> PeriodHandler -> ScalingHandler -> StatusHandler`

- One handler per step; state on `ReconciliationContext`
- `next.Execute` only if `next != nil`
- CriticalError: stop, no requeue. RecoverableError: stop, requeue. nil: continue
- PeriodHandler uses `utils.SetActivePeriod()`; `ErrRunOncePeriod` sentinel
- ScalingHandler delegates to `pkg/resources.NewResource` → `SetState`
- Default error requeue: `utils.ReconcileErrorDuration` (10m)
- Status: retry on 409; never mix status and spec updates
- Chain order changes need review; new steps = new handlers in `service/handlers/`
- TDD mandatory on `internal/controller/*/service/`

## Flow chain

`FetchHandler -> FinalizerHandler -> ProcessingHandler -> StatusHandler`

- Finalizer Patch; NotFound is no-op; refresh `ctx.Flow` after success
- ProcessingHandler always sets `ctx.Condition`; never short-circuits so status can persist
- Controller classifies `ctx.ProcessingError` independently of chain error so StatusHandler failure cannot downgrade ValidationError to RecoverableError
- `pkg/period` currently rejects cross-midnight recurring windows; Flow TimeCalculator allows them — 22:00→02:00 can validate then fail activation

## Resources

k8s: deployments, statefulsets, cronjobs, HPAs, GitHub ARS, KEDA ScaledObjects, CNPG, Altinity ClickHouse + Keeper.

gcp: see `mem:gcp/core`.
