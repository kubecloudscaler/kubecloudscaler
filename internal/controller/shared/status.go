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
	"fmt"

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
	// condition yet.
	ReasonChildrenNotReady = "ChildrenNotReady"
	// ReasonChildScalingFailed is the Flow Ready reason when any owned child is Ready=False.
	ReasonChildScalingFailed = "ChildScalingFailed"
	// ReasonInvalidFlow is the Flow Ready reason when the Flow spec failed validation.
	ReasonInvalidFlow = "InvalidFlow"

	// noactionPeriodType is the domain period type for "no active period".
	noactionPeriodType = "noaction"
)

// ApplyScalerReady sets status.ObservedGeneration and the Ready condition from the outcome
// of the current reconcile, per the table in the design (kubecloudscaler status design,
// section 7.1):
//
//   - invalid: Ready=False, PeriodInvalid. This wins over the failure count: a scaler whose
//     period spec could not be evaluated is reported invalid regardless of failed/success.
//   - failed > 0: Ready=False, ScalingFailed.
//   - periodType == "noaction" and failed == 0: Ready=True, NoAction.
//   - otherwise (an "up" or "down" period applied with failed == 0): Ready=True, PeriodApplied.
//
// observedGeneration on the condition and on the status is the generation argument, the
// metadata.generation of the object that was reconciled. message states the success and
// failure counts.
//
// ApplyScalerReady goes through meta.SetStatusCondition and never assigns
// LastTransitionTime itself, so lastTransitionTime only moves when the condition status
// changes.
func ApplyScalerReady(status *common.ScalerStatus, generation int64, periodType string, failed int, success int, invalid bool) {
	status.ObservedGeneration = generation

	condStatus := metav1.ConditionTrue
	reason := ReasonPeriodApplied

	switch {
	case invalid:
		condStatus = metav1.ConditionFalse
		reason = ReasonPeriodInvalid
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
