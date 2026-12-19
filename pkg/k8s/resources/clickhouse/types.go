// Package clickhouse stops and starts Altinity ClickHouse and ClickHouse Keeper installations through spec.stop.
package clickhouse

import (
	"github.com/rs/zerolog"
	"k8s.io/client-go/dynamic"

	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
)

// Clickhouse manages one kind of Altinity installation.
type Clickhouse struct {
	Resource          *utils.K8sResource
	Client            dynamic.NamespaceableResourceInterface
	Logger            *zerolog.Logger
	AnnotationManager utils.AnnotationManager
	Kind              string
}
