package utils

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
)

func TestHasFailures(t *testing.T) {
	t.Parallel()

	failed := []common.ScalerStatusFailed{{Kind: "deployments", Name: "app", Reason: "conflict"}}

	tests := []struct {
		name string
		cp   *common.ScalerStatusPeriod
		want bool
	}{
		{name: "nil period", cp: nil, want: false},
		{name: "empty failed list", cp: &common.ScalerStatusPeriod{}, want: false},
		{name: "previous run left failures", cp: &common.ScalerStatusPeriod{Failed: failed}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, HasFailures(tt.cp))
		})
	}
}

func TestHoldFinalizerForRestore(t *testing.T) {
	t.Parallel()

	failed := []common.ScalerStatusFailed{{Kind: "deployments", Name: "app", Reason: "conflict"}}
	now := metav1.Now()
	expired := metav1.NewTime(time.Now().Add(-RestoreOnDeleteTimeout - time.Minute))

	tests := []struct {
		name            string
		restoreOnDelete bool
		failed          []common.ScalerStatusFailed
		deletedAt       *metav1.Time
		want            bool
	}{
		{
			name:            "restore failed within the bound",
			restoreOnDelete: true,
			failed:          failed,
			deletedAt:       &now,
			want:            true,
		},
		{
			name:            "restore succeeded",
			restoreOnDelete: true,
			failed:          nil,
			deletedAt:       &now,
			want:            false,
		},
		{
			name:            "restoreOnDelete disabled",
			restoreOnDelete: false,
			failed:          failed,
			deletedAt:       &now,
			want:            false,
		},
		{
			name:            "bound reached",
			restoreOnDelete: true,
			failed:          failed,
			deletedAt:       &expired,
			want:            false,
		},
		{
			name:            "missing deletion timestamp",
			restoreOnDelete: true,
			failed:          failed,
			deletedAt:       nil,
			want:            false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, HoldFinalizerForRestore(tt.restoreOnDelete, tt.failed, tt.deletedAt))
		})
	}
}
