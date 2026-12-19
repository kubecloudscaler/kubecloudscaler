# API

Kinds: `K8s`, `Gcp`, `Flow`. All cluster-scoped. Status subresource.

`K8s` and `Gcp`: versions v1alpha1, v1alpha2, **v1alpha3 storage** (`+kubebuilder:storageversion`). Shared types in `api/common/`.

`Flow` exists only in v1alpha3. CRD `flows.kubecloudscaler.cloud` serves and stores v1alpha3 only. No Flow conversion files. v1alpha3 Flow type has no `storageversion` marker; the CRD still sets `storage: true` on v1alpha3.

Hub: `api/v1alpha3/k8s_conversion.go` and `gcp_conversion.go` only mark `Hub()`. ConvertTo/ConvertFrom live in `api/v1alpha1/{k8s,gcp}_conversion.go` and `api/v1alpha2/{k8s,gcp}_conversion.go`. Must be lossless; test both directions.

New K8s/Gcp field: add to v1alpha3 (+ common if shared) → kubebuilder markers → conversions in v1alpha1 and v1alpha2 → `make generate && make manifests` → webhook if needed → tests. New Flow field: v1alpha3 only.

Use `common.ResourceKind` constants only:

- K8s: Deployments, StatefulSets, CronJobs, HPA, GithubARS, ScaledObjects, CNPGClusters, AltinityClickHouseInstallations, AltinityClickHouseKeeperInstallations
- GCP: `vm-instances`, `instance-group-managers`

CEL markers where possible; webhook validation in `internal/webhook/v1alpha3/`.
