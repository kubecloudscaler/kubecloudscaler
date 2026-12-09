package clickhouse

// +kubebuilder:rbac:groups=clickhouse.altinity.com,resources=clickhouseinstallations,verbs=get;list;patch
// +kubebuilder:rbac:groups=clickhouse-keeper.altinity.com,resources=clickhousekeeperinstallations,verbs=get;list;patch

import (
	"context"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/resources/base"
)

const (
	installationKind       = "clickhouseinstallation"
	keeperInstallationKind = "clickhousekeeperinstallation"
)

var (
	installationsGVR = schema.GroupVersionResource{
		Group:    "clickhouse.altinity.com",
		Version:  "v1",
		Resource: "clickhouseinstallations",
	}
	keeperInstallationsGVR = schema.GroupVersionResource{
		Group:    "clickhouse-keeper.altinity.com",
		Version:  "v1",
		Resource: "clickhousekeeperinstallations",
	}
)

// SetState stops or starts the installations according to the current period.
func (c *Clickhouse) SetState(ctx context.Context) ([]common.ScalerStatusSuccess, []common.ScalerStatusFailed, error) {
	processor := base.NewProcessor(
		&stopLister{client: c.Client},
		&stopGetter{client: c.Client},
		&stopUpdater{client: c.Client},
		base.NewAltinityStopStrategy(c.Kind, c.Logger, c.AnnotationManager),
		c.Resource,
		c.Logger,
	)

	return processor.ProcessResources(ctx)
}
