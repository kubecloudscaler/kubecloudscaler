package v1alpha3

import (
	"context"
	"testing"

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
