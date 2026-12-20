# Flow Controller

Orchestrates multi-resource scaling workflows across K8s and GCP resources.

## Architecture

Same Chain of Responsibility pattern as the k8s/gcp controllers. One handler per
reconciliation step; services are injected into handlers for the business logic.

```
FetchHandler -> FinalizerHandler -> ProcessingHandler -> StatusHandler
```

- **FetchHandler** - Loads the Flow from the API server
- **FinalizerHandler** - Adds/removes `kubecloudscaler.cloud/flow-finalizer` via
  optimistic-locked Patch. NotFound is treated as a no-op (the Flow was deleted between
  Fetch and Patch); on success `ctx.Flow` is refreshed so later handlers see the current
  ResourceVersion.
- **ProcessingHandler** - Delegates to the `FlowProcessor` service. Populates
  `ctx.ProcessingError` only on failure. Never short-circuits so StatusHandler can still
  run. The controller then classifies `ctx.ProcessingError` as CriticalError
  (ValidationError) or RecoverableError independently of the chain's returned error —
  StatusHandler failing to persist must not downgrade a ValidationError to a hot-requeuing
  RecoverableError.
- **StatusHandler** - Lists the K8s/Gcp children labelled `flow=<name>` and builds
  `status.resources` from each child's labels (`flow`, `resource`), current period, and
  `Ready` condition. Evaluates `status.currentPeriod` as the parent window
  (`spec.periods`, without any per-resource delay). Rolls `ctx.ProcessingError` and the
  children into the `Ready` condition via `service.RollupFlowReady` (reasons: `Reconciled`,
  `ChildrenNotReady`, `ChildScalingFailed`, `InvalidFlow`) and persists the result through
  `StatusUpdater`. `InvalidFlow` covers any processing failure, including a period that
  cannot be evaluated; its message names the cause. `status.resources` is sorted by Kind
  then Name so equal statuses compare equal. A stale-generation write is skipped and
  requeued. If listing the children fails, no status is written (Ready keeps its previous
  value) and a RecoverableError is returned, unless processing failed: then `InvalidFlow` is
  still written with the previous `status.resources`. A period that cannot be evaluated is
  returned as a CriticalError after the status write. Arms the success requeue
  (`ReconcileSuccessDuration`) only when processing actually succeeded; transient
  processing failures fall through to the controller's `ReconcileErrorDuration` default.

Injected services:

- **FlowProcessor** - Core workflow processing (validate → map → create)
- **FlowValidator** - Validates flow configuration; returns `*ValidationError` for
  user-config mistakes. See `service/errors.go` for the full closed set of reason
  constants.
- **ResourceCreator** - Creates child K8s/Gcp resources; builds deterministic
  collision-safe names via `childResourceName`
- **ResourceMapper** - Maps flow definitions to resource specs; `*ValidationError` for
  ambiguous / unknown / duplicate resources
- **StatusUpdater** - Takes the desired `FlowStatus` (its `observedGeneration` is the single
  generation source) and persists `status.observedGeneration`, `Ready`, `currentPeriod`, and
  `resources` via an optimistic-locked merge patch with conflict retry; skips the patch
  when the desired status is semantically equal to the stored one; removes the legacy
  `Processed` condition type
- **TimeCalculator** - Computes timing delays. Recurring periods are allowed to cross
  midnight for duration math; equal start/end values are rejected except for a recurring
  00:00→00:00 full-day end-of-day window. Admission validation rejects cross-midnight
  recurring windows consistently with `pkg/period`, so a 22:00→02:00 Flow is rejected before
  reconciliation rather than failing only at activation. An end of 00:00 is treated as the
  end of the current day.

## Key Patterns

- Orchestrates creation of child `K8s` and `Gcp` CRD resources
- Cascading scaling with configurable delays between resources
- Status aggregation from all child resources
- Flow validation ensures referenced resources and configurations are valid

## Tests

- Service layer tests: `service/*_test.go`
