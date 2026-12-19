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
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	deletedNow := metav1.NewTime(now)
	expired := metav1.NewTime(now.Add(-RestoreOnDeleteTimeout - time.Minute))
	justBeforeDeadline := metav1.NewTime(now.Add(-RestoreOnDeleteTimeout + time.Second))
	atDeadline := metav1.NewTime(now.Add(-RestoreOnDeleteTimeout))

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
			deletedAt:       &deletedNow,
			want:            true,
		},
		{
			name:            "restore succeeded",
			restoreOnDelete: true,
			failed:          nil,
			deletedAt:       &deletedNow,
			want:            false,
		},
		{
			name:            "restoreOnDelete disabled",
			restoreOnDelete: false,
			failed:          failed,
			deletedAt:       &deletedNow,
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
			name:            "one second before the deadline",
			restoreOnDelete: true,
			failed:          failed,
			deletedAt:       &justBeforeDeadline,
			want:            true,
		},
		{
			name:            "exactly at the deadline",
			restoreOnDelete: true,
			failed:          failed,
			deletedAt:       &atDeadline,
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
			assert.Equal(t, tt.want, HoldFinalizerForRestore(tt.restoreOnDelete, tt.failed, tt.deletedAt, now))
		})
	}
}

func TestRestoreOnDeleteDeadline(t *testing.T) {
	t.Parallel()

	deletedAt := metav1.NewTime(time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC))

	assert.Equal(t, deletedAt.Add(RestoreOnDeleteTimeout), RestoreOnDeleteDeadline(&deletedAt))
	assert.True(t, RestoreOnDeleteDeadline(nil).IsZero())
}

func TestRestoreOnDeleteComment(t *testing.T) {
	t.Parallel()

	deadline := time.Date(2026, 12, 19, 11, 10, 0, 0, time.FixedZone("CET", 3600))

	assert.Equal(t, "restore on delete failed, retrying until 2026-12-19T10:10:00Z", RestoreOnDeleteComment(deadline))
}
