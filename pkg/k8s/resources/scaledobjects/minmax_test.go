package scaledobjects

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"
)

func TestSetMinMaxReplicas_restoresAbsentMaxAsNil(t *testing.T) {
	item := &scaledObjectItem{
		ScaledObject: &ScaledObject{
			Spec: ScaledObjectSpec{
				MinReplicaCount: ptr.To(int32(1)),
				MaxReplicaCount: ptr.To(int32(5)),
			},
		},
	}

	setMinMaxReplicas(item, ptr.To(int32(2)), nil)

	require.NotNil(t, item.Spec.MinReplicaCount)
	assert.Equal(t, int32(2), *item.Spec.MinReplicaCount)
	assert.Nil(t, item.Spec.MaxReplicaCount)
}
