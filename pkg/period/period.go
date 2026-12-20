// Package period provides period management functionality for the kubecloudscaler project.
package period

import (
	"crypto/sha1" //nolint:gosec // SHA1 is used for hash generation, not cryptographic security
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	// Embed the IANA timezone database as a fallback so LoadLocation works without host
	// zoneinfo (static image). Imported here because this package owns all timezone parsing.
	_ "time/tzdata"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	"k8s.io/utils/ptr"
)

const (
	// SundayIndex represents Sunday in the week days slice (index 7).
	SundayIndex = 7
	// RecurringEndExclusiveOffsetSeconds advances a recurring HH:MM end to the next minute so the
	// whole end minute stays inside the half-open window [start, next minute).
	RecurringEndExclusiveOffsetSeconds = 60
	// EndTimeInclusiveSeconds is kept for backward compatibility.
	//
	// Deprecated: use RecurringEndExclusiveOffsetSeconds.
	EndTimeInclusiveSeconds = RecurringEndExclusiveOffsetSeconds
	midnightEndTime         = "00:00"
	endOfDayTime            = "23:59"
)

// New creates a new Period from the given ScalerPeriod configuration using the system clock.
func New(period *common.ScalerPeriod) (*Period, error) {
	return NewWithClock(period, SystemClock{})
}

// NewWithClock creates a new Period using the provided clock for time evaluation.
func NewWithClock(period *common.ScalerPeriod, clock Clock) (*Period, error) {
	var err error

	curPeriod := &Period{
		IsActive: false,
		Type:     period.Type,
		Name:     period.Name,
	}

	// First check for a fixed period by converting it to a recurring-shaped spec.
	convertedPeriod := convertFixedToRecurring(period.Time.Fixed)
	periodType := PeriodFixedName

	if convertedPeriod == nil {
		convertedPeriod = period.Time.Recurring
		periodType = PeriodRecurringName
	}

	curPeriod.MinReplicas = ptr.Deref(period.MinReplicas, int32(1))
	curPeriod.MaxReplicas = ptr.Deref(period.MaxReplicas, curPeriod.MinReplicas)

	if curPeriod.MinReplicas > curPeriod.MaxReplicas {
		return nil, ErrMinReplicasGreaterThanMax
	}

	curPeriod.IsActive, curPeriod.StartTime, curPeriod.EndTime, curPeriod.Once, err = isPeriodActive(
		periodType,
		convertedPeriod,
		clock,
	)
	if err != nil {
		return nil, err
	}

	curPeriod.GracePeriod, err = time.ParseDuration(ptr.Deref(convertedPeriod.GracePeriod, defaultGracePeriod))
	if err != nil {
		return nil, fmt.Errorf("error parsing grace period: %w", err)
	}

	curPeriod.Spec = convertedPeriod
	curPeriod.OriginalTime = period.Time

	periodData, err := json.Marshal(period)
	if err != nil {
		return nil, fmt.Errorf("error marshalling period: %w", err)
	}

	curPeriod.Hash = fmt.Sprintf("%x", sha1.Sum(periodData)) //nolint:gosec // SHA1 is used for hash generation, not cryptographic security

	return curPeriod, nil
}

func isDay(day common.DayOfWeek, localTime *time.Time) (bool, error) {
	if day == common.DayAll {
		return true, nil
	}

	localDay := int(localTime.Weekday())
	dayStr := string(day)
	sanitizedDay := strings.ToLower(dayStr)

	// Reject day strings shorter than minDayLength to avoid panic on sanitizedDay[:3]
	if len(dayStr) < dayStringLength {
		return false, fmt.Errorf("%w: %s", ErrBadDay, dayStr)
	}

	// check if the day is valid — shorten the day value to 3 chars, lowered
	indexedDay := slices.Index(weekDays, sanitizedDay[:dayStringLength])

	switch indexedDay {
	case -1:
		return false, fmt.Errorf("%w: %s", ErrBadDay, day)
	case SundayIndex:
		indexedDay = localDay
	}

	// are we in the right day?
	return indexedDay == localDay, nil
}

