---
title: Google Cloud Platform
weight: 2
---

## Overview

The Gcp resource type allows KubeCloudScaler to manage Google Cloud Platform compute resources based on time periods. This enables cost optimization by automatically starting and stopping GCP resources according to your schedule.

## Spec Structure

```yaml
apiVersion: kubecloudscaler.cloud/v1alpha3
kind: Gcp
metadata:
  name: my-gcp-scaler       # Cluster-scoped, no namespace needed
spec:
  dryRun: false              # Optional: preview mode
  periods: [...]             # Required: time-based scaling rules
  resources:                 # Required: what to scale
    types: [...]
    names: [...]
    labelSelector: { ... }
  config:                    # GCP-specific settings
    projectId: ""            # Required: GCP project ID
    region: ""               # Required: GCP region (e.g. "europe-west1")
    authSecret: null         # Optional: secret for GCP credentials
    restoreOnDelete: true
    waitForOperation: false
    defaultPeriodType: "down"
```

## Authentication

KubeCloudScaler supports two authentication methods for accessing GCP resources:

### 1. Application Default Credentials (Default)
- **What it does**: Uses the default GCP authentication available in the environment
- **When to use**: When running in a GCP environment (GKE, GCE) with appropriate service account permissions
- **Configuration**: No additional setup required

**Example**: Deploy KubeCloudScaler in GKE with Workload Identity or a node service account that has compute instance permissions, and it will automatically authenticate.

### 2. Service Account Key (authSecret)
- **What it does**: Uses a service account JSON key file for authentication
- **When to use**: When you need explicit authentication or running outside GCP
- **Configuration**:
  1. Create a GCP service account with appropriate permissions
  2. Download the JSON key file
  3. Create a Kubernetes secret containing the key file
  4. Reference the secret in the `config.authSecret` field

**Example**:
```yaml
# 1. Create a secret with the GCP service account key
apiVersion: v1
kind: Secret
metadata:
  name: gcp-credentials
  namespace: kubecloudscaler-system
type: Opaque
data:
  service-account-key.json: <base64-encoded-json-key-file>
---
# 2. Reference the secret in your GCP scaler resource
apiVersion: kubecloudscaler.cloud/v1alpha3
kind: Gcp
metadata:
  name: gcp-scaler-example
spec:
  periods: [...]
  resources:
    types:
      - vm-instances
  config:
    projectId: my-gcp-project
    region: us-central1
    authSecret: gcp-credentials
```

**Minimum GCP IAM Permissions** (for VM instances):

| Permission | Required | Used for |
|------------|----------|----------|
| `compute.regions.get` | Always | Discover zones in the configured region |
| `compute.instances.list` | Always | List instances to scale |
| `compute.instances.start` | Always | Start stopped instances |
| `compute.instances.stop` | Always | Stop running instances |
| `compute.zoneOperations.get` | When `waitForOperation` is `true` | Check operation status |

**Minimum GCP IAM Permissions** (for Managed Instance Groups, `instance-group-managers`):

| Permission | Required | Used for |
|------------|----------|----------|
| `compute.regions.get` | Always | Discover zones in the configured region |
| `compute.instanceGroupManagers.list` | When using `names` | List zonal and regional MIGs |
| `compute.instances.list` | When using `labelSelector` | Discover MIGs from labeled instances |
| `compute.instanceGroupManagers.get` | Always | List the managed instances of each MIG, and read the update policy of a regional MIG |
| `compute.instanceGroupManagers.update` | Always | `stopInstances` / `startInstances` |
| `compute.zoneOperations.get` | When `waitForOperation` is `true` (zonal MIGs) | Check operation status |
| `compute.regionOperations.get` | When `waitForOperation` is `true` (regional MIGs) | Check operation status |

The predefined role `roles/compute.instanceAdmin.v1` covers VM and MIG permissions above. For least-privilege, create a custom role with only the permissions you need.

## Supported Resource Types

### VM Instances (Default)

KubeCloudScaler can manage GCP Compute Engine VM instances. By default, it targets all VM instances in the specified project and region.

VMs that belong to a Managed Instance Group are never stopped or started by `vm-instances` (the MIG autohealer would recreate them). They are reported as failed in the status, so scale them with `instance-group-managers` instead.

#### Resource Selection

- **types**: Specify resource types to manage (default: `vm-instances`)
- **names**: List specific instance names to target
- **labelSelector**: Filter instances using GCP labels. Only `matchLabels` is supported; `matchExpressions` is rejected by the webhook.

