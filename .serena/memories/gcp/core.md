# GCP resources

Kinds: `vm-instances`, `instance-group-managers`. No arbitrary strings (`instance`, `disk`).

## instance-group-managers

- Use `stopInstances` / `startInstances` on `instanceGroupManagers` (zonal) or `regionInstanceGroupManagers` (regional). A regional `EVEN` MIG needs `instanceRedistributionType: NONE`, checked before mutating. Never plain `instances.stop` on MIG VMs (autohealer recreates them)
- Exactly one selection mode (`gcpUtils.ValidateMIGSelection` in webhook and `New()`): `resources.names` XOR `resources.labelSelector`. No "all MIGs" mode (GKE node pools)
- `names`: explicit MIG names (every zone of the region, then the region); cannot mix with other resource types in one CR
- `labelSelector`: `matchLabels` only; `matchExpressions` rejected for all GCP types. Discovers zonal and regional MIGs via instance labels + `created-by` metadata
- `vm-instances` skips all MIG-managed VMs (zonal and regional) and reports them failed

Auth: GCP SA secrets. Client: `cloud.google.com/go/compute`.
