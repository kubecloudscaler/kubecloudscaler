package v1alpha3

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

func TestAdmissionValidationIsIndependentOfWeekday(t *testing.T) {
	for _, day := range []common.DayOfWeek{
		common.DayMonday, common.DayTuesday, common.DayWednesday, common.DayThursday,
		common.DayFriday, common.DaySaturday, common.DaySunday,
	} {
		t.Run(string(day), func(t *testing.T) {
			period := common.ScalerPeriod{
				Name: "night",
				Type: common.PeriodTypeDown,
				Time: common.TimePeriod{Recurring: &common.RecurringPeriod{
					Days: []common.DayOfWeek{day}, StartTime: "22:00", EndTime: "06:00",
				}},
			}
			k8s := &kubecloudscalerv1alpha3.K8s{Spec: kubecloudscalerv1alpha3.K8sSpec{
				Periods: []common.ScalerPeriod{period},
			}}
			gcp := &kubecloudscalerv1alpha3.Gcp{Spec: kubecloudscalerv1alpha3.GcpSpec{
				Config:  kubecloudscalerv1alpha3.GcpConfig{ProjectID: "project"},
				Periods: []common.ScalerPeriod{period},
			}}
			flow := &kubecloudscalerv1alpha3.Flow{Spec: kubecloudscalerv1alpha3.FlowSpec{
				Periods: []common.ScalerPeriod{period},
			}}

			_, k8sErr := (&K8sCustomValidator{}).ValidateCreate(context.Background(), k8s)
			_, gcpErr := (&GcpCustomValidator{}).ValidateCreate(context.Background(), gcp)
			_, flowErr := (&FlowCustomValidator{}).ValidateCreate(context.Background(), flow)
			require.ErrorIs(t, k8sErr, periodPkg.ErrStartAfterEnd)
			require.ErrorIs(t, gcpErr, periodPkg.ErrStartAfterEnd)
			require.ErrorIs(t, flowErr, periodPkg.ErrStartAfterEnd)
		})
	}
}
