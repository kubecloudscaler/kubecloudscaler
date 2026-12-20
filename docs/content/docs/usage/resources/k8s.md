---
title: Kubernetes
weight: 1
---

## Overview

The K8s resource type allows KubeCloudScaler to manage Kubernetes workload resources based on time periods. This enables cost optimization by automatically scaling workloads up or down according to your schedule, particularly useful for development, staging, and test environments.

## Spec Structure

```yaml
apiVersion: kubecloudscaler.cloud/v1alpha3
kind: K8s
metadata:
  name: my-k8s-scaler      # Cluster-scoped, no namespace needed
spec:
  dryRun: false             # Optional: preview mode
  periods: [...]            # Required: time-based scaling rules
  resources:                # Required: what to scale
    types: [...]
    names: [...]
    labelSelector: { ... }
  config:                   # Optional: K8s-specific settings
    namespaces: [...]
    excludeNamespaces: [...]
    forceExcludeSystemNamespaces: true
    restoreOnDelete: true
    disableEvents: false
    deploymentTimeAnnotation: ""
    authSecret: null
```

## Authentication

KubeCloudScaler supports multiple authentication methods for accessing Kubernetes clusters:

### 1. InCluster (Default)
- **What it does**: KubeCloudScaler manages resources in the local cluster where it's deployed
- **When to use**: Default mode for single-cluster deployments
- **Configuration**: No additional setup required

### 2. KUBECONFIG Environment Variable
- **What it does**: Uses a kubeconfig file to connect to remote clusters
- **When to use**: When you have kubeconfig files for remote clusters
- **Configuration**:
  1. Mount a secret containing the kubeconfig as a volume
  2. Set the `KUBECONFIG` environment variable to point to the mounted file

**Example**:
```yaml
# Create a secret with your kubeconfig
apiVersion: v1
kind: Secret
metadata:
  name: remote-cluster-kubeconfig
  namespace: kubecloudscaler-system
type: Opaque
data:
  config: <base64-encoded-kubeconfig-content>
---
# Deploy KubeCloudScaler with the kubeconfig mounted
apiVersion: apps/v1
kind: Deployment
metadata:
  name: kubecloudscaler
  namespace: kubecloudscaler-system
spec:
  template:
    spec:
      containers:
      - name: kubecloudscaler
        env:
        - name: KUBECONFIG
          value: /etc/kubeconfig/config
        volumeMounts:
        - name: kubeconfig-volume
          mountPath: /etc/kubeconfig
          readOnly: true
      volumes:
      - name: kubeconfig-volume
        secret:
          secretName: remote-cluster-kubeconfig
```

### 3. Service Account Token (authSecret)
> [!NOTE]
> This authentication method allows connecting to remote clusters via a service account token stored in a Kubernetes secret.

- **What it does**: Uses a service account token to authenticate with remote clusters
- **When to use**: When you need long-lived authentication to remote clusters
- **Configuration**: Set the `config.authSecret` field to the name of a Kubernetes secret containing the token

> [!IMPORTANT]
> Since `K8s` is a cluster-scoped CRD, the secret must be created in the **operator namespace** (`kubecloudscaler-system` by default, or the value of the `POD_NAMESPACE` environment variable).

## Supported Resource Types

KubeCloudScaler can manage various types of Kubernetes workload resources. By default, it targets all **deployments**.

### Available Resource Types

