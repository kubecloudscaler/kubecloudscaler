package handlers_test

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/k8s/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/k8s/service/handlers"
)

func TestScalingHandlerPreservesExistingSuccessResults(t *testing.T) {
	logger := zerolog.Nop()
	scaler := &kubecloudscalerv1alpha3.K8s{Spec: kubecloudscalerv1alpha3.K8sSpec{
		Resources: common.Resources{Types: []common.ResourceKind{"invalid-resource"}},
	}}
	ctx := &service.ReconciliationContext{
		Ctx:    context.Background(),
		Logger: &logger,
		Scaler: scaler,
		SuccessResults: []common.ScalerStatusSuccess{{
			Kind: "deployment",
			Name: "already-completed",
		}},
	}

	err := handlers.NewScalingHandler().Execute(ctx)
	require.Error(t, err)
	assert.Contains(t, ctx.SuccessResults, common.ScalerStatusSuccess{Kind: "deployment", Name: "already-completed"})
}

func TestScalingHandlerDoesNotMutateExistingResultElements(t *testing.T) {
	logger := zerolog.Nop()
	scaler := &kubecloudscalerv1alpha3.K8s{
		ObjectMeta: metav1.ObjectMeta{Name: "scaler"},
		Spec: kubecloudscalerv1alpha3.K8sSpec{
			Resources: common.Resources{Types: []common.ResourceKind{"invalid-resource"}},
		},
	}
	existing := common.ScalerStatusSuccess{Kind: "deployment", Name: "already-completed", Comment: "keep"}
	ctx := &service.ReconciliationContext{
		Ctx:            context.Background(),
		Logger:         &logger,
		Scaler:         scaler,
		SuccessResults: []common.ScalerStatusSuccess{existing},
	}

	_ = handlers.NewScalingHandler().Execute(ctx)
	require.Len(t, ctx.SuccessResults, 1)
	assert.Equal(t, existing, ctx.SuccessResults[0])
}
