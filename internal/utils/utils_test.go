package utils

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

func TestSetActivePeriodLoadErrorNamesCause(t *testing.T) {
	t.Parallel()

	// A midnight-crossing recurring window is rejected by pkg/period.
	periods := []*common.ScalerPeriod{{
		Type: common.PeriodTypeDown,
		Time: common.TimePeriod{
			Recurring: &common.RecurringPeriod{
				Days:      []common.DayOfWeek{common.DayAll},
				StartTime: "22:00",
				EndTime:   "07:00",
				Once:      ptr.To(false),
			},
		},
	}}

	logger := zerolog.Nop()
	period, err := SetActivePeriod(&logger, periods, &common.ScalerStatus{}, false)

	require.Error(t, err)
	assert.Nil(t, period)
	require.ErrorIs(t, err, ErrLoadPeriod)
	require.ErrorIs(t, err, periodPkg.ErrStartAfterEnd)
	assert.Contains(t, err.Error(), ErrLoadPeriod.Error())
	assert.Contains(t, err.Error(), periodPkg.ErrStartAfterEnd.Error())
}
