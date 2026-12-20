package v1alpha3

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

func TestValidatePeriodRejectsOvernightOnNonMatchingWeekday(t *testing.T) {
	period := common.ScalerPeriod{
		Type: common.PeriodTypeDown,
		Time: common.TimePeriod{Recurring: &common.RecurringPeriod{
			Days:      []common.DayOfWeek{common.DayMonday},
			StartTime: "22:00",
			EndTime:   "06:00",
		}},
	}
	require.ErrorIs(t, validatePeriod(period, 0), periodPkg.ErrStartAfterEnd)
}

func TestFlowGetPeriodDurationRejectsEqualStartEnd(t *testing.T) {
	validator := &FlowCustomValidator{}
	period := &common.ScalerPeriod{
		Type: common.PeriodTypeDown,
		Time: common.TimePeriod{Recurring: &common.RecurringPeriod{
			Days:      []common.DayOfWeek{common.DayAll},
			StartTime: "10:00",
			EndTime:   "10:00",
		}},
	}
	_, err := validator.getPeriodDuration(period)
	require.ErrorIs(t, err, periodPkg.ErrZeroPeriodDuration)
}

func TestFlowGetPeriodDurationAllowsMidnightEndOfDay(t *testing.T) {
	validator := &FlowCustomValidator{}
	period := &common.ScalerPeriod{
		Type: common.PeriodTypeDown,
		Time: common.TimePeriod{Recurring: &common.RecurringPeriod{
			Days: []common.DayOfWeek{common.DayAll}, StartTime: "00:00", EndTime: "00:00",
		}},
	}
	duration, err := validator.getPeriodDuration(period)
	require.NoError(t, err)
	require.Equal(t, 24*time.Hour, duration)
}

func TestFlowGetPeriodDurationAllowsEndOfDayBeforeMidnight(t *testing.T) {
	validator := &FlowCustomValidator{}
	period := &common.ScalerPeriod{
		Type: common.PeriodTypeDown,
		Time: common.TimePeriod{Recurring: &common.RecurringPeriod{
			Days: []common.DayOfWeek{common.DayAll}, StartTime: "22:00", EndTime: "00:00",
		}},
	}
	duration, err := validator.getPeriodDuration(period)
	require.NoError(t, err)
	require.Equal(t, 2*time.Hour, duration)
}

func TestFlowGetPeriodDurationRejectsInvalidFixedRanges(t *testing.T) {
	validator := &FlowCustomValidator{}
	for _, test := range []struct {
		name  string
		start string
		end   string
		want  error
	}{
		{
			name: "equal", start: "2026-01-01 10:00:00", end: "2026-01-01 10:00:00", want: periodPkg.ErrZeroPeriodDuration,
		},
		{
			name: "reversed", start: "2026-01-01 10:00:30", end: "2026-01-01 10:00:00", want: periodPkg.ErrStartAfterEnd,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			period := &common.ScalerPeriod{
				Type: common.PeriodTypeDown,
				Time: common.TimePeriod{Fixed: &common.FixedPeriod{StartTime: test.start, EndTime: test.end}},
			}
			_, err := validator.getPeriodDuration(period)
			require.ErrorIs(t, err, test.want)
		})
	}
}

func TestFlowValidationRejectsOvernightOnNonMatchingWeekday(t *testing.T) {
	flow := &kubecloudscalerv1alpha3.Flow{Spec: kubecloudscalerv1alpha3.FlowSpec{
		Periods: []common.ScalerPeriod{{
			Name: "night",
			Type: common.PeriodTypeDown,
			Time: common.TimePeriod{Recurring: &common.RecurringPeriod{
				Days:      []common.DayOfWeek{common.DayMonday},
				StartTime: "22:00",
				EndTime:   "06:00",
			}},
		}},
	}}
	validator := &FlowCustomValidator{}
	_, err := validator.ValidateCreate(context.Background(), flow)
	require.ErrorIs(t, err, periodPkg.ErrStartAfterEnd)
}
