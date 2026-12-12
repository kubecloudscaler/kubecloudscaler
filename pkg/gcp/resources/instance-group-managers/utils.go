// Package instancegroupmanagers provides MIG scaling functionality for GCP resources.
package instancegroupmanagers

import (
	"context"
	"fmt"

	"github.com/rs/zerolog"

	gcpUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
)

// New creates a new InstanceGroupManagers resource handler.
// names and labelSelector are mutually exclusive: use names for explicit MIG selection,
// or labelSelector for instance-label-based zonal MIG discovery (not both).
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

	if config.ProjectID == "" {
		return nil, fmt.Errorf("project ID cannot be empty")
	}

	if len(config.Names) > 0 && config.LabelSelector != nil {
		return nil, fmt.Errorf(
			"cannot set both names and labelSelector for instance-group-managers: " +
				"use names for explicit selection or labelSelector for instance-label-based MIG discovery, not both")
	}

	return &InstanceGroupManagers{
		Config: config,
		Period: config.Period,
		Logger: zerolog.Ctx(ctx),
	}, nil
}
