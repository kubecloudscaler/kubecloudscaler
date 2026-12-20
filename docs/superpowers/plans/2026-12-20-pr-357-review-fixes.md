# PR #357 Review Fixes Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Fix all PR #357 review findings while preserving existing exported Go APIs and served CRD behavior.

**Architecture:** Add optional, backward-compatible interfaces for presence-aware replica state and per-item list failures. Use context-scoped dry-run options so exported config/resource structs remain unchanged. Keep controller, Flow, webhook, registry, and GCP changes in separate independently testable task groups.

**Tech Stack:** Go 1.25+, Kubernetes controller-runtime/client-go, Ginkgo/Gomega, testify, zerolog.

**Spec:** `docs/superpowers/specs/2026-12-20-pr-357-review-fixes-design.md`

## Global Constraints

- Preserve existing exported `AnnotationManager` method signatures and existing exported config/resource struct layouts.
- Do not change defaulting behavior on existing served API versions; intentional new defaults require a new API version or explicit migration.
- Preserve legacy annotation readability and document unavoidable legacy ambiguity rather than silently guessing.
- Follow TDD: each behavior change gets a failing regression test before implementation.
- Keep changes focused on the reviewed findings; no unrelated refactoring.
- Do not modify the pre-existing `.serena/` working-tree changes.

## Review Focus

- Legacy `max-original-value: "0"` is ambiguous; Task 1 must prove legacy behavior remains readable and new payloads preserve absent versus explicit zero.
- Nil versus empty `resources.names` and source metadata mutation; Task 2 must prove repeated round trips are lossless and source objects are unchanged.
- Missing auth secrets during deletion with nil clients; Task 3 must prove the chain reaches status without panicking and retains the auth failure.
- Foreign or missing Flow owner references and same-name cross-kind children; Task 4 must prove only owned children are deleted.
- Current-day-dependent webhook validation; Task 5 must prove identical input has identical admission result on different weekdays.
- Missing VM names and transitional GCP states; Task 7 must prove failed status and zero mutation requests.

---

### Task 1: Presence-aware min/max restoration

**Files:**
- Create: `pkg/k8s/utils/bounds.go`
- Modify: `pkg/k8s/utils/annotation_manager.go`
- Modify: `pkg/k8s/utils/interfaces.go`
- Modify: `pkg/k8s/utils/testutil/mocks.go`
- Modify: `pkg/k8s/resources/base/strategies.go`
- Test: `pkg/k8s/utils/annotation_manager_test.go`
- Test: `pkg/k8s/resources/base/strategies_test.go`

**Interfaces:**
- Consumes: existing `AnnotationManager` and `periodPkg.Period`.
- Produces: `BoundsRestore`, `OptionalBoundsAnnotationManager`, `RequiredMaxReplicas`, `MinMaxReplicasGetterWithError`, and `NewMinMaxReplicasStrategyWithErrorGetter` defined below. Restore the `main` signatures `AddMinMaxAnnotations(..., max int32)` and `RestoreMinMaxAnnotations(...) (bool, *int32, int32, map[string]string, error)`; pointer-aware operations are additive.

- [ ] **Step 1: Write failing regression tests**

Add Ginkgo `It` blocks to the existing `Describe("AnnotationManager")` in `pkg/k8s/utils/annotation_manager_test.go`, using its `mockPeriod` and `Expect` assertions:

```go
It("preserves an absent max across repeated scaling", func() {
    am := NewAnnotationManager().(OptionalBoundsAnnotationManager)
    annotations := am.AddMinMaxBounds(nil, mockPeriod, ptr.To(int32(2)), nil)
    annotations = am.AddMinMaxBounds(annotations, mockPeriod, ptr.To(int32(0)), ptr.To(int32(5)))

    restored, _, err := am.RestoreMinMaxBounds(annotations)
    Expect(err).NotTo(HaveOccurred())
    Expect(restored.Restored).To(BeFalse())
    Expect(*restored.Min).To(Equal(int32(2)))
    Expect(restored.MaxPresent).To(BeFalse())
    Expect(restored.Max).To(BeNil())
})

It("distinguishes an explicit zero from an absent min", func() {
    am := NewAnnotationManager().(OptionalBoundsAnnotationManager)
    annotations := am.AddMinMaxBounds(nil, mockPeriod, nil, ptr.To(int32(0)))

    restored, _, err := am.RestoreMinMaxBounds(annotations)
    Expect(err).NotTo(HaveOccurred())
    Expect(restored.MinPresent).To(BeFalse())
    Expect(restored.MaxPresent).To(BeTrue())
    Expect(*restored.Max).To(Equal(int32(0)))
})
```

