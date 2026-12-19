package common

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestScalerStatusRoundTrip(t *testing.T) {
	t.Parallel()

	now := metav1.NewTime(time.Now().Truncate(time.Second))

	status := ScalerStatus{
		ObservedGeneration: 4,
		Conditions: []metav1.Condition{
			{
				Type:               "Ready",
				Status:             metav1.ConditionTrue,
				Reason:             "PeriodApplied",
				Message:            "1 succeeded, 0 failed",
				LastTransitionTime: now,
			},
		},
		CurrentPeriod: &ScalerStatusPeriod{
			Type:               "down",
			LastTransitionTime: &now,
			Successful: []ScalerStatusSuccess{
				{Kind: "deployments", Namespace: "staging", Name: "api"},
			},
		},
	}

	data, err := json.Marshal(&status)
	require.NoError(t, err)

	var roundTripped ScalerStatus
	require.NoError(t, json.Unmarshal(data, &roundTripped))

	assert.Equal(t, int64(4), roundTripped.ObservedGeneration)
	require.Len(t, roundTripped.Conditions, 1)
	assert.Equal(t, "Ready", roundTripped.Conditions[0].Type)
	require.NotNil(t, roundTripped.CurrentPeriod)
	require.NotNil(t, roundTripped.CurrentPeriod.LastTransitionTime)
	assert.Equal(t, now.Time, roundTripped.CurrentPeriod.LastTransitionTime.Time)
	require.Len(t, roundTripped.CurrentPeriod.Successful, 1)
	assert.Equal(t, "deployments", roundTripped.CurrentPeriod.Successful[0].Kind)
	assert.Equal(t, "staging", roundTripped.CurrentPeriod.Successful[0].Namespace)
	assert.Equal(t, "api", roundTripped.CurrentPeriod.Successful[0].Name)
}
