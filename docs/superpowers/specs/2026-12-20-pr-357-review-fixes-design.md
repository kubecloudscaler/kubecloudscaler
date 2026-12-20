# PR #357 Review Fixes Design

## Goal

Fix all correctness, safety, compatibility, test, and documentation findings from the PR #357 review without introducing avoidable downstream Go API or served-CRD breaks.

## Constraints

- Preserve existing exported `AnnotationManager` method signatures and existing exported config/resource struct layouts.
- Do not change defaulting behavior on existing served API versions; intentional new defaults require a new API version or explicit migration.
- Preserve legacy annotation readability and document unavoidable legacy ambiguity rather than silently guessing.
- Follow TDD: each behavior change gets a failing regression test before implementation.
- Keep changes focused on the reviewed findings; no unrelated refactoring.

## 1. Public API and CRD compatibility

### Annotation manager

Keep the existing `AnnotationManager` interface unchanged. Add a separate optional interface:

```go
type BoundsRestore struct {
    Min, Max             *int32
    MinPresent, MaxPresent bool
    Restored             bool
}

type OptionalBoundsAnnotationManager interface {
    AddMinMaxBounds(
        annot map[string]string,
        curPeriod *periodPkg.Period,
        minReplicas, maxReplicas *int32,
    ) map[string]string
    RestoreMinMaxBounds(
        annot map[string]string,
    ) (BoundsRestore, map[string]string, error)
}
```

`Restored=true` means no original-state payload remains and no restore action is needed. `MinPresent` and `MaxPresent` distinguish an originally absent field from an explicit zero. The built-in manager implements both interfaces. Existing strategies accept the original interface and use the optional interface when implemented, with the legacy path as fallback for external implementations.

Do not add `DryRun` or other fields to existing exported config/resource structs. Add additive constructor/options APIs for dry-run behavior and retain existing constructors as compatibility wrappers.

### Served CRDs

Revert the PR's new `default: true`/required-field changes on v1alpha1 and v1alpha2. Preserve their previous schemas. Do not alter v1alpha3 behavior as part of this compatibility fix. Any future default change must use a new API version or an explicit migration with omitted-versus-explicit-false tests.

## 2. Min/max restoration

Use a versioned JSON original-bounds payload, separate from the legacy min/max annotations. The payload records:

- payload version;
- whether min was present and its value;
- whether max was present and its value.

On the first down/up transition, capture the current bounds and their presence only when no original-state payload or legacy original-value annotations exist. Repeated down/up reconciliations reuse the captured payload and never recapture the period-mutated values.

On restore:

- Use the versioned payload when present; otherwise use the legacy compatibility path.
- Restore absent optional fields as nil and explicit zero as zero.
- HPA requires a restorable max; if a required max cannot be restored, return an error and leave restoration state available for retry.
- Do not coerce an absent min to zero in resource adapters.
- Remove original-state annotations only as part of the successful restore update; parse failures leave them intact for retry.

Legacy `max-original-value: "0"` is inherently ambiguous: old code wrote it for both an absent max and an explicit zero. Keep legacy behavior for those annotations and document that an originally absent max cannot be reconstructed safely. Do not silently reinterpret it as nil. New operations use the versioned payload. Affected legacy resources require manual migration; migration tests document the compatibility behavior and the manual step.

## 3. Conversion annotations

Convert from deep copies of source objects and metadata. Never mutate the source object's annotations.

Add a versioned resource-names payload for non-nil name slices. It records whether the slice was present and contains a deep copy of its values. When neither a versioned nor a legacy payload exists, names are nil; an explicitly empty non-nil slice is preserved as an empty slice. Conversion always assigns `Resources.Names`, including nil, so reused destination objects cannot retain stale values.

Read the versioned payload first, then fall back to the legacy annotation. Decode legacy JSON arrays and legacy comma-separated input. Delete only conversion-owned keys from the destination metadata; preserve unrelated annotations. Update comments to describe direction-specific annotation location and JSON encoding accurately.

Tests must cover input immutability, repeated conversion, destination reuse, stale annotations, unrelated annotations, nil versus empty slices, and legacy payloads.

## 4. Authentication and finalization

