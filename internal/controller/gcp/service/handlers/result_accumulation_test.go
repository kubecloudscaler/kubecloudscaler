package handlers_test

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/gcp/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/gcp/service/handlers"
)

func TestScalingHandlerPreservesExistingSuccessResults(t *testing.T) {
	logger := zerolog.Nop()
	scaler := &kubecloudscalerv1alpha3.Gcp{Spec: kubecloudscalerv1alpha3.GcpSpec{
		Resources: common.Resources{Types: []common.ResourceKind{"invalid-resource"}},
	}}
	ctx := &service.ReconciliationContext{
		Ctx:    context.Background(),
		Logger: &logger,
		Scaler: scaler,
		SuccessResults: []common.ScalerStatusSuccess{{
			Kind: "vm-instances",
			Name: "already-completed",
		}},
	}

	err := handlers.NewScalingHandler().Execute(ctx)
	require.Error(t, err)
	assert.Contains(t, ctx.SuccessResults, common.ScalerStatusSuccess{Kind: "vm-instances", Name: "already-completed"})
}
