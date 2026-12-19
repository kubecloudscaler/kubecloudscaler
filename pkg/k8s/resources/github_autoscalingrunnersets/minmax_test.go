package ars

import (
	"testing"

	actionsV1alpha1 "github.com/actions/actions-runner-controller/apis/actions.github.com/v1alpha1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"
)

func TestSetMinMaxReplicas_restoresAbsentMaxAsNil(t *testing.T) {
	item := &runnerSetItem{
		AutoscalingRunnerSet: &actionsV1alpha1.AutoscalingRunnerSet{
			Spec: actionsV1alpha1.AutoscalingRunnerSetSpec{
				MinRunners: ptr.To(1),
				MaxRunners: ptr.To(5),
			},
		},
	}

	setMinMaxReplicas(item, ptr.To(int32(2)), nil)

	require.NotNil(t, item.Spec.MinRunners)
	assert.Equal(t, 2, *item.Spec.MinRunners)
	assert.Nil(t, item.Spec.MaxRunners)
}
