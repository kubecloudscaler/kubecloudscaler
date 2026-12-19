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
		wantStatus metav1.ConditionStatus
		wantReason string
	}{
		{
			name:       "down with no failures",
			periodType: "down",
			failed:     0,
			wantStatus: metav1.ConditionTrue,
			wantReason: ReasonPeriodApplied,
		},
		{
			name:       "noaction with no failures",
			periodType: "noaction",
			failed:     0,
			wantStatus: metav1.ConditionTrue,
			wantReason: ReasonNoAction,
		},
		{
			name:       "down with a failure",
			periodType: "down",
			failed:     1,
			wantStatus: metav1.ConditionFalse,
			wantReason: ReasonScalingFailed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			status := &common.ScalerStatus{}

			ApplyScalerReady(status, generation, tt.periodType, success, tt.failed)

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

func TestApplyScalerInvalid(t *testing.T) {
	t.Parallel()

	const generation = int64(7)

	status := &common.ScalerStatus{}

	ApplyScalerInvalid(status, generation, "start time is after end time")

	assert.Equal(t, generation, status.ObservedGeneration)
	require.Len(t, status.Conditions, 1)

	cond := status.Conditions[0]
	assert.Equal(t, ConditionTypeReady, cond.Type)
	assert.Equal(t, metav1.ConditionFalse, cond.Status)
	assert.Equal(t, ReasonPeriodInvalid, cond.Reason)
	assert.Equal(t, generation, cond.ObservedGeneration)
	assert.Equal(t, "start time is after end time", cond.Message)
	assert.False(t, cond.LastTransitionTime.IsZero())
}

func TestStatusIsCurrent(t *testing.T) {
	t.Parallel()

	withReady := func(observed int64) *common.ScalerStatus {
		status := &common.ScalerStatus{}
		ApplyScalerReady(status, observed, "noaction", 0, 0)
		return status
	}

	assert.True(t, StatusIsCurrent(withReady(4), 4), "same generation with a Ready condition")
	assert.False(t, StatusIsCurrent(withReady(3), 4), "observedGeneration behind generation")
	assert.False(t, StatusIsCurrent(&common.ScalerStatus{ObservedGeneration: 4}, 4), "no Ready condition")
}

func TestStaleGenerationError(t *testing.T) {
	t.Parallel()

	err := NewStaleGenerationError(3, 4)

	require.ErrorIs(t, err, ErrStaleGeneration)
	assert.Contains(t, err.Error(), "3")
	assert.Contains(t, err.Error(), "4")
}

func TestReadyLastTransitionTimeStable(t *testing.T) {
	t.Parallel()

	status := &common.ScalerStatus{}

	ApplyScalerReady(status, 1, "down", 2, 0)
	require.Len(t, status.Conditions, 1)
	first := status.Conditions[0].LastTransitionTime

	ApplyScalerReady(status, 1, "down", 2, 0)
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
