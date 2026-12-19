package clickhouse

import (
	"context"
	"fmt"

	"github.com/rs/zerolog"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
)

// NewInstallations creates a manager for ClickHouseInstallations.
func NewInstallations(ctx context.Context, config *utils.Config) (*Clickhouse, error) {
	return newClickhouse(ctx, config, installationsGVR, installationKind)
}

// NewKeeperInstallations creates a manager for ClickHouseKeeperInstallations.
func NewKeeperInstallations(ctx context.Context, config *utils.Config) (*Clickhouse, error) {
	return newClickhouse(ctx, config, keeperInstallationsGVR, keeperInstallationKind)
}

func newClickhouse(ctx context.Context, config *utils.Config, gvr schema.GroupVersionResource, kind string) (*Clickhouse, error) {
	logger := zerolog.Ctx(ctx)
	clientAdapter := utils.NewKubernetesClientAdapter(config.Client)
	namespaceMgr := utils.NewNamespaceManager(clientAdapter, *logger, nil)

	k8sResource, err := namespaceMgr.InitConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("error initializing k8s config: %w", err)
	}

	return &Clickhouse{
		Resource:          k8sResource,
		Client:            config.DynamicClient.Resource(gvr),
		Logger:            logger,
		AnnotationManager: utils.NewAnnotationManager(),
		Kind:              kind,
	}, nil
}
