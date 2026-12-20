package handlers

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/k8s/service"
	k8sUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/resources"
)

func TestProcessResourcePropagatesFactoryCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	logger := zerolog.Nop()
	client := fake.NewSimpleClientset()
	client.PrependReactor("list", "namespaces", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, context.Canceled
	})
	reconCtx := &service.ReconciliationContext{
		Ctx:    ctx,
		Logger: &logger,
		Scaler: &kubecloudscalerv1alpha3.K8s{},
		ResourceConfig: resources.Config{K8s: &k8sUtils.Config{
			Client: client,
			Period: &periodPkg.Period{Type: common.PeriodTypeDown},
		}},
	}
	handler := &ScalingHandler{}
	var success []common.ScalerStatusSuccess
	var failed []common.ScalerStatusFailed
	var errs []error

	err := handler.processResource(reconCtx, "deployments", &success, &failed, &errs)
	require.ErrorIs(t, err, context.Canceled)
}