Add the following test type and tests to `pkg/k8s/resources/base/strategies_test.go`, using its existing `newTestPeriod` helper:

```go
type requiredMaxResource struct{ *mockResourceItem }

func (requiredMaxResource) RequiresMaxReplicas() bool { return true }

func TestMinMaxStrategyReturnsErrorForMissingRequiredMax(t *testing.T) {
    am := utils.NewAnnotationManager()
    optional := am.(utils.OptionalBoundsAnnotationManager)
    annotations := optional.AddMinMaxBounds(nil, newTestPeriod(), ptr.To(int32(1)), nil)
    resource := &requiredMaxResource{&mockResourceItem{
        name: "hpa", namespace: "default", annotations: annotations,
    }}
    strategy := NewMinMaxReplicasStrategy(
        "hpa",
        func(ResourceItem) (*int32, *int32) { return ptr.To(int32(0)), ptr.To(int32(5)) },
        func(ResourceItem, *int32, *int32) {},
        testLogger(),
        am,
    )

    restored, err := strategy.ApplyScaling(context.Background(), resource, "restore", nil)
    require.Error(t, err)
    assert.False(t, restored)
}

func TestMinMaxStrategyErrorGetterRejectsOutOfRange(t *testing.T) {
    expected := errors.New("out of range")
    strategy := NewMinMaxReplicasStrategyWithErrorGetter(
        "ars",
        func(ResourceItem) (*int32, *int32, error) { return nil, nil, expected },
        func(ResourceItem, *int32, *int32) {},
        testLogger(),
        utils.NewAnnotationManager(),
    )

    _, err := strategy.ApplyScaling(context.Background(), &mockResourceItem{}, "down", newTestPeriod())
    require.ErrorIs(t, err, expected)
}
```

Add `errors` to the `pkg/k8s/resources/base/strategies_test.go` imports.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./pkg/k8s/utils ./pkg/k8s/resources/base -count=1`

Expected: FAIL because `AddMinMaxBounds`, `RestoreMinMaxBounds`, `BoundsRestore`, `RequiredMaxReplicas`, and `NewMinMaxReplicasStrategyWithErrorGetter` do not exist.

- [ ] **Step 3: Write minimal implementation**

In `pkg/k8s/utils/bounds.go`, define:

```go
type BoundsRestore struct {
    Min, Max               *int32
    MinPresent, MaxPresent bool
    Restored               bool
}

type OptionalBoundsAnnotationManager interface {
    AddMinMaxBounds(map[string]string, *periodPkg.Period, *int32, *int32) map[string]string
    RestoreMinMaxBounds(map[string]string) (BoundsRestore, map[string]string, error)
}
```

In `pkg/k8s/resources/base/strategies.go`, define:

```go
type RequiredMaxReplicas interface {
    RequiresMaxReplicas() bool
}

type MinMaxReplicasGetterWithError func(ResourceItem) (*int32, *int32, error)

func NewMinMaxReplicasStrategyWithErrorGetter(
    kind string,
    get MinMaxReplicasGetterWithError,
    set func(ResourceItem, *int32, *int32),
    logger *zerolog.Logger,
    annotationMgr utils.AnnotationManager,
) *MinMaxReplicasStrategy
```

Use an unexported `originalBoundsV2Annotation = AnnotationsPrefix + "/original-bounds-v2"` JSON payload with `Version`, `MinPresent`, `Min`, `MaxPresent`, and `Max` fields. In `AddMinMaxBounds`, write the payload only when neither the payload nor legacy original-value annotations exist. In `RestoreMinMaxBounds`, decode the payload, return presence-aware values, and leave annotations unchanged on parse errors. In `MinMaxReplicasStrategy.ApplyScaling`, use the optional interface when implemented, return an error when a `RequiredMaxReplicas` resource lacks a required max, and call the error-returning getter when constructed with `NewMinMaxReplicasStrategyWithErrorGetter`. Replace annotation `strconv.Atoi` plus `int32` conversion with `strconv.ParseInt(value, 10, 32)` and remove unsupported `nolint:gosec` justifications.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./pkg/k8s/utils ./pkg/k8s/resources/base -count=1`

