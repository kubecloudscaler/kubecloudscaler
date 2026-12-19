package shared

import (
	"strconv"
	"testing"
	"time"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestApplyScalerReady(t *testing.T) {
	t.Parallel()

	const generation = int64(5)
	const success = 3

	tests := []struct {
		name       string
		periodType string
		failed     int
		invalid    bool
		wantStatus metav1.ConditionStatus
		wantReason string
	}{
		{
			name:       "down with no failures",
			periodType: "down",
			failed:     0,
			invalid:    false,
			wantStatus: metav1.ConditionTrue,
			wantReason: ReasonPeriodApplied,
		},
		{
			name:       "noaction with no failures",
			periodType: "noaction",
			failed:     0,
			invalid:    false,
			wantStatus: metav1.ConditionTrue,
			wantReason: ReasonNoAction,
		},
		{
			name:       "down with a failure",
			periodType: "down",
			failed:     1,
			invalid:    false,
			wantStatus: metav1.ConditionFalse,
			wantReason: ReasonScalingFailed,
		},
		{
			name:       "down but period invalid",
			periodType: "down",
			failed:     0,
			invalid:    true,
			wantStatus: metav1.ConditionFalse,
			wantReason: ReasonPeriodInvalid,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			status := &common.ScalerStatus{}

			ApplyScalerReady(status, generation, tt.periodType, tt.failed, success, tt.invalid)

			assert.Equal(t, generation, status.ObservedGeneration)
			require.Len(t, status.Conditions, 1)

			cond := status.Conditions[0]
			assert.Equal(t, ConditionTypeReady, cond.Type)
			assert.Equal(t, tt.wantStatus, cond.Status)
			assert.Equal(t, tt.wantReason, cond.Reason)
			assert.Equal(t, generation, cond.ObservedGeneration)
			assert.Contains(t, cond.Message, strconv.Itoa(success))
			assert.Contains(t, cond.Message, strconv.Itoa(tt.failed))
			assert.False(t, cond.LastTransitionTime.IsZero())
		})
	}
}

func TestReadyLastTransitionTimeStable(t *testing.T) {
	t.Parallel()

	status := &common.ScalerStatus{}

	ApplyScalerReady(status, 1, "down", 0, 2, false)
	require.Len(t, status.Conditions, 1)
	first := status.Conditions[0].LastTransitionTime

	ApplyScalerReady(status, 1, "down", 0, 2, false)
	require.Len(t, status.Conditions, 1)
	second := status.Conditions[0].LastTransitionTime

	assert.Equal(t, first, second)
}

func TestPreservePeriodTransition(t *testing.T) {
	t.Parallel()

	t.Run("keeps the previous time when type and name are unchanged", func(t *testing.T) {
		t.Parallel()

		previousTime := metav1.NewTime(time.Now().Add(-time.Hour).Truncate(time.Second))
		previous := &common.ScalerStatusPeriod{
			Type:               "down",
			Name:               "night",
			LastTransitionTime: &previousTime,
		}
		next := &common.ScalerStatusPeriod{
			Type: "down",
			Name: "night",
		}
		now := metav1.NewTime(time.Now().Truncate(time.Second))

		PreservePeriodTransition(previous, next, now)

		require.NotNil(t, next.LastTransitionTime)
		assert.Equal(t, previousTime, *next.LastTransitionTime)
	})

	t.Run("replaces the time when type changes", func(t *testing.T) {
		t.Parallel()

		previousTime := metav1.NewTime(time.Now().Add(-time.Hour).Truncate(time.Second))
		previous := &common.ScalerStatusPeriod{
			Type:               "down",
			Name:               "night",
			LastTransitionTime: &previousTime,
		}
		next := &common.ScalerStatusPeriod{
			Type: "noaction",
			Name: "night",
		}
		now := metav1.NewTime(time.Now().Truncate(time.Second))

		PreservePeriodTransition(previous, next, now)

		require.NotNil(t, next.LastTransitionTime)
		assert.Equal(t, now, *next.LastTransitionTime)
	})
}

func TestScalerStatusEqual(t *testing.T) {
	t.Parallel()

	comments := "down"
	a := common.ScalerStatus{
		ObservedGeneration: 1,
		Comments:           &comments,
	}
	b := common.ScalerStatus{
		ObservedGeneration: 1,
		Comments:           &comments,
	}

	assert.True(t, ScalerStatusEqual(a, b))

	b.ObservedGeneration = 2
	assert.False(t, ScalerStatusEqual(a, b))
}
