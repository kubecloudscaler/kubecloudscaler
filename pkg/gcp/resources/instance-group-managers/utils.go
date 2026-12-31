package instancegroupmanagers

import (
	"context"
	"fmt"

	"github.com/rs/zerolog"

	gcpUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
)

// New creates a new InstanceGroupManagers resource handler.
// Exactly one of names or labelSelector (with matchLabels) must be set; see gcpUtils.ValidateMIGSelection.
func New(ctx context.Context, config *gcpUtils.Config) (*InstanceGroupManagers, error) {
	if config == nil {
		return nil, fmt.Errorf("config cannot be nil")
	}

	if config.Client == nil {
		return nil, fmt.Errorf("GCP client cannot be nil")
	}

	if config.Client.InstanceGroupManagers == nil {
		return nil, fmt.Errorf("GCP InstanceGroupManagers client cannot be nil")
	}

	if config.Client.RegionInstanceGroupManagers == nil {
		return nil, fmt.Errorf("GCP RegionInstanceGroupManagers client cannot be nil")
	}

	if config.ProjectID == "" {
		return nil, fmt.Errorf("project ID cannot be empty")
	}

	if err := gcpUtils.ValidateMIGSelection(config.Names, config.LabelSelector); err != nil {
		return nil, fmt.Errorf("invalid instance-group-managers selection: %w", err)
	}

	return &InstanceGroupManagers{
		Config: config,
		Period: config.Period,
		Logger: zerolog.Ctx(ctx),
	}, nil
}
