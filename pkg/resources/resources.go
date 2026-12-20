// Package resources provides resource management functionality for the kubecloudscaler project.
package resources

import (
	"context"
	"fmt"

	"github.com/rs/zerolog"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	instancegroupmanagers "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/resources/instance-group-managers"
	vminstances "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/resources/vm-instances"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/resources/clickhouse"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/resources/cnpg"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/resources/cronjobs"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/resources/deployments"
	ars "github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/resources/github_autoscalingrunnersets"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/resources/hpa"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/resources/scaledobjects"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/resources/statefulsets"
)

// NewResource creates a new resource instance based on the resource type name.
// The ctx is propagated for cancellation and timeout; pass the reconciliation context when available.
func NewResource(ctx context.Context, resourceName string, config Config, logger *zerolog.Logger) (Resource, error) {
	ctx = logger.With().Str("resource-type", resourceName).Logger().WithContext(ctx)
	resourceName = canonicalResourceName(resourceName)

	switch resourceName {
	case string(common.ResourceDeployments):
		return newDeploymentsResource(ctx, config)
	case string(common.ResourceStatefulSets):
		return newStatefulSetsResource(ctx, config)
	case string(common.ResourceCronJobs):
		return newCronJobsResource(ctx, config)
	case string(common.ResourceHPA):
		return newHPAResource(ctx, config)
	case string(common.ResourceVMInstances):
		return newVMInstancesResource(ctx, config)
	case string(common.ResourceInstanceGroupManagers):
		return newInstanceGroupManagersResource(ctx, config)
	case string(common.ResourceGithubARS):
		return newGitHubARSResource(ctx, config)
	case string(common.ResourceScaledObjects):
		return newScaledObjectsResource(ctx, config)
	case "cnpg-clusters":
		return newCNPGClustersResource(ctx, config)
	case "altinity-clickhouse-installations":
		return newAltinityClickHouseInstallationsResource(ctx, config)
	case "altinity-clickhouse-keeper-installations":
		return newAltinityClickHouseKeeperInstallationsResource(ctx, config)
	default:
		return nil, fmt.Errorf("%w: %s", ErrResourceNotFound, resourceName)
	}
}

// newDeploymentsResource creates a new deployments resource
func newDeploymentsResource(ctx context.Context, config Config) (Resource, error) {
	if config.K8s == nil {
		return nil, fmt.Errorf("K8s config is required for deployments resource")
	}
	resource, err := deployments.New(ctx, config.K8s)
	if err != nil {
		return nil, fmt.Errorf("error creating deployments resource: %w", err)
	}
	return resource, nil
}

// newStatefulSetsResource creates a new statefulsets resource
func newStatefulSetsResource(ctx context.Context, config Config) (Resource, error) {
	if config.K8s == nil {
		return nil, fmt.Errorf("K8s config is required for statefulsets resource")
	}
	resource, err := statefulsets.New(ctx, config.K8s)
	if err != nil {
		return nil, fmt.Errorf("error creating statefulsets resource: %w", err)
	}
	return resource, nil
}

// newCronJobsResource creates a new cronjobs resource
func newCronJobsResource(ctx context.Context, config Config) (Resource, error) {
	if config.K8s == nil {
		return nil, fmt.Errorf("K8s config is required for cronjobs resource")
	}
	resource, err := cronjobs.New(ctx, config.K8s)
	if err != nil {
		return nil, fmt.Errorf("error creating cronjobs resource: %w", err)
	}
	return resource, nil
}

// newHPAResource creates a new HPA resource
func newHPAResource(ctx context.Context, config Config) (Resource, error) {
	if config.K8s == nil {
		return nil, fmt.Errorf("K8s config is required for hpa resource")
	}
	resource, err := hpa.New(ctx, config.K8s)
	if err != nil {
		return nil, fmt.Errorf("error creating hpa resource: %w", err)
	}
	return resource, nil
}

// newInstanceGroupManagersResource creates a new instance-group-managers resource
func newInstanceGroupManagersResource(ctx context.Context, config Config) (Resource, error) {
	if config.GCP == nil {
		return nil, fmt.Errorf("GCP config is required for instance-group-managers resource")
	}
	resource, err := instancegroupmanagers.New(ctx, config.GCP)
	if err != nil {
		return nil, fmt.Errorf("error creating instance-group-managers resource: %w", err)
	}
	return resource, nil
}

// newVMInstancesResource creates a new vm-instances resource
func newVMInstancesResource(ctx context.Context, config Config) (Resource, error) {
	if config.GCP == nil {
		return nil, fmt.Errorf("GCP config is required for vm-instances resource")
	}
	resource, err := vminstances.New(ctx, config.GCP)
	if err != nil {
		return nil, fmt.Errorf("error creating vm-instances resource: %w", err)
	}
	return resource, nil
}

// newGitHubARSResource creates a new github-ars resource
func newGitHubARSResource(ctx context.Context, config Config) (Resource, error) {
	if config.K8s == nil {
		return nil, fmt.Errorf("K8s config is required for github-ars resource")
	}
	resource, err := ars.New(ctx, config.K8s)
	if err != nil {
		return nil, fmt.Errorf("error creating github-ars resource: %w", err)
	}
	return resource, nil
}

// newScaledObjectsResource creates a new scaledobjects resource
func newScaledObjectsResource(ctx context.Context, config Config) (Resource, error) {
	if config.K8s == nil {
		return nil, fmt.Errorf("K8s config is required for scaledobjects resource")
	}
	resource, err := scaledobjects.New(ctx, config.K8s)
	if err != nil {
		return nil, fmt.Errorf("error creating scaledobjects resource: %w", err)
	}
	return resource, nil
}

// newCNPGClustersResource creates a new cnpg-clusters resource
func newCNPGClustersResource(ctx context.Context, config Config) (Resource, error) {
	if config.K8s == nil {
		return nil, fmt.Errorf("K8s config is required for cnpg-clusters resource")
	}
	resource, err := cnpg.New(ctx, config.K8s)
	if err != nil {
		return nil, fmt.Errorf("error creating cnpg-clusters resource: %w", err)
	}
	return resource, nil
}

// newAltinityClickHouseInstallationsResource creates a new altinity-clickhouse-installations resource
func newAltinityClickHouseInstallationsResource(ctx context.Context, config Config) (Resource, error) {
	if config.K8s == nil {
		return nil, fmt.Errorf("K8s config is required for altinity-clickhouse-installations resource")
	}
	resource, err := clickhouse.NewInstallations(ctx, config.K8s)
	if err != nil {
		return nil, fmt.Errorf("error creating altinity-clickhouse-installations resource: %w", err)
	}
	return resource, nil
}

// newAltinityClickHouseKeeperInstallationsResource creates a new altinity-clickhouse-keeper-installations resource
func newAltinityClickHouseKeeperInstallationsResource(ctx context.Context, config Config) (Resource, error) {
	if config.K8s == nil {
		return nil, fmt.Errorf("K8s config is required for altinity-clickhouse-keeper-installations resource")
	}
	resource, err := clickhouse.NewKeeperInstallations(ctx, config.K8s)
	if err != nil {
		return nil, fmt.Errorf("error creating altinity-clickhouse-keeper-installations resource: %w", err)
	}
	return resource, nil
}
