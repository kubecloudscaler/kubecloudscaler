/*
Copyright 2024.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package shared

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

const (
	// ConditionTypeReady is the only condition type written to K8s and Gcp scaler status.
	ConditionTypeReady = "Ready"

	// ReasonPeriodApplied is the Ready reason when an up or down period applied with no failures.
	ReasonPeriodApplied = "PeriodApplied"
	// ReasonNoAction is the Ready reason when the active period is "noaction" with no failures.
	ReasonNoAction = "NoAction"
	// ReasonScalingFailed is the Ready reason when at least one object failed to scale.
	ReasonScalingFailed = "ScalingFailed"
	// ReasonPeriodInvalid is the Ready reason when the period spec could not be evaluated.
	ReasonPeriodInvalid = "PeriodInvalid"

	// ReasonReconciled is the Flow Ready reason when processing succeeded and every owned
	// child is Ready=True, or there is no child.
	ReasonReconciled = "Reconciled"
	// ReasonChildrenNotReady is the Flow Ready reason when a child exists with no Ready
	// condition yet, or with Ready=Unknown.
	ReasonChildrenNotReady = "ChildrenNotReady"
	// ReasonChildScalingFailed is the Flow Ready reason when any owned child is Ready=False.
	ReasonChildScalingFailed = "ChildScalingFailed"
	// ReasonInvalidFlow is the Flow Ready reason when processing the Flow failed: spec
	// validation, period evaluation, or any other failure while creating its children
	// (including transient API errors). The message carries the actual cause.
	ReasonInvalidFlow = "InvalidFlow"

	// StaleGenerationRequeueAfter is the delay before retrying a status write that was
	// abandoned because the object moved to a newer generation. The generation-change event
	// normally re-enqueues sooner; this is only a safety net.
	StaleGenerationRequeueAfter = 5 * time.Second
)

// ErrStaleGeneration reports that a status write was abandoned because the stored object is
// at a newer metadata.generation than the one this reconcile observed. Publishing a status
// built from the older generation would be wrong, and the generation change already
// re-enqueues the object, so callers requeue and log at Info instead of retrying or
// reporting an error. It is deliberately not a 409 Conflict: retry.RetryOnConflict would burn
// every attempt on the same, unchanging generation. It is intentionally neither a
// CriticalError nor a RecoverableError: handlers consume it themselves (return nil with a
// short requeue) and never pass it up the chain.
var ErrStaleGeneration = errors.New("observed generation is stale")

// NewStaleGenerationError wraps ErrStaleGeneration with the observed and current
// generations.
func NewStaleGenerationError(observed, current int64) error {
	return fmt.Errorf("%w: observed generation %d, object is now at generation %d",
		ErrStaleGeneration, observed, current)
}

// ApplyScalerReady sets status.ObservedGeneration and the Ready condition from the outcome
// of a reconcile that evaluated its period:
//
//   - failed > 0: Ready=False, ScalingFailed.
//   - periodType == "noaction" and failed == 0: Ready=True, NoAction.
//   - otherwise (an "up" or "down" period applied with failed == 0): Ready=True, PeriodApplied.
//
// A scaler whose period spec could not be evaluated is reported through ApplyScalerInvalid
// instead.
//
// observedGeneration on the condition and on the status is the generation argument, the
// metadata.generation of the object that was reconciled. The message states the success and
// failure counts.
//
// ApplyScalerReady goes through meta.SetStatusCondition and never assigns
// LastTransitionTime itself, so lastTransitionTime only moves when the condition status
// changes.
func ApplyScalerReady(status *common.ScalerStatus, generation int64, periodType string, success, failed int) {
	status.ObservedGeneration = generation

	condStatus := metav1.ConditionTrue
	reason := ReasonPeriodApplied

	switch {
	case failed > 0:
		condStatus = metav1.ConditionFalse
		reason = ReasonScalingFailed
	case periodType == periodPkg.NoactionPeriodName:
		reason = ReasonNoAction
	}

	meta.SetStatusCondition(&status.Conditions, metav1.Condition{
		Type:               ConditionTypeReady,
		Status:             condStatus,
		ObservedGeneration: generation,
		Reason:             reason,
		Message:            fmt.Sprintf("%d succeeded, %d failed", success, failed),
	})
}

// ApplyScalerInvalid sets status.ObservedGeneration and Ready=False/PeriodInvalid for a
// scaler whose period spec could not be evaluated. message is the evaluation error text, so
// conditions[].message says what is wrong rather than reporting empty success/failure
// counts. It wins over any scaling outcome: an invalid period is reported invalid
// regardless of earlier results.
//
// Like ApplyScalerReady it goes through meta.SetStatusCondition, so lastTransitionTime only
// moves when the condition status changes.
func ApplyScalerInvalid(status *common.ScalerStatus, generation int64, message string) {
	status.ObservedGeneration = generation

	meta.SetStatusCondition(&status.Conditions, metav1.Condition{
		Type:               ConditionTypeReady,
		Status:             metav1.ConditionFalse,
		ObservedGeneration: generation,
		Reason:             ReasonPeriodInvalid,
		Message:            message,
	})
}

// StatusIsCurrent reports whether status already reflects generation: observedGeneration
// equals generation and a Ready condition exists. A steady-state skip (no status write) is
// only safe when this holds, otherwise the status would never catch up with a spec edit made
// while the scaler was idle, and a scaler that carries Ready=False/PeriodInvalid would keep
// that condition after its spec was fixed.
func StatusIsCurrent(status *common.ScalerStatus, generation int64) bool {
	return status.ObservedGeneration == generation &&
		meta.FindStatusCondition(status.Conditions, ConditionTypeReady) != nil
}

// PreservePeriodTransition sets next.LastTransitionTime, the "down since" style timestamp
// for the current period. It keeps previous.LastTransitionTime when type and name are both
// unchanged from previous, and sets it to now otherwise (including when previous is nil,
// i.e. the first reconcile that publishes a current period).
//
// This is distinct from the Ready condition's lastTransitionTime (set by
// ApplyScalerReady / meta.SetStatusCondition), which also moves when a failure appears or
// clears even though the period itself did not change.
func PreservePeriodTransition(previous, next *common.ScalerStatusPeriod, now metav1.Time) {
	if next == nil {
		return
	}

	if previous != nil && previous.Type == next.Type && previous.Name == next.Name {
		next.LastTransitionTime = previous.LastTransitionTime
		return
	}

	next.LastTransitionTime = &now
}

// ScalerObject is a scaler custom resource (*v1alpha3.K8s or *v1alpha3.Gcp) whose status is
// a common.ScalerStatus.
type ScalerObject interface {
	client.Object
	GetStatus() *common.ScalerStatus
}

// PatchScalerStatus fetches the scaler at key into a fresh newObj(), applies mutate to its
// status, and persists the result via a status-subresource merge patch with optimistic
// locking, re-fetching and retrying on 409 conflicts. The patch is skipped when mutate leaves
// the status semantically unchanged. When the stored object is at a newer metadata.generation
// than generation (the one this reconcile observed), the write is abandoned with
// ErrStaleGeneration: publishing a status built from the older spec would be wrong. Get
// errors, NotFound included, are returned unchanged.
func PatchScalerStatus[T ScalerObject](
	ctx context.Context,
	c client.Client,
	key client.ObjectKey,
	newObj func() T,
	generation int64,
	mutate func(status *common.ScalerStatus),
) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest := newObj()
		if err := c.Get(ctx, key, latest); err != nil {
			return err
		}
		if latest.GetGeneration() > generation {
			return NewStaleGenerationError(generation, latest.GetGeneration())
		}

		base, ok := latest.DeepCopyObject().(client.Object)
		if !ok {
			return fmt.Errorf("deep copy of %T is not a client.Object", latest)
		}
		patch := client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})
		status := latest.GetStatus()
		original := status.DeepCopy()

		mutate(status)

		if equality.Semantic.DeepEqual(*original, *status) {
			return nil
		}
		return c.Status().Patch(ctx, latest, patch)
	})
}

// SkipStaleGeneration reports whether err is ErrStaleGeneration and, if so, logs it at Info.
// Such a status write was abandoned because the spec changed during the reconcile; the
// generation change re-enqueues the object, so the caller treats it as a no-op.
func SkipStaleGeneration(logger *zerolog.Logger, err error) bool {
	if !errors.Is(err, ErrStaleGeneration) {
		return false
	}
	logger.Info().Err(err).Msg("scaler spec changed during reconcile, skipping status write")
	return true
}
