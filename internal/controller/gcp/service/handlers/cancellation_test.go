package handlers_test

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/gcp/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/gcp/service/handlers"
)

func TestAuthFailurePropagatesCancellation(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, kubecloudscalerv1alpha3.AddToScheme(scheme))
	scaler := &kubecloudscalerv1alpha3.Gcp{
		ObjectMeta: metav1.ObjectMeta{Name: "test"},
		Spec: kubecloudscalerv1alpha3.GcpSpec{Config: kubecloudscalerv1alpha3.GcpConfig{
			AuthSecret: ptr.To("missing"),
		}},
	}
	client := fake.NewClientBuilder().WithScheme(scheme).WithObjects(scaler).Build()
	logger := zerolog.Nop()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reconCtx := &service.ReconciliationContext{Ctx: ctx, Client: client, Logger: &logger, Scaler: scaler}

	err := handlers.NewAuthHandler(nil).Execute(reconCtx)
	require.ErrorIs(t, err, context.Canceled)
	assert.False(t, service.IsRecoverableError(err))
}
