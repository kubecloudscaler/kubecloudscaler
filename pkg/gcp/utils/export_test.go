package utils

import "time"

// SetOperationCheckIntervalForTest shortens the zone-operation polling interval and returns a restore func.
func SetOperationCheckIntervalForTest(d time.Duration) (restore func()) {
	prev := operationCheckInterval
	operationCheckInterval = d
	return func() { operationCheckInterval = prev }
}
