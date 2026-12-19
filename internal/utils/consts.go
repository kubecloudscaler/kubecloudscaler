package utils

import "time"

const (
	ReconcileErrorDuration   = 10 * time.Minute
	ReconcileSuccessDuration = 1 * time.Minute
	// RestoreOnDeleteTimeout bounds how long a deleted scaler keeps its finalizer while its restore fails.
	RestoreOnDeleteTimeout = 10 * time.Minute
)