Expected: PASS, including existing legacy annotation tests.

- [ ] **Step 5: Commit**

```bash
git add pkg/k8s/utils/bounds.go pkg/k8s/utils/annotation_manager.go pkg/k8s/utils/interfaces.go pkg/k8s/utils/testutil/mocks.go pkg/k8s/utils/benchmarks_test.go pkg/k8s/utils/integration_test.go pkg/k8s/resources/base/strategies.go pkg/k8s/utils/annotation_manager_test.go pkg/k8s/resources/base/strategies_test.go
git commit -m "fix: preserve original replica bounds"
```

### Task 2: Lossless conversion and served CRD compatibility

**Files:**
- Modify: `api/v1alpha1/conversion_annotations.go`
- Modify: `api/v1alpha1/k8s_conversion.go`
- Modify: `api/v1alpha1/gcp_conversion.go`
- Modify: `api/v1alpha1/k8s_types.go`
- Modify: `api/v1alpha1/gcp_types.go`
- Modify: `api/v1alpha2/k8s_types.go`
- Test: `api/v1alpha1/k8s_conversion_test.go`
- Test: `api/v1alpha1/gcp_conversion_test.go`
- Generated: `config/crd/bases/*.yaml`, `helm/templates/*-crd.yaml`, `docs/content/docs/api.md`

**Interfaces:**
- Consumes: Task 1 is independent; conversion code does not depend on its new types.
- Produces: versioned resource-names annotation decoding/encoding used only inside `api/v1alpha1`.

- [ ] **Step 1: Write failing regression tests**

Add `TestK8sConversionResourceNamesRoundTripPreservesEmptyAndDoesNotMutateSource` and the GCP equivalent:

```go
func TestK8sConversionResourceNamesRoundTripPreservesEmptyAndDoesNotMutateSource(t *testing.T) {
    src := &v1alpha3.K8s{
        ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{"keep": "me"}},
        Spec: v1alpha3.K8sSpec{Resources: common.Resources{Names: []string{}}},
    }
    before := src.DeepCopy()
    intermediate := &K8s{}
    require.NoError(t, intermediate.ConvertFrom(src))
    assert.Equal(t, before, src)

    result := &v1alpha3.K8s{}
    require.NoError(t, intermediate.ConvertTo(result))
    assert.NotNil(t, result.Spec.Resources.Names)
    assert.Empty(t, result.Spec.Resources.Names)
    assert.Equal(t, "me", result.Annotations["keep"])
}
```

Add stale-annotation, destination-reuse, nil-versus-empty, unrelated-annotation, and legacy-payload cases to both conversion test files.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./api/v1alpha1 -run 'TestK8sConversionResourceNames|TestGcpConversionResourceNames' -count=1`

Expected: FAIL because source metadata is mutated, stale names can return, and empty/nil names are not preserved.

- [ ] **Step 3: Write minimal implementation**

Deep-copy source objects and `ObjectMeta` before conversion. Add a versioned resource-names payload for non-nil slices; absence of both versioned and legacy payloads means nil. Read versioned payload first, then legacy JSON/comma-separated values. Always assign `Resources.Names`, including nil, and delete only conversion-owned keys from the destination. Revert these tags/markers to their previous forms:

```go
ForceExcludeSystemNamespaces bool `json:"forceExcludeSystemNamespaces,omitempty"`
RestoreOnDelete               bool `json:"restoreOnDelete,omitempty"`
```

Remove the newly added `+kubebuilder:default:=true` markers from v1alpha1/v1alpha2; do not change v1alpha3 behavior.

- [ ] **Step 4: Run tests and regenerate artifacts**

Run: `go test ./api/v1alpha1 -count=1`
Run: `make generate && make manifests && make helm && make doc`
Run: `git diff --check`

Expected: PASS and generated schemas no longer contain the PR's new v1alpha1/v1alpha2 defaults.

- [ ] **Step 5: Commit**

```bash
git add api/v1alpha1 api/v1alpha2 config/crd/bases helm/templates docs/content/docs/api.md
git commit -m "fix: preserve conversion names and CRD compatibility"
```

### Task 3: Controller finalization, error propagation, and dry-run

**Files:**
- Create: `pkg/k8s/utils/dry_run.go`
- Create: `pkg/gcp/utils/dry_run.go`
- Create: `pkg/k8s/resources/base/lister.go`
- Modify: `pkg/k8s/utils/types.go`
- Modify: `pkg/k8s/resources/base/processor.go`
- Modify: `pkg/k8s/resources/scaledobjects/adapter.go`
- Modify: `pkg/k8s/resources/cnpg/adapter.go`
- Modify: `pkg/k8s/resources/github_autoscalingrunnersets/adapter.go`
- Modify: `pkg/k8s/resources/hpa/adapter.go`
- Modify: `internal/controller/k8s/service/context.go`
- Modify: `internal/controller/k8s/service/handlers/auth_handler.go`
- Modify: `internal/controller/gcp/service/handlers/auth_handler.go`
- Modify: `internal/controller/k8s/service/handlers/period_handler.go`
- Modify: `internal/controller/gcp/service/handlers/period_handler.go`
- Modify: `internal/controller/k8s/service/handlers/scaling_handler.go`
- Modify: `internal/controller/gcp/service/handlers/scaling_handler.go`
- Modify: `internal/controller/k8s/scaler_controller.go`
- Modify: `internal/controller/gcp/scaler_controller.go`
- Test: affected handler, processor, adapter, and controller test files

**Interfaces:**
- Consumes: Task 1's `OptionalBoundsAnnotationManager`, `RequiredMaxReplicas`, and `MinMaxReplicasGetterWithError`.
- Produces: `ResourceListerWithFailures`, `ItemFailure`, `SkipScaling` context state, and context-scoped dry-run helpers. Existing public constructors remain wrappers.

- [ ] **Step 1: Write failing regression tests**

Add these tests to `pkg/k8s/resources/base/processor_test.go`:

```go
type mockFailureLister struct{ mockLister }