**Example targeting specific instances**:
```yaml
spec:
  resources:
    types:
      - vm-instances
    names:
      - dev-instance-1
      - dev-instance-2
  config:
    projectId: my-project
    region: us-central1
```

**Example using label selectors**:
```yaml
spec:
  resources:
    types:
      - vm-instances
    labelSelector:
      matchLabels:
        environment: development
        team: backend
  config:
    projectId: my-project
    region: us-central1
```

### Managed Instance Groups

KubeCloudScaler starts and stops instances in zonal and regional Managed Instance Groups on a schedule, using `stopInstances` / `startInstances` (`instanceGroupManagers` or `regionInstanceGroupManagers`). Boot disks are preserved, and the autohealer does not recreate the stopped instances.

**Limitations**:
- Exactly one of `names` or `labelSelector` is required. There is no "all MIGs" mode, because that would include GKE node pools.
- `labelSelector` supports `matchLabels` only (not `matchExpressions`)
- `names` cannot be combined with other resource types in the same `Gcp` resource, because each type would read the same names. Use a separate `Gcp` resource per type.
- If a GCP autoscaler is attached to the MIG, it may recreate running capacity after a stop — disable or coordinate the autoscaler for off-hours schedules
- `stopInstances` lowers the MIG `targetSize` and raises `targetStoppedSize` (and `startInstances` does the reverse). A tool that manages `targetSize` declaratively (Terraform, for example) sees a drift during a down period; applying it then creates extra running instances next to the stopped ones
- A regional MIG with the `EVEN` target shape (the default) must have proactive instance redistribution turned off (`updatePolicy.instanceRedistributionType: NONE`): GCP refuses to stop or start specific instances otherwise, and the MIG is reported as failed with "regional MIG needs instanceRedistributionType NONE". Proactive redistribution is the default for regional MIGs
- GCP refuses to stop instances in a MIG whose repairs are turned off (`instanceLifecyclePolicy.defaultActionOnFailure: DO_NOTHING`)
- Regional MIGs need the `RegionInstanceGroupManagers` client in the `ClientSet`; a library caller that does not set it gets zonal MIGs only (regional ones are reported as skipped with `labelSelector`, and as not found with `names`)
- Success means the MIG accepted the request (or, with `waitForOperation: true`, that the operation completed). Each instance's own stop/start is re-checked on the next reconcile.

#### Resource Selection

- **names**: Explicit MIG names, looked up in every zone of `config.region` and in the region itself. A name found in more than one location (a zonal and a regional MIG, or two zones) is reported as ambiguous and none of them is scaled
- **labelSelector**: Discover zonal and regional MIGs by listing instances with matching labels and reading their `created-by` metadata. **Every** instance in each discovered MIG is scaled, not only the labeled ones. Labeled standalone instances are reported as failed. `created-by` is instance metadata, so it is only trusted as a hint: its project segment is ignored (MIGs are always looked up in `config.projectId`), a MIG outside `config.region` or its zones is rejected, and a MIG is only scaled when at least one labeled instance naming it is among its managed instances (the others are reported as skipped).

**Example targeting MIGs by name**:
```yaml
spec:
  resources:
    types:
      - instance-group-managers
    names:
      - my-mig
  config:
    projectId: my-project
    region: europe-west1
```

**Example discovering MIGs via instance labels**:
```yaml
spec:
  resources:
    types:
      - instance-group-managers
    labelSelector:
      matchLabels:
        lifecyclemanager: kubecloudscaler
  config:
    projectId: my-project
    region: europe-west1
```

## Configuration Options

### Required Fields

| Field | Type | Description |
|-------|------|-------------|
| `periods` | `[]ScalerPeriod` | Time periods defining when to scale resources |
| `resources` | `Resources` | Resource types and filters to target |
| `config.projectId` | `string` | The GCP project ID containing the resources |
| `config.region` | `string` | GCP region to target (e.g. `europe-west1`) |

### Optional Fields

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `dryRun` | `bool` | `false` | Preview actions without executing them |
| `config.authSecret` | `string` | none | Name of the Kubernetes secret containing GCP credentials |
| `config.restoreOnDelete` | `bool` | `true` | Apply `defaultPeriodType` to managed resources when the scaler is deleted; does not restore the pre-CR state |
| `config.waitForOperation` | `bool` | `false` | Wait for GCP operations to complete before proceeding |
| `config.defaultPeriodType` | `string` | `down` | Default state for resources outside defined periods (`up` or `down`) |

## Complete Configuration Examples

