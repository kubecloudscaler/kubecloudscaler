// Package hpa provides utility functions for HorizontalPodAutoscaler resource management.
package hpa

import (
	"context"
	"fmt"

	"github.com/rs/zerolog"

	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
)

// New creates a new HorizontalPodAutoscalers resource manager.
func New(ctx context.Context, config *utils.Config) (*HorizontalPodAutoscalers, error) {
	logger := zerolog.Ctx(ctx)
	clientAdapter := utils.NewKubernetesClientAdapter(config.Client)
	namespaceMgr := utils.NewNamespaceManager(clientAdapter, *logger, nil)

	k8sResource, err := namespaceMgr.InitConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("error initializing k8s config: %w", err)
	}

	resource := &HorizontalPodAutoscalers{
		Resource: k8sResource,
		Logger:   logger,
	}

	resource.init(config.Client)

	return resource, nil
}