func (m *mockFailureLister) ListWithFailures(
    context.Context, string, metaV1.ListOptions,
) ([]ResourceItem, []ItemFailure, error) {
    return []ResourceItem{newItem("ok", "default")},
        []ItemFailure{{Namespace: "default", Name: "bad", Err: errors.New("bad object")}}, nil
}

func TestProcessorContinuesAfterItemConversionFailure(t *testing.T) {
    processor := newTestProcessor(
        &mockFailureLister{},
        &mockGetter{getFn: func(_ context.Context, _, name string, _ metaV1.GetOptions) (ResourceItem, error) {
            return newItem(name, "default"), nil
        }},
        &mockUpdater{updateFn: func(_ context.Context, _ string, resource ResourceItem, _ metaV1.UpdateOptions) (ResourceItem, error) {
            return resource, nil
        }},
        &mockStrategy{kind: "Deployment", applyScalingFn: func(context.Context, ResourceItem, string, *periodPkg.Period) (bool, error) {
            return false, nil
        }},
        &utils.K8sResource{NsList: []string{"default"}, Period: &periodPkg.Period{}},
    )

    success, failed, err := processor.ProcessResources(context.Background())
    require.Error(t, err)
    assert.Len(t, success, 1)
    require.Len(t, failed, 1)
    assert.Equal(t, "bad", failed[0].Name)
}

func TestProcessorDryRunFromContextSkipsUpdate(t *testing.T) {
    processor := newTestProcessor(
        &mockLister{listFn: func(context.Context, string, metaV1.ListOptions) ([]ResourceItem, error) {
            return []ResourceItem{newItem("dry-run", "default")}, nil
        }},
        &mockGetter{getFn: func(_ context.Context, _, name string, _ metaV1.GetOptions) (ResourceItem, error) {
            return newItem(name, "default"), nil
        }},
        &mockUpdater{updateFn: func(context.Context, string, ResourceItem, metaV1.UpdateOptions) (ResourceItem, error) {
            t.Fatal("updater should not be called in dry-run mode")
            return nil, nil
        }},
        &mockStrategy{kind: "Deployment", applyScalingFn: func(context.Context, ResourceItem, string, *periodPkg.Period) (bool, error) {
            return false, nil
        }},
        &utils.K8sResource{NsList: []string{"default"}, Period: &periodPkg.Period{}},
    )

    success, failed, err := processor.ProcessResources(utils.WithDryRun(context.Background(), true))
    require.NoError(t, err)
    assert.Len(t, success, 1)
    assert.Empty(t, failed)
}
```

Add `It("continues to status without scaling when auth secret is missing during deletion")` to `internal/controller/k8s/service/chain_test.go`. Build a scaler with `AuthSecret`, a deletion timestamp, and the scaler finalizer; use a fake client without the secret and the real Fetch → Finalizer → Auth → Period → Scaling → Status chain. Assert execution returns nil without panic, the status handler runs, no resource list/update action occurs, and `FailedResults` contains `Kind == "auth"`.

Add adapter tests for one valid and one malformed unstructured item, HPA missing-max restore, ARS out-of-range bounds, and canceled list/get/strategy/update contexts. Update controller tests to assert unexpected errors are returned rather than converted to successful requeues.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./pkg/k8s/resources/base ./pkg/k8s/resources/scaledobjects ./pkg/k8s/resources/cnpg ./pkg/k8s/resources/github_autoscalingrunnersets ./internal/controller/k8s/service/handlers ./internal/controller/gcp/service/handlers -count=1`

