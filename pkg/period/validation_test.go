package period

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
)

func TestValidateConfigRejectsOvernightRegardlessOfWeekday(t *testing.T) {
	for _, day := range []common.DayOfWeek{common.DayMonday, common.DaySunday} {
		period := &common.ScalerPeriod{
			Type: common.PeriodTypeDown,
			Time: common.TimePeriod{Recurring: &common.RecurringPeriod{
				Days:      []common.DayOfWeek{day},
				StartTime: "22:00",
				EndTime:   "06:00",
			}},
		}
		require.ErrorIs(t, ValidateConfig(period), ErrStartAfterEnd)
	}
}

func TestValidateConfigAcceptsEuropeParisTimezone(t *testing.T) {
	period := &common.ScalerPeriod{
		Type: common.PeriodTypeDown,
		Time: common.TimePeriod{Recurring: &common.RecurringPeriod{
			Days:      []common.DayOfWeek{common.DayAll},
			StartTime: "19:00",
			EndTime:   "21:00",
			Timezone:  ptr.To("Europe/Paris"),
		}},
	}
	require.NoError(t, ValidateConfig(period))
}

func TestValidateConfigRejectsInvalidTimezoneAndGracePeriod(t *testing.T) {
	period := &common.ScalerPeriod{
		Type: common.PeriodTypeDown,
		Time: common.TimePeriod{Recurring: &common.RecurringPeriod{
			Days:        []common.DayOfWeek{common.DayAll},
			StartTime:   "00:00",
			EndTime:     "23:59",
			Timezone:    ptr.To("Not/A_Timezone"),
			GracePeriod: ptr.To("invalid"),
		}},
	}
	require.Error(t, ValidateConfig(period))
}

func TestValidateConfigAndActivationRejectReversedFixedRange(t *testing.T) {
	period := &common.ScalerPeriod{
		Type: common.PeriodTypeDown,
		Time: common.TimePeriod{Fixed: &common.FixedPeriod{
			StartTime: "2026-01-01 10:00:30",
			EndTime:   "2026-01-01 10:00:00",
		}},
	}
	require.ErrorIs(t, ValidateConfig(period), ErrStartAfterEnd)
	_, err := New(period)
	require.ErrorIs(t, err, ErrStartAfterEnd)
}

func TestValidateConfigRejectsZeroDurationPeriods(t *testing.T) {
	for _, test := range []struct {
		name   string
		period *common.ScalerPeriod
	}{
		{
			name: "recurring",
			period: &common.ScalerPeriod{Type: common.PeriodTypeDown, Time: common.TimePeriod{Recurring: &common.RecurringPeriod{
				Days: []common.DayOfWeek{common.DayAll}, StartTime: "10:00", EndTime: "10:00",
			}}},
		},
		{
			name: "fixed",
			period: &common.ScalerPeriod{Type: common.PeriodTypeDown, Time: common.TimePeriod{Fixed: &common.FixedPeriod{
				StartTime: "2026-01-01 10:00:00", EndTime: "2026-01-01 10:00:00",
			}}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.ErrorIs(t, ValidateConfig(test.period), ErrZeroPeriodDuration)
			_, err := New(test.period)
			require.ErrorIs(t, err, ErrZeroPeriodDuration)
		})
	}
}

func TestValidateConfigAllowsMidnightEndOfDay(t *testing.T) {
	period := &common.ScalerPeriod{
		Type: common.PeriodTypeDown,
		Time: common.TimePeriod{Recurring: &common.RecurringPeriod{
			Days: []common.DayOfWeek{common.DayAll}, StartTime: "00:00", EndTime: "00:00",
		}},
	}
	require.NoError(t, ValidateConfig(period))
	_, err := New(period)
	require.NoError(t, err)
}

func TestValidateConfigAcceptsValidFixedPeriod(t *testing.T) {
	period := &common.ScalerPeriod{
		Type: common.PeriodTypeDown,
		Time: common.TimePeriod{Fixed: &common.FixedPeriod{
			StartTime: "2026-01-01 22:00:00",
			EndTime:   "2026-01-02 06:00:00",
		}},
	}
	require.NoError(t, ValidateConfig(period))
}
