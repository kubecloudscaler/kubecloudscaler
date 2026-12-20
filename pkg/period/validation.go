package period

import (
	"fmt"
	"time"

	"k8s.io/utils/ptr"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
)

// ValidateConfig validates a period without evaluating activation on the current clock.
func ValidateConfig(period *common.ScalerPeriod) error {
	if period == nil {
		return fmt.Errorf("period cannot be nil")
	}
	if err := period.Validate(); err != nil {
		return err
	}

	minReplicas := ptr.Deref(period.MinReplicas, int32(1))
	maxReplicas := ptr.Deref(period.MaxReplicas, minReplicas)
	if minReplicas > maxReplicas {
		return ErrMinReplicasGreaterThanMax
	}

	convertedPeriod, periodType := validationTimePeriod(period)
	timeLocation, err := validationLocation(convertedPeriod)
	if err != nil {
		return err
	}
	startTime, endTime, err := validationBounds(convertedPeriod, periodType, timeLocation)
	if err != nil {
		return err
	}
	if startTime.Equal(endTime) && (periodType != PeriodRecurringName || convertedPeriod.EndTime != midnightEndTime) {
		return ErrZeroPeriodDuration
	}
	if periodType == PeriodRecurringName {
		endTime = endTime.Add(time.Second * EndTimeInclusiveSeconds)
	}
	if startTime.After(endTime) {
		return ErrStartAfterEnd
	}

	if _, err := time.ParseDuration(ptr.Deref(convertedPeriod.GracePeriod, defaultGracePeriod)); err != nil {
		return fmt.Errorf("error parsing grace period: %w", err)
	}
	return nil
}

func validationTimePeriod(period *common.ScalerPeriod) (*common.RecurringPeriod, string) {
	if converted := convertFixedToRecurring(period.Time.Fixed); converted != nil {
		return converted, PeriodFixedName
	}
	return period.Time.Recurring, PeriodRecurringName
}

func validationLocation(period *common.RecurringPeriod) (*time.Location, error) {
	if period.Timezone == nil {
		return time.Local, nil
	}
	location, err := time.LoadLocation(ptr.Deref(period.Timezone, defaultTimezone))
	if err != nil {
		return nil, fmt.Errorf("error loading timezone: %w", err)
	}
	return location, nil
}

func validationBounds(
	period *common.RecurringPeriod,
	periodType string,
	location *time.Location,
) (time.Time, time.Time, error) {
	anchor := time.Date(2000, time.January, 1, 0, 0, 0, 0, location)
	startTime, err := getTime(period.StartTime, periodType, anchor, location)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	endTimeStr := period.EndTime
	if endTimeStr == midnightEndTime {
		endTimeStr = endOfDayTime
	}
	endTime, err := getTime(endTimeStr, periodType, anchor, location)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return startTime, endTime, nil
}