func getTime(period, periodType string, now time.Time, timeLocation *time.Location) (time.Time, error) {
	var (
		outTime time.Time
		err     error
	)

	switch periodType {
	case PeriodRecurringName:
		timeOnly, err := time.ParseInLocation(time.TimeOnly, period+":00", timeLocation)
		if err != nil {
			return time.Time{}, ErrRecurringTimeFormat
		}

		outTime = time.Date(
			now.Year(),
			now.Month(),
			now.Day(),
			timeOnly.Hour(),
			timeOnly.Minute(),
			0,
			0,
			timeLocation,
		)
	case PeriodFixedName:
		outTime, err = time.ParseInLocation(time.DateTime, period, timeLocation)
		if err != nil {
			return time.Time{}, ErrFixedTimeFormat
		}
	default:
		return time.Time{}, fmt.Errorf("%w: %s", ErrUnknownPeriodType, periodType)
	}

	return outTime, nil
}

func isPeriodActive(
	periodType string,
	period *common.RecurringPeriod,
	clock Clock,
) (bool, time.Time, time.Time, *bool, error) {
	var (
		err error
	)

	onDay := false
	timeLocation := time.Local

	if period.Timezone != nil {
		timeLocation, err = time.LoadLocation(ptr.Deref(period.Timezone, defaultTimezone))
		if err != nil {
			return false, time.Time{}, time.Time{}, nil, fmt.Errorf("error loading timezone: %w", err)
		}
	}

	localTime := clock.Now().In(timeLocation)

	for _, day := range period.Days {
		var onDayErr error
		// check if we are in the right day
		onDay, onDayErr = isDay(day, &localTime)
		if onDayErr != nil {
			return false, time.Time{}, time.Time{}, nil, onDayErr
		}

		if onDay {
			break
		}
	}

	if !onDay {
		return onDay, time.Time{}, time.Time{}, nil, nil
	}

	startTime, endTime, err := periodBounds(period, periodType, localTime, timeLocation)
	if err != nil {
		return false, time.Time{}, time.Time{}, nil, err
	}

	isActive := isWithinBounds(periodType, localTime, startTime, endTime)
	if ptr.Deref(period.Reverse, false) {
		isActive = !isActive
	}

	return isActive, startTime, endTime, period.Once, nil
}

// periodBounds resolves the start and end of the period on the day of anchor.
// Recurring ends are moved to the next minute, so the returned end is exclusive.
//
// Midnight-crossing periods (e.g. startTime="22:00", endTime="07:00") are intentionally
// NOT supported for recurring periods: both times are anchored to the same calendar day,
// so an endTime earlier than startTime is treated as an invalid configuration.
// To achieve a similar effect, use reverse: true on a daytime period instead.
// Example: startTime="07:00" endTime="22:00" reverse=true is equivalent to 22:00→07:00.
func periodBounds(
	period *common.RecurringPeriod,
	periodType string,
	anchor time.Time,
	location *time.Location,
) (time.Time, time.Time, error) {
	startTime, err := getTime(period.StartTime, periodType, anchor, location)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}

	endTimeStr := period.EndTime
	if endTimeStr == midnightEndTime {
		// if the end time is 00:00, it means the period ends at the end of the day
		endTimeStr = endOfDayTime
	}
	endTime, err := getTime(endTimeStr, periodType, anchor, location)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}

	if startTime.Equal(endTime) && period.EndTime != midnightEndTime {
		return time.Time{}, time.Time{}, ErrZeroPeriodDuration
	}
	if periodType == PeriodRecurringName {
		endTime = endTime.Add(time.Second * RecurringEndExclusiveOffsetSeconds)
	}
	if startTime.After(endTime) {
		return time.Time{}, time.Time{}, ErrStartAfterEnd
	}
	return startTime, endTime, nil
}

// isWithinBounds reports whether localTime falls inside the period bounds.
// Recurring HH:MM bounds are inclusive at start and exclusive at the next minute.
// Fixed bounds are exclusive at both ends.
func isWithinBounds(periodType string, localTime, startTime, endTime time.Time) bool {
	if periodType == PeriodRecurringName {
		return !localTime.Before(startTime) && localTime.Before(endTime)
	}
	return localTime.After(startTime) && localTime.Before(endTime)
}

func convertFixedToRecurring(fixed *common.FixedPeriod) *common.RecurringPeriod {
	if fixed == nil {
		return nil
	}

	return &common.RecurringPeriod{
		Days:        []common.DayOfWeek{common.DayAll},
		StartTime:   fixed.StartTime,
		EndTime:     fixed.EndTime,
		Timezone:    fixed.Timezone,
		Once:        fixed.Once,
		GracePeriod: fixed.GracePeriod,
	}
}