Expected: FAIL because the optional lister, context helpers, `SkipScaling`, and corrected error propagation do not exist.

- [ ] **Step 3: Write minimal implementation**

Add context helpers:

```go
func WithDryRun(ctx context.Context, enabled bool) context.Context
func DryRunFromContext(ctx context.Context) bool
```

Use them in `Processor.ProcessResources`, VM instances, and MIG processing. Remove the newly added `DryRun` fields from `utils.K8sResource` and `utils.Config`; do not change the pre-existing GCP config layout. Add `SkipScaling bool` to the internal reconciliation context. On deletion auth failure, set it and continue to status without period/resource setup. On other auth failures, return `service.NewRecoverableError`.

Add `ResourceListerWithFailures` and `ItemFailure` in `base/lister.go`. Implement `ListWithFailures` in ScaledObject, CNPG, and ARS adapters while retaining their existing `List` methods as compatibility wrappers. Update `Processor` to record conversion failures with identity, process valid items, log per-item failures, and return `errors.Join` after processing. Scaling handlers preserve partial results, call status, then return `service.NewRecoverableError`; controllers return unexpected errors to controller-runtime.

In `scaledobjects/adapter.go`, assign min directly instead of converting nil to zero. Add `RequiresMaxReplicas() bool { return true }` to `hpaItem`. In ARS, use `NewMinMaxReplicasStrategyWithErrorGetter` and return an error instead of clamping out-of-range `int` values.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./pkg/k8s/utils ./pkg/k8s/resources/base ./pkg/k8s/resources/scaledobjects ./pkg/k8s/resources/cnpg ./pkg/k8s/resources/github_autoscalingrunnersets ./pkg/k8s/resources/hpa ./internal/controller/k8s/service/handlers ./internal/controller/gcp/service/handlers -count=1`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add pkg/k8s/utils pkg/gcp/utils pkg/k8s/resources/base pkg/k8s/resources/scaledobjects pkg/k8s/resources/cnpg pkg/k8s/resources/github_autoscalingrunnersets pkg/k8s/resources/hpa internal/controller/k8s internal/controller/gcp
git commit -m "fix: propagate scaling failures and dry-run safely"
```

### Task 4: Flow ownership and orphan cleanup

**Files:**
- Modify: `internal/controller/flow/service/resource_creator.go`
- Modify: `internal/controller/flow/service/interfaces.go`
- Modify: `internal/controller/flow/service/testutil/mocks.go`
- Test: `internal/controller/flow/service/resource_creator_update_test.go`
- Test: `internal/controller/flow/service/flow_processor_simple_test.go`

**Interfaces:**
- Consumes: existing `ResourceCreator` and controller-runtime client.
- Produces: owner-checked, per-kind cleanup behavior and an injectable `DeleteOrphanedChildrenFunc` mock.

- [ ] **Step 1: Write failing regression tests**

