# Spec: stop Altinity ClickHouse and ClickHouse Keeper installations

Issue: https://github.com/kubecloudscaler/kubecloudscaler/issues/327

## Problem

The resource types supported today (deployments, statefulsets, cronjobs, github-ars, hpa, scaledobjects, cnpg-clusters) cannot stop a ClickHouse cluster managed by the [Altinity clickhouse-operator](https://github.com/Altinity/clickhouse-operator).

Scaling the operator's StatefulSets through the `statefulsets` type does not hold. The operator does not watch them, but it puts the replicas back on its next reconcile of the CR (any CR change, or an operator restart).

Both Altinity CRDs carry a native `spec.stop`:
- Stopped: the operator sets every StatefulSet to 0 replicas and keeps the PVCs.
- Not stopped: it sets 1 replica and re-attaches the retained PVCs.

## Scope

Two new K8s resource types, both built on one strategy:

| Type (`resources.types`) | Kind | Group / version | Resource |
|---|---|---|---|
| `altinity-clickhouse-installations` | `ClickHouseInstallation` | `clickhouse.altinity.com/v1` | `clickhouseinstallations` |
| `altinity-clickhouse-keeper-installations` | `ClickHouseKeeperInstallation` | `clickhouse-keeper.altinity.com/v1` | `clickhousekeeperinstallations` |

Supported operator versions: 0.25.0 and later.
- The scaler only ever writes `"1"`, `"0"`, or a value that was already on the object.
- From 0.25.0 to 0.27.0 the CRD types `stop` as a string enum. The enum includes `"0"` and `"1"`.
- From 0.27.1 `stop` is untyped.

Out of scope:
- Ordering Keeper against the servers. Users set the order through their own periods, and the docs give the safe order.
- `spec.suspend`.
- A `stop` value inherited from a ClickHouseInstallationTemplate. The scaler reads and writes only the CR's own `spec.stop`.
- Any other operator.

## Upstream behaviour the design relies on

References are to operator `release-0.27.4` unless noted.

1. **Decoding.** `spec.stop` is decoded as `types.StringBool`. On both kinds, `IsStopped()` is `GetStop().Value()` (`type_chi.go:446`, `type_chk.go:434`). The value reads as true for:
   - a string in `1`, `true`, `yes`, `on`, `enable`, `enabled`, in any case;
   - the JSON bool `true`;
   - a non-zero integer.

   Unset or null reads as false. Any other value reads as false on 0.28.0, and fails to decode on 0.27.x.
2. **CR overrides template.** A CR `stop` with any value overrides a template's (`type_spec.go`, `MergeTypeOverrideByNonEmptyValues`; `HasValue()` is `s != nil`). Removing a CR value can therefore change the effective state when a template sets `stop`. That is why restore puts the exact original back.
3. **CR annotations reach the pods.** Every CR annotation is copied onto the generated StatefulSet pod template, Services, PVCs, PDB and Secrets (`annotator.go`, `appendCRProvidedAnnotations`).
   - The default operator config filters nothing, and `annotation.exclude` matches exact keys only (`util.CopyMapExclude`).
   - Verified on a live 0.27.x install: the CHI's annotations are all on the StatefulSet pod template.
   - A spec change makes the operator re-render the StatefulSet. If the scaler's annotations changed at the same time, running pods get a rolling restart.
4. **Stopping deletes the CR-level Service.** Clients then get a DNS failure, not a refused connection.

## Bookkeeping

- `orig` is the scaler's annotation `kubecloudscaler.cloud/original-value` (existing key constants).
  - It holds the **compact JSON of the CR's original `spec.stop`**, for example `null`, `"no"`, `true` or `1`.
  - Absent and `null` are both recorded as `null`: a merge patch cannot tell them apart.
  - It is written only when absent, so the first action of a stretch of windows keeps the original.
- The period annotations are the ones `AddAnnotations` writes today.
- `stopped(v)` applies upstream item 1 to a JSON value `v`.

## Strategy

The period gives a **target**:
- `down`: stopped;
- `up`: running;
- out of period: none.

Let `o` be `orig` when present, else the live `spec.stop`.

| Case | Action |
|---|---|
| No target, or `stopped(o)` equals the target | **Restore.** If `orig` is present: write `o` back as `spec.stop` (`null` removes the key), and remove every `kubecloudscaler.cloud/*` annotation. If `orig` is absent: nothing. |
| `stopped(o)` differs from the target, `orig` present, and the live `spec.stop` already holds the value Act would write | **Hold.** Nothing: the period annotations are not refreshed for a later window of the same target. |
| `stopped(o)` differs from the target, otherwise | **Act.** Record `orig` if absent, write the period annotations, and set `spec.stop` to `"1"` (down) or `"0"` (up). |

The scaler's annotations sit on a CR only while the scaler holds it away from its original state, and the scaler writes only when it changes `spec.stop` (Hold covers a new day or the next window of a continuous stretch). So, given upstream item 3, two common sequences cause no rolling restart:
- a down window on a running cluster, then restore;
- a down window followed by an up window.

## Input shapes of `spec.stop`

| # | Live `spec.stop` (read through unstructured) | Legal? | `stopped` | Recorded `orig` | Restored to |
|---|---|---|---|---|---|
| S1 | absent (`spec` without `stop`; both CRDs require `spec`) | yes | false | `null` | absent |
| S2 | `null` | yes | false | `null` | absent |
| S3 | string in {`1`,`true`,`yes`,`on`,`enable`,`enabled`}, any case | yes | true | the string | the same string |
| S4 | string in {`0`,`false`,`no`,`off`,`disable`,`disabled`}, any case | yes | false | the string | the same string |
| S5 | any other string, including `""` | yes | false | the string | the same string |
| S6 | JSON bool `true` / `false` | yes (0.27.1+) | true / false | `true` / `false` | the same bool |
| S7 | JSON integer, non-zero / zero (negatives included) | yes (0.27.1+) | true / false | the integer | the same integer |
| S8 | JSON float (`1.5`), object or array | stored by the API server; 0.28.0 reads it as not stopped | false | its compact JSON | the same value |

| `orig` annotation | Legal? | Derived | Reported |
|---|---|---|---|
| absent | yes | `o` = live value | — |
| valid JSON | yes | `o` = decoded value | — |
| not valid JSON (`abc`) | no | nothing; no write | failure for that object, with the parse error; other objects still processed |

## Acceptance criteria

Unit criteria exercise the strategy and the updater on unstructured objects. **[envtest]** criteria run against an API server loaded with the real 0.27.4 CHI and CHK CRDs, plus the 0.27.0 CHI CRD for AC16.

**Down (target stopped)**
- AC1. S1, down → patch sets `spec.stop: "1"`, `orig: "null"` and the period annotations; reported success.
- AC2. S4 (`stop: "off"`), down → `spec.stop: "1"`, `orig: "\"off\""`.
- AC3. Later reconcile while held (`orig` present, `spec.stop: "1"`), down, with the same period or one whose start and end differ (next day, next window of a weekend) → no API call, not reported.
- AC4. S3 (`stop: "Yes"`), no `orig`, down → no API call (already stopped).

**Up (target running)**
- AC5. S1, up → no API call.
- AC6. S6 (`stop: true`), up → `spec.stop: "0"`, `orig: "true"`.
- AC7. `orig: "null"`, `spec.stop: "1"` (stopped by an earlier down window), up → restore: `spec.stop` removed, every scaler annotation removed.

**Out of period**
- AC8. `orig: "null"`, `spec.stop: "1"` → `spec.stop` removed and every scaler annotation removed, in one patch.
- AC9. `orig: "\"no\""`, `spec.stop: "1"` → `spec.stop: "no"`.
- AC10. `orig: "true"`, `spec.stop: "0"` → `spec.stop: true` (JSON bool).
- AC11. No `orig` → no API call, not reported.
- AC12. `orig: "abc"` → failure reported with the parse error, no API call.

**Shapes**
- AC13. Each row S1 to S8, acted on with the period that changes it (down when `stopped` is false, up when true), then out of period → `orig` and the restored value match the table. The S3 and S4 rows include mixed case (`"Yes"`, `"OFF"`); S7 includes `-1`; S8 covers `1.5`, `{}` and `[]`.

**Write path**
- AC14. A write is one JSON merge patch (`types.MergePatchType`, field manager `utils.FieldManager`). It carries `metadata.resourceVersion` from the read, plus only the changed scaler annotations and `spec.stop`. Removed annotations and a removed `spec.stop` are sent as `null`. No other field appears.
- AC15. [envtest] S1 object (`spec` without `stop`), down then out of period → ends with no `spec.stop` key, no scaler annotation, and every other field equal to before.
- AC16. [envtest] Writing `"1"`, then restoring `"no"`, `true`, `1` and `1.5`, is accepted by both 0.27.4 CRDs. Against the 0.27.0 CHI CRD (string enum), `"1"`, `"0"` and a restored `"no"` are accepted.
- AC17. [envtest] Object changed between read and patch:
  - in a field other than `spec.stop` and the scaler annotations (labels, status) → the 409 is retried with a fresh read, at most 3 attempts (`retry.OnError` with `conflictBackoff`), and the patch lands;
  - in `spec.stop` or a scaler annotation → no retry, reported as failure.

**Wiring**
- AC18. Both types are listed by `GetAvailableResources()`. `resources.NewResource` returns a working resource for each, against `clickhouse.altinity.com/v1/clickhouseinstallations` and `clickhouse-keeper.altinity.com/v1/clickhousekeeperinstallations`.
- AC19. Both types combine with `deployments` or `scaledobjects` in one CR: neither is in `AppsResources` or `HpaResources`.
- AC20. On a cluster without the Altinity CRDs, listing the type fails. It is reported as one failure (`Name: "N/A"`), and the scaler's other types are still processed (existing loop, `scaling_handler.go:70-95`).
- AC21. The generated ClusterRole (`config/rbac/role.yaml`, `helm/templates/manager-rbac.yaml`) grants `get;list;patch` on both resources, nothing more.
- AC22. Deleting the scaler CR (`restoreOnDelete`, default true) restores every object it changed, through the shared finalizer path: S1 down, then delete → object as in AC8. While the restore fails, the scaler CR keeps its finalizer and retries every minute until 10 minutes after the deletion, with the failures in status; at the next reconcile past that deadline it is deleted anyway, with an error log listing the objects left unrestored.

**Docs** (`docs/content/docs/usage/resources/k8s.md`)
- AC23. The page lists both types and the values written. It also states:
  - success means the patch was accepted, not that pods reached 0 (`spec.suspend: true` ignores it);
  - Keeper's down period starts after the servers' and ends before theirs, because a stopped Keeper makes replicated tables read-only;
  - stopping deletes the CR-level Service;
  - a template-inherited `stop` is not read;
  - do not select the operator's StatefulSets with the `statefulsets` type;
  - CR annotations reach the pods, Services, PVCs, PDB and Secrets unless the five scaler keys (listed exactly) are in the operator's `annotation.exclude`;
  - a GitOps tool rendering `spec.stop` or the CR annotations with self-heal must ignore `/spec/stop` and the `kubecloudscaler.cloud/*` annotations; if `orig` is lost while the scaler holds a CR stopped, the CR stays stopped with no error, and the sign is a CR with `spec.stop` set and no scaler annotation outside every period;
  - Keeper's windows keep at least 5 minutes from the servers' (the scaler requeues every minute, and two scaler CRs requeue independently);
  - two scaler CRs selecting the same CR flip it on every reconcile, each flip a full cluster stop or start;
  - the rollback procedure below.

## Rollback

- **Deleting the scaler CR** restores the objects (AC22), retrying a failed restore until 10 minutes after the deletion; run the leftover listing below afterwards.
- **Rolling the scaler back to a release without these types during a window** leaves the objects as they are, as below.
- The `original-value` format (compact JSON) is persisted on live objects: a later format change must still read it.
- **Removing a type, narrowing the selection (`namespaces`, `names`, `labelSelector`, the `kubecloudscaler.cloud/ignore` label), or uninstalling the scaler, during a window** leaves the objects as they are. Remove a type outside every period. If one was missed:
  1. List the leftovers: `kubectl --context <ctx> get chi,chk -A -o json | jq -r '.items[] | select(.metadata.annotations["kubecloudscaler.cloud/original-value"]) | "\(.kind) \(.metadata.namespace)/\(.metadata.name) \(.metadata.annotations["kubecloudscaler.cloud/original-value"])"'`
  2. Generate one restore patch per object, then apply each line with `kubectl --context <ctx> -n <ns> patch <kind> <name> --type merge -p '<json>'`:
     `kubectl --context <ctx> get chi,chk -A -o json | jq -r '.items[] | select(.metadata.annotations["kubecloudscaler.cloud/original-value"]) | [(.kind|ascii_downcase), .metadata.namespace, .metadata.name, ({spec:{stop:(.metadata.annotations["kubecloudscaler.cloud/original-value"]|fromjson)}, metadata:{annotations:(.metadata.annotations|with_entries(select(.key|startswith("kubecloudscaler.cloud/")))|map_values(null))}}|tojson)] | @tsv'`
  3. Re-run the listing: it returns nothing.

## Design

- **Package.** `pkg/k8s/resources/clickhouse`, parameterised by GVR and kind, with one constructor per type. The item wraps the live `*unstructured.Unstructured`.
- **Strategy.** A new `base.AltinityStopStrategy` implements the Strategy table. It reaches `spec.stop` through an interface implemented by the ClickHouse item: read the raw value, set a value, remove it. An item without that interface is a type-assertion error.
- **Bookkeeping.** The strategy writes the raw `orig` itself next to `AddAnnotations`, and restores with `RemoveAnnotations`: the exported `AnnotationManager` interface is unchanged, so external implementers keep compiling.
- **Writes.** The processor's `ResourceUpdater.Update` contract is kept. The ClickHouse updater builds the AC14 merge patch from the difference between the object as read and as changed by the strategy. It sends nothing when there is no difference, per the repo rule to prefer Patch over Update. On a 409 it re-reads the object and resends the same changes with the fresh `resourceVersion`, only when the fresh `spec.stop` and scaler annotations equal the ones read (AC17).