### Example 1: Scale Down Non-Business Hours

Stop development instances outside business hours to save costs:

```yaml
apiVersion: kubecloudscaler.cloud/v1alpha3
kind: Gcp
metadata:
  name: dev-instances-scaler
spec:
  resources:
    types:
      - vm-instances
    labelSelector:
      matchLabels:
        environment: development
  config:
    projectId: my-dev-project
    region: us-central1
    restoreOnDelete: true
    defaultPeriodType: down
  periods:
    - type: "down"
      name: "outside-business-hours"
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

### Example 2: Weekend Shutdown

Stop test instances during weekends:

```yaml
apiVersion: kubecloudscaler.cloud/v1alpha3
kind: Gcp
metadata:
  name: test-weekend-scaler
spec:
  dryRun: false
  resources:
    types:
      - vm-instances
    names:
      - test-vm-1
      - test-vm-2
      - test-vm-3
  config:
    projectId: my-test-project
    authSecret: gcp-sa-key
    restoreOnDelete: true
    waitForOperation: true
  periods:
    - type: "down"
      name: "friday-evening"
      time:
        recurring:
          days:
            - friday
          startTime: "18:00"
          endTime: "23:59"
          timezone: "Europe/Paris"
          gracePeriod: "30s"
    - type: "down"
      name: "weekend"
      time:
        recurring:
          days:
            - saturday
            - sunday
          startTime: "00:00"
          endTime: "23:59"
          timezone: "Europe/Paris"
    - type: "up"
      name: "monday-start"
      time:
        recurring:
          days:
            - monday
          startTime: "07:00"
          endTime: "07:05"
          timezone: "Europe/Paris"
          once: true
```

### Example 3: Holiday Shutdown

Stop instances during a holiday period:

```yaml
apiVersion: kubecloudscaler.cloud/v1alpha3
kind: Gcp
metadata:
  name: holiday-scaler
spec:
  resources:
    types:
      - vm-instances
    labelSelector:
      matchLabels:
        auto-scale: "true"
  config:
    projectId: my-project
    region: europe-west1
    restoreOnDelete: true
  periods:
    - type: "down"
      name: "christmas"
      time:
        fixed:
          startTime: "2026-12-24 18:00:00"
          endTime: "2027-01-02 08:00:00"
          timezone: "Europe/Paris"
          gracePeriod: "120s"
```

## Status Monitoring

The health of a Gcp scaler is reported through the `Ready` condition in `status.conditions`,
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
      lastTransitionTime: "2026-02-19T08:00:05Z"
      reason: ScalingFailed
      message: "2 succeeded, 1 failed"
  currentPeriod:
    type: down
    name: "outside-business-hours"
    spec:
      days:
        - monday
        - friday
      startTime: "08:00"
      endTime: "18:00"
      timezone: "America/New_York"
    specSHA: abc123def456
    lastTransitionTime: "2026-02-19T08:00:00Z"
    success:
      - kind: vm-instances
        name: dev-instance-1
        comment: Successfully stopped
      - kind: vm-instances
        name: dev-instance-2
        comment: Successfully stopped
    failed:
      - kind: vm-instances
        name: dev-instance-3
        reason: Instance not found
  comments: "time period processed"
```

Outside every period, a run that leaves `failed` entries is retried at every reconcile (every minute) until the restore succeeds.
With `restoreOnDelete`, a deleted scaler whose restore fails keeps its finalizer and retries every minute until 10 minutes after the deletion, then is deleted at the next reconcile. Meanwhile `comments` reads `restore on delete failed, retrying until <deadline>`, the deadline in RFC 3339 UTC, and the controller logs an error listing the objects it left unrestored when it gives up.

```shell
# Check scaler health via the Ready condition
kubectl get gcp my-scaler -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}'
```

## Best Practices

1. **Start with Dry-Run**: Test your configuration with `dryRun: true` before applying changes
2. **Use Label Selectors**: Organize instances with labels for easier management
3. **Grace Periods**: `gracePeriod` is parsed but currently has no scaling effect
4. **Enable RestoreOnDelete**: Keep `config.restoreOnDelete: true` and set `config.defaultPeriodType` to the desired state applied during deletion
5. **Monitor Status**: Regularly check the status field for failed operations
6. **Regional Scope**: Specify `config.region` when possible to improve performance
7. **Use Default Period Type**: Set `config.defaultPeriodType` to define behavior outside configured periods
8. **Workload Identity**: Prefer GKE Workload Identity over service account keys for authentication
