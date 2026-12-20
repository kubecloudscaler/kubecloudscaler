package handlers_test

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/gcp/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/gcp/service/handlers"
)

func TestAuthFailureDuringDeleteSkipsScaling(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, kubecloudscalerv1alpha3.AddToScheme(scheme))
	scaler := &kubecloudscalerv1alpha3.Gcp{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "test",
			Finalizers:        []string{handlers.ScalerFinalizer},
			DeletionTimestamp: &metav1.Time{Time: time.Now()},
		},
		Spec: kubecloudscalerv1alpha3.GcpSpec{
			Config: kubecloudscalerv1alpha3.GcpConfig{
				ProjectID:       "project",
				Region:          "region",
				AuthSecret:      ptr.To("missing"),
				RestoreOnDelete: true,
			},
			Periods: []common.ScalerPeriod{{
				Type: common.PeriodTypeDown,
				Time: common.TimePeriod{Recurring: &common.RecurringPeriod{
					Days:      []common.DayOfWeek{common.DayAll},
					StartTime: "00:00",
					EndTime:   "23:59",
				}},
			}},
		},
	}
	client := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(scaler).
		WithStatusSubresource(&kubecloudscalerv1alpha3.Gcp{}).Build()
	logger := zerolog.Nop()
	ctx := &service.ReconciliationContext{
		Ctx:     context.Background(),
		Request: ctrl.Request{NamespacedName: types.NamespacedName{Name: "test"}},
		Client:  client,
		Logger:  &logger,
	}

	fetch := handlers.NewFetchHandler()
	finalizer := handlers.NewFinalizerHandler()
	auth := handlers.NewAuthHandler(nil)
	period := handlers.NewPeriodHandler()
	scaling := handlers.NewScalingHandler()
	status := handlers.NewStatusHandler()
	fetch.SetNext(finalizer)
	finalizer.SetNext(auth)
	auth.SetNext(period)
	period.SetNext(scaling)
	scaling.SetNext(status)

	var err error
	require.NotPanics(t, func() { err = fetch.Execute(ctx) })
	require.NoError(t, err)
	assert.True(t, ctx.ShouldFinalize)
	assert.True(t, ctx.SkipScaling)
	require.Len(t, ctx.FailedResults, 1)
	assert.Equal(t, "auth", ctx.FailedResults[0].Kind)

	persisted := &kubecloudscalerv1alpha3.Gcp{}
	require.NoError(t, client.Get(context.Background(), types.NamespacedName{Name: "test"}, persisted))
	assert.Contains(t, persisted.Finalizers, handlers.ScalerFinalizer)
	require.NotNil(t, persisted.Status.CurrentPeriod)
	require.Len(t, persisted.Status.CurrentPeriod.Failed, 1)
	assert.Equal(t, "auth", persisted.Status.CurrentPeriod.Failed[0].Kind)
}
