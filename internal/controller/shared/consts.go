package shared

import "time"

const (
	// ScalerFinalizer is the finalizer name shared by K8s and GCP scaler resources.
	ScalerFinalizer = "kubecloudscaler.cloud/finalizer"

	// TransientRequeueAfter is the default requeue duration for transient errors in handlers.
	TransientRequeueAfter = 30 * time.Second

	// RunOnceRequeueDelay is added to a run-once period's end time to compute its requeue.
	RunOnceRequeueDelay = 5 * time.Second

	// MinRequeueAfter is the minimum requeue delay applied when the computed value is
	// non-positive (e.g. a run-once period that has already ended). Prevents hot-looping on
	// immediate requeue, and a non-positive RequeueAfter would not requeue at all.
	MinRequeueAfter = 30 * time.Second
)
