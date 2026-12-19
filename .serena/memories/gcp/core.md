# GCP resources

Kinds: `vm-instances`, `instance-group-managers`. No arbitrary strings (`instance`, `disk`).

## instance-group-managers

- Use `instanceGroupManagers.stopInstances` / `startInstances`. Never plain `instances.stop` on MIG VMs (autohealer recreates them)
- Exactly one selection mode (`gcpUtils.ValidateMIGSelection` in webhook and `New()`): `resources.names` XOR `resources.labelSelector`. No "all MIGs" mode (GKE node pools)
- `names`: explicit zonal MIG names; cannot mix with other resource types in one CR
- `labelSelector`: `matchLabels` only; `matchExpressions` rejected for all GCP types. Discovers zonal MIGs via instance labels + `created-by` metadata
- Zonal MIGs only; regional MIGs skipped, not mutated
- `vm-instances` skips all MIG-managed VMs (zonal and regional) and reports them failed

Auth: GCP SA secrets. Client: `cloud.google.com/go/compute`.