Extend `resource_creator_update_test.go` with owned-current-UID, unowned, foreign-UID, and same-name K8s→GCP cases. Create children with `metav1.OwnerReference{UID: flow.UID, Controller: ptr.To(true)}` where ownership is required. Assert unowned and foreign objects survive and stale same-name children of the old kind are deleted. Assert deletion uses `apierrors.IsNotFound` for the deleted object. Add a mock callback test proving `DeleteOrphanedChildren` is called once after successful processing and its sentinel error is propagated.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/controller/flow/service -count=1`

Expected: FAIL because cleanup currently deletes by label alone and shares wanted names across kinds.

- [ ] **Step 3: Write minimal implementation**

Filter candidates with `metav1.IsControlledBy(child, flow)`. Build separate `wantedK8s` and `wantedGcp` maps. Wrap deletes with `client.IgnoreNotFound`. In `createOrUpdateResource`, reject an existing object with a different or missing controller owner and reapply the desired owner reference only after ownership is verified. Add `DeleteOrphanedChildrenFunc` to `MockResourceCreator` and invoke it when non-nil. Update service/interface comments to state the owner-checked, per-kind contract.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/controller/flow/service -count=1`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/controller/flow/service
git commit -m "fix: make flow cleanup ownership-safe"
```

### Task 5: Deterministic webhook validation

**Files:**
- Create: `pkg/period/validation.go`
- Modify: `pkg/period/period.go`
- Modify: `internal/webhook/v1alpha3/validation.go`
- Modify: `internal/webhook/v1alpha3/flow_webhook.go`
- Test: `pkg/period/period_test.go`
- Test: `internal/webhook/v1alpha3/k8s_webhook_test.go`
- Test: `internal/webhook/v1alpha3/gcp_webhook_test.go`
- Test: `internal/webhook/v1alpha3/flow_webhook_test.go`

**Interfaces:**
- Consumes: `common.ScalerPeriod` and existing period parsing helpers.
- Produces: `period.ValidateConfig(*common.ScalerPeriod) error`, used by all three webhooks.

- [ ] **Step 1: Write failing regression tests**

Add a table test with the same recurring `22:00`→`06:00` period on different weekdays and assert the same `period.ErrStartAfterEnd` result. Add invalid-timezone, invalid-time, invalid-grace-period, valid fixed-period, and Flow timing tests. Assert K8s, GCP, and Flow webhooks return the same deterministic error.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./pkg/period ./internal/webhook/v1alpha3 -count=1`

Expected: FAIL because `ValidateConfig` does not exist and current validation depends on the current weekday.

- [ ] **Step 3: Write minimal implementation**

Extract time/timezone/bound parsing from `isPeriodActive` into a clock-independent helper. Implement `ValidateConfig` using `ScalerPeriod.Validate`, timezone loading, start/end parsing and ordering, fixed timestamp parsing, and grace-period duration parsing. Replace `periodPkg.New(&p)` in `internal/webhook/v1alpha3/validation.go` with `periodPkg.ValidateConfig(&p)`. Make Flow timing validation use the same validator and reject unsupported recurring overnight windows consistently.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./pkg/period ./internal/webhook/v1alpha3 -count=1`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add pkg/period internal/webhook/v1alpha3
git commit -m "fix: make period webhook validation deterministic"
```

### Task 6: HPA registry and factory coverage

**Files:**
- Modify: `pkg/resources/vars.go`
- Modify: `pkg/resources/resources.go`
- Create: `pkg/resources/registry.go`
- Test: `pkg/resources/resources_test.go`
- Test: `pkg/k8s/resources/hpa/hpa_test.go`
- Documentation: `docs/content/docs/usage/resources/k8s.md`

**Interfaces:**
- Consumes: Task 3's HPA adapter behavior.
- Produces: canonical resource discovery and legacy alias resolution without changing `NewResource` or `GetAvailableResources` signatures.

- [ ] **Step 1: Write failing regression tests**

