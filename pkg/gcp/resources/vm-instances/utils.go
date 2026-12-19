// Package vminstances provides utility functions for VM instance management in GCP.
package vminstances

import (
	"context"
	"fmt"

	"github.com/rs/zerolog"

	gcpUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
)

// New creates a new VMInstances resource handler
func New(ctx context.Context, config *gcpUtils.Config) (*VMInstances, error) {
	if config == nil {
		return nil, fmt.Errorf("config cannot be nil")
	}

	if config.Client == nil {
		return nil, fmt.Errorf("GCP client cannot be nil")
	}

	if config.ProjectID == "" {
		return nil, fmt.Errorf("project ID cannot be empty")
	}

	if err := gcpUtils.ValidateLabelSelector(config.LabelSelector); err != nil {
		return nil, fmt.Errorf("invalid label selector: %w", err)
	}

	return &VMInstances{
		Config: config,
		Period: config.Period,
		Logger: zerolog.Ctx(ctx),
	}, nil
}
