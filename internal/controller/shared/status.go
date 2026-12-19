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
	"errors"
	"fmt"
	"time"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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

	// noactionPeriodType is the domain period type for "no active period".
	noactionPeriodType = "noaction"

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
	case periodType == noactionPeriodType:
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

// ScalerStatusEqual reports whether a and b are semantically equal, so callers can skip the
// status patch when the desired status is unchanged from the current one.
func ScalerStatusEqual(a, b common.ScalerStatus) bool {
	return equality.Semantic.DeepEqual(a, b)
}