Update `TestGetAvailableResources` to include `hpa`. Add `TestNewResourceHorizontalPodAutoscalersAlias` and `TestNewResourceHPAWithValidConfig`; the latter constructs an HPA resource with a fake typed client and namespace, calls `SetState`, and asserts list actions occur without error. Add a registry invariant test that every canonical discovery entry resolves to a factory case.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./pkg/resources -run 'TestGetAvailableResources|TestNewResourceHPA|TestNewResourceHorizontalPodAutoscalersAlias|TestResourceRegistry' -count=1`

Expected: FAIL because `hpa` is absent from discovery and the legacy alias is not constructed.

- [ ] **Step 3: Write minimal implementation**

Add `hpa` to `availableResources`. In `registry.go`, define the alias map with `"horizontalpodautoscalers": string(common.ResourceHPA)` and a `canonicalResourceName` helper. Call it at the start of `NewResource`. Keep `GetAvailableResources` returning `slices.Clone(availableResources)` and change its comment to “returns a defensive copy; mutations do not affect the backing list.” Change usage-guide references from `hpas` to `hpa`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./pkg/resources ./pkg/k8s/resources/hpa -count=1`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add pkg/resources docs/content/docs/usage/resources/k8s.md
git commit -m "fix: align HPA resource discovery and aliases"
```

### Task 7: GCP VM selection and transitional states

**Files:**
- Modify: `pkg/gcp/utils/consts.go`
- Modify: `pkg/gcp/utils/utils.go`
- Modify: `pkg/gcp/resources/vm-instances/vm-instances.go`
- Modify: `pkg/gcp/resources/instance-group-managers/instance-group-managers.go`
- Test: `pkg/gcp/resources/vm-instances/setstate_test.go`
- Test: `pkg/gcp/resources/instance-group-managers/setstate_test.go`
- Test: `pkg/gcp/utils/utils_test.go`

**Interfaces:**
- Consumes: Task 3's context dry-run helper.
- Produces: missing-name failure results and a complete transitional-state predicate without changing public resource interfaces.

- [ ] **Step 1: Write failing regression tests**

Add table tests for a configured name missing from the region, names plus `matchLabels`, start and stop paths, dry-run context, and every transitional status. For each transitional status assert a failed result with a non-empty reason and `fake.Requests(http.MethodPost, ...) == empty`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./pkg/gcp/resources/vm-instances ./pkg/gcp/resources/instance-group-managers ./pkg/gcp/utils -count=1`

Expected: FAIL because missing names currently produce success and only `STOPPING`/`STARTING` are recognized.

- [ ] **Step 3: Write minimal implementation**

Track found names after label/name filtering and append `ScalerStatusFailed` for every configured name not found, with a reason covering region/zone and selector exclusion. Do not emit the successful empty-selection entry when configured names are missing. Expand `IsInstanceTransitioning` to cover provisioning, staging, stopping, starting, suspending, and repairing states. Use `c.Config.DryRun || gcpUtils.DryRunFromContext(ctx)` in VM and MIG paths so existing callers and context options both work.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./pkg/gcp/utils ./pkg/gcp/resources/vm-instances ./pkg/gcp/resources/instance-group-managers -count=1`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add pkg/gcp/utils pkg/gcp/resources/vm-instances pkg/gcp/resources/instance-group-managers
git commit -m "fix: report missing VMs and skip transitional states"
```

### Task 8: Documentation and full verification

**Files:**
- Modify: `api/common/periods_type.go`
- Modify: `api/v1alpha1/gcp_types.go`
- Modify: `api/v1alpha2/gcp_types.go`
- Modify: `docs/content/docs/usage/period.md`
- Modify: `docs/content/docs/usage/resources/k8s.md`
- Modify: `docs/content/docs/usage/resources/gcp.md`
- Modify: `docs/content/docs/usage/resources/flow.md`
- Generated: CRD, Helm, and API documentation files

**Interfaces:**
- Consumes: all preceding tasks.
- Produces: accurate generated and handwritten documentation with no unrelated changes.

- [ ] **Step 1: Correct comments and usage documentation**

Use the storage-version GCP deletion semantics: `restoreOnDelete` applies `defaultPeriodType` and does not restore pre-CR state. Replace the fixed-period grace-period comment with one statement that the value is parsed but currently has no scaling effect. Update grace-period usage docs, reserved K8s field docs, and Flow dry-run guidance to state that Flow does not currently support dry-run and recommend testing child scalers directly.

- [ ] **Step 2: Regenerate artifacts**

Run: `make generate && make manifests && make helm && make doc`

Expected: generated files reflect the source comments and Task 2's reverted served schemas.

- [ ] **Step 3: Run full verification**

Run: `make setup-envtest`
Run: `make test`
Run: `make lint`
Run: `git diff --check`

Expected: all tests and lint pass; envtest starts with the downloaded Kubernetes 1.30 assets.

- [ ] **Step 4: Inspect the final diff**

Run: `git status --short` and `git diff --stat`

Expected: only task-related files and generated artifacts changed; `.serena/` changes remain untouched and uncommitted.

- [ ] **Step 5: Commit documentation**

```bash
git add api/common/periods_type.go api/v1alpha1/gcp_types.go api/v1alpha2/gcp_types.go docs/content/docs config/crd/bases helm/templates
git commit -m "docs: align scaler API and usage documentation"
```

- [ ] **Step 6: Re-run focused review**

Request a fresh code, test, error-handling, type-design, and comment review of the final diff. Address any critical or important findings before considering the work complete.