For a secret-fetch failure during deletion, append the auth failure and set an internal `SkipScaling` context flag. Period and scaling handlers must pass directly to the status handler without configuring or invoking resource clients. The status/finalizer handler then retains or removes the finalizer according to the recorded failure.

For a non-deletion secret-fetch failure, return the existing recoverable error. Context cancellation must propagate immediately rather than entering best-effort deletion handling.

Do not overwrite earlier success or failure results in scaling handlers. Preserve partial results and call the status handler before returning a classified scaling error.

## 5. Resource processing and error propagation

Keep the existing `ResourceLister` interface unchanged. Add an optional failure-collecting lister interface:

```go
type ItemFailure struct {
    Namespace string
    Name      string
    Err       error
}

type ResourceListerWithFailures interface {
    ListWithFailures(
        ctx context.Context,
        namespace string,
        opts metaV1.ListOptions,
    ) ([]ResourceItem, []ItemFailure, error)
}
```

Built-in ScaledObject, ARS, and CNPG adapters implement the optional interface. The processor uses it when available, records conversion failures with kind/namespace/name, logs them, and continues processing valid items. Legacy listers retain the existing path.

Process all items where possible. Record and log per-item get/strategy/update failures with resource identity. After processing, return an aggregated error for failed items so reconciliation is retried; preserve partial success/failure results. Context cancellation and deadline errors propagate immediately.

Scaling handlers call the status handler before returning a recoverable scaling error. Controllers must not convert unexpected errors into a successful requeue result; return them to controller-runtime for normal error backoff.

## 6. Flow ownership and cleanup

List candidates by the Flow label, but delete only children controlled by that Flow UID. Use `metav1.IsControlledBy` or an equivalent owner-UID check. Maintain separate wanted sets for K8s and GCP children so a kind change with the same resource name removes the stale child.

Use `client.IgnoreNotFound` for deletion races. Do not adopt or update an existing object with a different or missing controller owner; return a conflict instead. Reapply the desired controller reference only after ownership has been verified. Update service and interface comments to describe the actual ownership contract.

## 7. Webhook validation

Replace the webhook's call to clock-dependent `period.New` with deterministic configuration validation. The validator parses timezone and time fields and applies start/end ordering rules without evaluating whether the period is active on the current day.

Recurring overnight windows remain unsupported and are rejected consistently; fixed periods validate their actual timestamps. Flow timing validation must use the same rules rather than accepting a different contract.

## 8. HPA and resource registry

Use one registry for canonical resource kinds, factory construction, discovery, and aliases. Add canonical `hpa` to discovery and map the legacy `horizontalpodautoscalers` alias to it for compatibility. `GetAvailableResources` returns a defensive copy of canonical names. Update usage and API documentation to use `hpa` and accurate copy semantics.

Add positive factory tests for HPA construction and scaling, plus a registry invariant test.

## 9. GCP VM selection and transitions

When `names` is configured, report each configured name that was not found as a failed result instead of returning a successful no-op. Apply names and label selectors as an intersection where both are allowed, and test missing names, combined filters, and start as well as stop paths.

Recognize all supported GCP transitional states before mutation, including provisioning, staging, stopping, starting, suspending, and repairing states. Record transitional instances as failed with a clear reason and issue no stop/start request. Add a state-matrix test that asserts both status and zero mutation requests.

## 10. Documentation and comments

Correct all reviewed documentation issues:

- GCP `restoreOnDelete` applies `defaultPeriodType`; it does not restore the pre-CR state.
- Flow cleanup is owner-checked and per-kind.
- Replica parsing uses checked conversions without unsupported safety claims.
- HPA names and defensive-copy comments are accurate.
- Conversion annotations document direction, location, and JSON encoding.
- Auth failure behavior and min/max return values are documented, including nil versus zero and `Restored` semantics.
- Grace-period usage documentation matches parsed-but-unused behavior.
- Document that Flow does not currently support dry-run and describe testing child scalers directly.
- Reserved K8s fields are documented as reserved/unused.

Regenerate CRD, Helm, and API documentation after comment changes.

## 11. Verification

- Add failing regression tests before each production change and verify they fail for the intended reason.
- Run affected package tests, then the full Go test suite with envtest binaries installed.
- Run `make lint`, `make generate && make manifests`, and `git diff --check`.
- Verify generated files are up to date and no unrelated files are modified.
- Re-run the focused review after fixes.
