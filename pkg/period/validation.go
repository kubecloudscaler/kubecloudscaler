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

	convertedPeriod := convertFixedToRecurring(period.Time.Fixed)
	periodType := PeriodFixedName
	if convertedPeriod == nil {
		convertedPeriod = period.Time.Recurring
		periodType = PeriodRecurringName
	}

	timeLocation := time.Local
	if convertedPeriod.Timezone != nil {
		var err error
		timeLocation, err = time.LoadLocation(ptr.Deref(convertedPeriod.Timezone, defaultTimezone))
		if err != nil {
			return fmt.Errorf("error loading timezone: %w", err)
		}
	}
	anchor := time.Date(2000, time.January, 1, 0, 0, 0, 0, timeLocation)
	startTime, err := getTime(convertedPeriod.StartTime, periodType, anchor, timeLocation)
	if err != nil {
		return err
	}
	endTimeStr := convertedPeriod.EndTime
	if endTimeStr == "00:00" {
		endTimeStr = "23:59"
	}
	endTime, err := getTime(endTimeStr, periodType, anchor, timeLocation)
	if err != nil {
		return err
	}
	endTime = endTime.Add(time.Second * EndTimeInclusiveSeconds)
	if startTime.After(endTime) {
		return ErrStartAfterEnd
	}

	if _, err := time.ParseDuration(ptr.Deref(convertedPeriod.GracePeriod, defaultGracePeriod)); err != nil {
		return fmt.Errorf("error parsing grace period: %w", err)
	}
	return nil
}