| Type | Description |
|------|-------------|
| `deployments` | Standard Kubernetes Deployments (default) |
| `statefulsets` | StatefulSets for stateful applications |
| `cronjobs` | Scheduled job resources |
| `hpa` | Horizontal Pod Autoscalers |
| `github-ars` | GitHub AutoScalingRunnerSets |
| `scaledobjects` | KEDA ScaledObjects (use this for KEDA-managed Deployments/StatefulSets) |
| `altinity-clickhouse-installations` | Altinity `ClickHouseInstallation` (`clickhouse.altinity.com/v1`), stopped through `spec.stop`; see [ClickHouse installations](#clickhouse-installations-altinity) |
| `altinity-clickhouse-keeper-installations` | Altinity `ClickHouseKeeperInstallation` (`clickhouse-keeper.altinity.com/v1`), stopped through `spec.stop` |

> [!WARNING]
> Do not target `deployments` or `statefulsets` directly when an autoscaler (HPA or KEDA `ScaledObject`) manages the same workload — the controllers fight over `.spec.replicas` and the workload never stabilizes:
>
> - **Down period with `minReplicas` > 0**: the HPA pulls the workload back to its own `minReplicas`, so replicas oscillate. Scale the `hpa` or `scaledobjects` type instead.
> - **Down period with `minReplicas: 0`**: stable under a standalone HPA (the HPA stops acting while the target is at 0 replicas), but a KEDA `ScaledObject` keeps scaling the workload back up from 0, causing continuous pod churn. KEDA-managed workloads must be scaled through the `scaledobjects` type — down periods with `minReplicas: 0` pause the `ScaledObject` via the `autoscaling.keda.sh/paused` annotations, which KEDA honors without conflict.

### Resource Selection

Resources can be targeted using multiple methods:

#### By Resource Type

```yaml
spec:
  resources:
    types:
      - deployments
      - statefulsets
```

#### By Name

Target specific resources by name:

```yaml
spec:
  resources:
    types:
      - deployments
    names:
      - api-server
      - web-frontend
      - worker-service
```

#### By Label Selector

Use Kubernetes [labelSelector](https://kubernetes.io/docs/reference/kubernetes-api/common-definitions/label-selector/#LabelSelector) for flexible filtering:

```yaml
spec:
  resources:
    types:
      - deployments
    labelSelector:
      matchLabels:
        environment: development
        auto-scale: "true"
      matchExpressions:
        - key: tier
          operator: In
          values:
            - backend
            - frontend
```

## Namespace Selection

Control which namespaces are included or excluded from scaling operations via the `config` section.

### Default Behavior

By default, all namespaces are included except system namespaces (`kube-system`, `kube-public`, `kube-node-lease`) when `forceExcludeSystemNamespaces` is `true` (the default).

### Configuration Options

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `config.namespaces` | `[]string` | all | Specific namespaces to include (when set, only these are targeted) |
| `config.excludeNamespaces` | `[]string` | none | Namespaces to exclude. Ignored if `namespaces` is set |
| `config.forceExcludeSystemNamespaces` | `bool` | `true` | Always exclude system namespaces |

**Example -- Target Specific Namespaces**:
```yaml
spec:
  resources:
    types:
      - deployments
  config:
    namespaces:
      - development
      - staging
```

**Example -- Exclude Specific Namespaces**:
```yaml
spec:
  resources:
    types:
      - deployments
  config:
    excludeNamespaces:
      - production
      - critical-services
    forceExcludeSystemNamespaces: true
```

## Configuration Options

### Required Fields

| Field | Type | Description |
|-------|------|-------------|
| `periods` | `[]ScalerPeriod` | Time periods defining when to scale resources |
| `resources` | `Resources` | Resource types and filters to target |

### Optional Fields

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `dryRun` | `bool` | `false` | Preview actions without executing them |
| `config.namespaces` | `[]string` | all | Specific namespaces to target |
| `config.excludeNamespaces` | `[]string` | none | Namespaces to exclude |
| `config.forceExcludeSystemNamespaces` | `bool` | `true` | Always exclude system namespaces |
| `config.restoreOnDelete` | `bool` | `true` | Restore resources to original state when scaler is deleted |
| `config.disableEvents` | `bool` | `false` | Reserved; currently unused by the controller |
| `config.deploymentTimeAnnotation` | `string` | none | Reserved; currently unused by the controller |
| `config.authSecret` | `string` | none | Name of Kubernetes secret for remote cluster authentication |

## Integration with ArgoCD

When using [Argo CD](https://argo-cd.readthedocs.io/en/stable/user-guide/diffing/) for GitOps workflows, you may encounter out-of-sync issues due to KubeCloudScaler's resource modifications. To resolve this, configure Argo CD to ignore differences in `managedFields`:

```yaml
resource.customizations.ignoreDifferences.all: |
  managedFieldsManagers:
    - kubecloudscaler
```

## ClickHouse installations (Altinity)

The `altinity-clickhouse-installations` and `altinity-clickhouse-keeper-installations` types stop and start the custom resources of the [Altinity clickhouse-operator](https://github.com/Altinity/clickhouse-operator) (0.25.0 and later) through their native `spec.stop` field. A stopped installation has every StatefulSet at 0 replicas and keeps its PVCs; a started one gets its pods back on the same PVCs.

Do not select the operator's StatefulSets with the `statefulsets` type: the operator puts the replicas back on its next reconcile of the CR.

### Values written

The decision reads the original `spec.stop`: the `kubecloudscaler.cloud/original-value` annotation when present, else the live value.

| Period | Original `spec.stop` | What the scaler does |
|--------|----------------------|----------------------|
| `down` | not stopped | records the original, sets `spec.stop: "1"` |
| `up` | stopped | records the original, sets `spec.stop: "0"` |
| `down` / `up` / outside every period | already in the period's target state, or no target | if the scaler changed the CR: writes the original value back exactly (removes `spec.stop` when there was none) and removes every `kubecloudscaler.cloud/*` annotation; otherwise nothing |

The original value is stored as compact JSON in the `kubecloudscaler.cloud/original-value` annotation (`null`, `"no"`, `true`, `1`, ...). Each write is one JSON merge patch carrying only `spec.stop`, the changed scaler annotations and `metadata.resourceVersion`. While a CR is held in a stretch of windows of the same target, the scaler does not write again, so the period annotations keep the values of the first window.

### Example: servers and Keeper

Use one scaler CR per type, each with `namespaces` and `names`, so neither selects another team's CRs. Keeper's down window starts 5 minutes after the servers' and ends 5 minutes before theirs:

```yaml
apiVersion: kubecloudscaler.cloud/v1alpha3
kind: K8s
metadata:
  name: clickhouse-servers
spec:
  resources:
    types:
      - altinity-clickhouse-installations
    names:
      - analytics
  config:
    namespaces:
      - clickhouse
  periods:
    - type: "down"
      name: "night"
      time:
        recurring:
          days:
            - all
          startTime: "07:00"
          endTime: "20:00"
          timezone: "UTC"
          reverse: true
---
apiVersion: kubecloudscaler.cloud/v1alpha3
kind: K8s
metadata:
  name: clickhouse-keeper
spec:
  resources:
    types:
      - altinity-clickhouse-keeper-installations
    names:
      - analytics-keeper
  config:
    namespaces:
      - clickhouse
  periods:
    - type: "down"
      name: "night"
      time:
        recurring:
          days:
            - all
          startTime: "06:55"
          endTime: "20:05"
          timezone: "UTC"
          reverse: true
```

### Caveats

- **Success means the patch was accepted**, not that the pods reached 0. With `spec.suspend: true` the operator ignores `spec.stop`.
- **Keeper stops after the servers and starts before them**: a stopped Keeper makes replicated tables read-only. Keep at least 5 minutes between Keeper's windows and the servers': the scaler requeues every minute and two scaler CRs requeue independently.
- **Stopping deletes the CR-level Service**: clients get a DNS failure, not a refused connection.
- **A `stop` inherited from a ClickHouseInstallationTemplate is not read.** The scaler reads and writes only the CR's own `spec.stop`.
- **CR annotations reach the pods.** The operator copies every CR annotation onto the pod template, Services, PVCs, PDB and Secrets. To keep the scaler keys off them, add the five keys to the operator configuration's `annotation.exclude` (exact keys):

  ```yaml
  annotation:
    exclude:
      - kubecloudscaler.cloud/original-value
      - kubecloudscaler.cloud/period-type
      - kubecloudscaler.cloud/period-start-time
      - kubecloudscaler.cloud/period-end-time
      - kubecloudscaler.cloud/period-timezone
  ```

- **GitOps with self-heal**: a tool rendering `spec.stop` or the CR annotations must ignore `/spec/stop` and the `kubecloudscaler.cloud/*` annotations. If the `kubecloudscaler.cloud/original-value` annotation is lost while the scaler holds a CR stopped, the CR stays stopped with no error; the sign is a CR with `spec.stop` set and no scaler annotation outside every period.
- **Two scaler CRs selecting the same CR flip it on every reconcile**, each flip a full cluster stop or start.
- **Changed between read and write**: a conflict on another field (labels, status) is retried up to 3 attempts; a conflict on `spec.stop` or a scaler annotation is reported as a failure.

### Rollback

- **Deleting the scaler CR** (`restoreOnDelete`, default `true`) restores every object it changed. While the restore fails, the scaler CR keeps its finalizer and retries every minute until 10 minutes after the deletion, with the failures in `status.currentPeriod.failed`; at the next reconcile past that deadline it is deleted anyway, and the controller logs an error listing the objects left unrestored: after deleting it, run the leftover listing below, which must return nothing.
- **Rolling the scaler back to a release without these types during a window** leaves the objects as they are, as below.
- **Removing a type, narrowing the selection (`namespaces`, `names`, `labelSelector`, the `kubecloudscaler.cloud/ignore` label), or uninstalling the scaler, during a window** leaves the objects as they are. Remove a type outside every period. If one was missed:

1. List the leftovers:

   ```bash
   kubectl --context <ctx> get chi,chk -A -o json | jq -r '.items[] | select(.metadata.annotations["kubecloudscaler.cloud/original-value"]) | "\(.kind) \(.metadata.namespace)/\(.metadata.name) \(.metadata.annotations["kubecloudscaler.cloud/original-value"])"'
   ```

2. Generate one restore patch per object (kind, namespace, name, patch, tab-separated):

   ```bash
   kubectl --context <ctx> get chi,chk -A -o json | jq -r '.items[] | select(.metadata.annotations["kubecloudscaler.cloud/original-value"]) | [(.kind|ascii_downcase), .metadata.namespace, .metadata.name, ({spec:{stop:(.metadata.annotations["kubecloudscaler.cloud/original-value"]|fromjson)}, metadata:{annotations:(.metadata.annotations|with_entries(select(.key|startswith("kubecloudscaler.cloud/")))|map_values(null))}}|tojson)] | @tsv'
   ```

   Then apply each line with `kubectl --context <ctx> -n <ns> patch <kind> <name> --type merge -p '<json>'`. For an original of `null` (no `spec.stop`), `"no"` and `true`:

   ```bash
   kubectl --context <ctx> -n clickhouse patch clickhouseinstallation analytics --type merge -p '{"spec":{"stop":null},"metadata":{"annotations":{"kubecloudscaler.cloud/original-value":null,"kubecloudscaler.cloud/period-type":null,"kubecloudscaler.cloud/period-start-time":null,"kubecloudscaler.cloud/period-end-time":null,"kubecloudscaler.cloud/period-timezone":null}}}'
   kubectl --context <ctx> -n clickhouse patch clickhouseinstallation reporting --type merge -p '{"spec":{"stop":"no"},"metadata":{"annotations":{"kubecloudscaler.cloud/original-value":null,"kubecloudscaler.cloud/period-type":null,"kubecloudscaler.cloud/period-start-time":null,"kubecloudscaler.cloud/period-end-time":null,"kubecloudscaler.cloud/period-timezone":null}}}'
   kubectl --context <ctx> -n clickhouse patch clickhousekeeperinstallation analytics-keeper --type merge -p '{"spec":{"stop":true},"metadata":{"annotations":{"kubecloudscaler.cloud/original-value":null,"kubecloudscaler.cloud/period-type":null,"kubecloudscaler.cloud/period-start-time":null,"kubecloudscaler.cloud/period-end-time":null,"kubecloudscaler.cloud/period-timezone":null}}}'
   ```

3. Re-run the listing: it returns nothing.

## Complete Configuration Examples

### Example 1: Scale Down Development Environment After Hours

Scale down all development deployments outside business hours:

```yaml
apiVersion: kubecloudscaler.cloud/v1alpha3
kind: K8s
metadata:
  name: dev-environment-scaler
spec:
  resources:
    types:
      - deployments
      - statefulsets
  config:
    restoreOnDelete: true
    namespaces:
      - development
  periods:
    - type: "down"
      name: "outside-business-hours"
      minReplicas: 0
      time:
        recurring:
          days:
            - monday
            - tuesday
            - wednesday
            - thursday
            - friday
          startTime: "08:00"
          endTime: "18:00"
          timezone: "America/New_York"
          reverse: true
          gracePeriod: "60s"
```

### Example 2: Weekend Shutdown for Test Services

Completely shut down test services during weekends:

```yaml
apiVersion: kubecloudscaler.cloud/v1alpha3
kind: K8s
metadata:
  name: test-weekend-shutdown
spec:
  dryRun: false
  resources:
    types:
      - deployments
    labelSelector:
      matchLabels:
        auto-scale: "enabled"
  config:
    restoreOnDelete: true
    namespaces:
      - test
      - qa
    excludeNamespaces:
      - test-production
  periods:
    - type: "down"
      name: "friday-evening"
      minReplicas: 0
      time:
        recurring:
          days:
            - friday
          startTime: "18:00"
          endTime: "23:59"
          timezone: "UTC"
          gracePeriod: "120s"
    - type: "down"
      name: "weekend"
      minReplicas: 0
      time:
        recurring:
          days:
            - saturday
            - sunday
          startTime: "00:00"
          endTime: "23:59"
          timezone: "UTC"
    - type: "up"
      name: "monday-start"
      time:
        recurring:
          days:
            - monday
          startTime: "07:00"
          endTime: "07:05"
          timezone: "UTC"
          once: true
```

### Example 3: Holiday Shutdown

Scale down for a specific holiday period:

```yaml
apiVersion: kubecloudscaler.cloud/v1alpha3
kind: K8s
metadata:
  name: christmas-holiday-scaler
spec:
  resources:
    types:
      - deployments
      - statefulsets
      - cronjobs
  config:
    restoreOnDelete: true
    namespaces:
      - development
      - staging
  periods:
    - type: "down"
      name: "christmas"
      minReplicas: 0
      time:
        fixed:
          startTime: "2026-12-24 18:00:00"
          endTime: "2027-01-02 08:00:00"
          timezone: "America/Los_Angeles"
          gracePeriod: "300s"
```

### Example 4: Multi-Period Complex Schedule

Combine multiple periods for complex scheduling:

```yaml
apiVersion: kubecloudscaler.cloud/v1alpha3
kind: K8s
metadata:
  name: complex-schedule-scaler
spec:
  resources:
    types:
      - deployments
    names:
      - api-service
      - worker-queue
      - batch-processor
  config:
    restoreOnDelete: true
    disableEvents: false
  periods:
    - type: "down"
      name: "night"
      minReplicas: 1
      time:
        recurring:
          days:
            - monday
            - tuesday
            - wednesday
            - thursday
            - friday
          startTime: "22:00"
          endTime: "06:00"
          timezone: "Europe/London"
          gracePeriod: "60s"
    - type: "down"
      name: "lunch"
      minReplicas: 2
      time:
        recurring:
          days:
            - monday
            - tuesday
            - wednesday
            - thursday
            - friday
          startTime: "12:30"
          endTime: "13:30"
          timezone: "Europe/London"
          gracePeriod: "30s"
    - type: "down"
      name: "weekend"
      minReplicas: 0
      time:
        recurring:
          days:
            - saturday
            - sunday
          startTime: "00:00"
          endTime: "23:59"
          timezone: "Europe/London"
```

## Status Monitoring

The health of a K8s scaler is reported through the `Ready` condition in `status.conditions`,
with one of four reasons:

- `Ready=True`, reason `PeriodApplied`: an "up" or "down" period applied with no failures.
- `Ready=True`, reason `NoAction`: no period is currently active, with no failures.
- `Ready=False`, reason `ScalingFailed`: at least one object failed to scale.
- `Ready=False`, reason `PeriodInvalid`: the period spec could not be evaluated; this wins
  over the failure count. The message is the evaluation error. The reason clears on the next
  reconcile once the spec is fixed, even while no period is active.

Check `status.conditions[?(@.type=="Ready")]` rather than `status.comments`, which is a
legacy, best-effort summary kept for backward compatibility:

```yaml
status:
  observedGeneration: 3
  conditions:
    - type: Ready
      status: "False"
      observedGeneration: 3
      lastTransitionTime: "2026-02-19T19:00:05Z"
      reason: ScalingFailed
      message: "2 succeeded, 1 failed"
  currentPeriod:
    type: down
    name: "night"
    spec:
      days:
        - monday
        - tuesday
        - wednesday
        - thursday
        - friday
      startTime: "19:00"
      endTime: "07:00"
      timezone: "Europe/Paris"
    specSHA: abc123def456
    lastTransitionTime: "2026-02-19T19:00:00Z"
    success:
      - kind: deployments
        name: api-server
        namespace: apps
        comment: Scaled to 0 replicas
      - kind: deployments
        name: web-frontend
        namespace: apps
        comment: Scaled to 0 replicas
    failed:
      - kind: deployments
        name: worker-service
        namespace: apps
        reason: "Deployment not found in namespace"
  comments: "time period processed"
```

Outside every period, a run that leaves `failed` entries is retried at every reconcile (every minute) until the restore succeeds.
With `restoreOnDelete`, a deleted scaler whose restore fails keeps its finalizer and retries every minute until 10 minutes after the deletion, then is deleted at the next reconcile. Meanwhile `comments` reads `restore on delete failed, retrying until <deadline>`, the deadline in RFC 3339 UTC, and the controller logs an error listing the objects it left unrestored when it gives up.

```shell
# Check scaler health via the Ready condition
kubectl get k8s my-scaler -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}'
```

## Best Practices

1. **Start with Dry-Run**: Test your configuration with `dryRun: true` before applying changes to production
2. **Use Label Selectors**: Organize resources with labels like `auto-scale: enabled` for easier management
3. **Set Minimum Replicas**: Use `minReplicas: 1` instead of `0` for critical services to maintain availability
4. **Grace Periods**: `gracePeriod` is parsed but currently has no scaling effect
5. **Enable RestoreOnDelete**: Keep `config.restoreOnDelete: true` (default) to avoid leaving resources in unexpected states
6. **Namespace Isolation**: Use specific namespaces to avoid accidentally scaling production resources
7. **Monitor Status**: Regularly check the status field for failed operations and adjust configuration
8. **Test Period Logic**: Verify your time periods work as expected, especially when using `reverse` mode
9. **Consider Time Zones**: Always specify the correct timezone for your schedule
10. **Resource Exclusions**: Use `config.excludeNamespaces` or label selectors to protect critical resources
11. **KEDA-Managed Workloads**: Scale KEDA `ScaledObjects` through the `scaledobjects` type — targeting the underlying Deployment directly causes replica thrashing

## Replica restoration compatibility

New scaling operations record original replica bounds in a versioned annotation payload that
preserves the difference between an absent bound and an explicit zero. Legacy annotations are
still readable. Legacy `kubecloudscaler.cloud/max-original-value: "0"` is ambiguous: older
versions wrote it for both an absent maximum and an explicit zero, so an originally absent
maximum cannot be reconstructed safely from that annotation.

If a legacy resource needs the maximum to be restored as absent rather than zero, migrate it
manually to the versioned payload before relying on restoration. Do not silently reinterpret
the legacy zero as `nil`; HPA restoration requires a restorable maximum and returns an error
when that maximum is absent.

## Troubleshooting

### Resources Not Scaling

- Verify the scaler has appropriate RBAC permissions
- Check that resource names and namespaces are correct
- Ensure label selectors match your resources
- Review the status field for error messages

### Incorrect Timing

- Verify the timezone is set correctly
- Check that period times don't overlap unexpectedly
- Ensure `reverse` mode is used correctly

### Workload Oscillates (Scale Down/Up Loop)

- Check if an HPA targets the same workload — it pulls replicas back to its own `minReplicas` when the down period uses a non-zero value
- Check if a KEDA `ScaledObject` manages the workload — scale the `scaledobjects` type instead, so down periods pause the ScaledObject rather than fight it

### ArgoCD Conflicts

- Configure Argo CD to ignore `managedFields` as shown above
- Consider using Argo CD's `ignoreDifferences` for replica counts
