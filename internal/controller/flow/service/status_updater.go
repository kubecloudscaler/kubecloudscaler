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

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/rs/zerolog"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/shared"
)

// legacyProcessedConditionType is the condition type Flow.status published before Ready
// replaced it. Ready is the only condition type a Flow carries, so UpdateFlowStatus actively
// removes Processed: a Flow reconciled before the upgrade self-heals to a conditions list
// containing only Ready, instead of carrying both forever.
const legacyProcessedConditionType = "Processed"

// StatusUpdaterService handles updating flow status
type StatusUpdaterService struct {
	client client.Client
	logger *zerolog.Logger
}

// NewStatusUpdaterService creates a new StatusUpdaterService
func NewStatusUpdaterService(client client.Client, logger *zerolog.Logger) *StatusUpdaterService {
	return &StatusUpdaterService{
		client: client,
		logger: logger,
	}
}

// UpdateFlowStatus persists the status built by the status handler: observedGeneration, the
// Ready condition, currentPeriod, and resources. generation is the generation observed at
// the start of this reconcile (never a later Get inside the retry below — same rule as the
// K8s/Gcp status handlers). When the stored Flow is already at a newer generation the write is
// abandoned and shared.ErrStaleGeneration is returned; the generation change re-enqueues the
// Flow, so callers requeue instead of reporting a failure.
//
// Write hygiene (shared by the K8s, Gcp, and Flow status handlers):
//   - condition is set through meta.SetStatusCondition, so lastTransitionTime only moves
//     when the condition status changes. UpdateFlowStatus never assigns it itself.
//   - the legacy "Processed" condition type is removed so Ready is the only type a Flow
//     carries going forward.
//   - the status patch is skipped when the desired status is semantically equal to the
//     stored one.
//   - persistence is an optimistic-locked merge patch with conflict retry, scoped to the
//     status subresource.
func (s *StatusUpdaterService) UpdateFlowStatus(
	ctx context.Context,
	flow *kubecloudscalerv1alpha3.Flow,
	generation int64,
	condition metav1.Condition,
	currentPeriod *kubecloudscalerv1alpha3.FlowPeriodStatus,
	resources []kubecloudscalerv1alpha3.FlowResourceStatus,
) error {
	flowKey := client.ObjectKeyFromObject(flow)
	condition.ObservedGeneration = generation
	patched := false

	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest := &kubecloudscalerv1alpha3.Flow{}
		if err := s.client.Get(ctx, flowKey, latest); err != nil {
			return err
		}

		if latest.Generation > generation {
			// The spec changed after this reconcile started. Publishing a status built
			// from the generation we observed would be stale; give up instead of retrying.
			return shared.NewStaleGenerationError(generation, latest.Generation)
		}

		patch := client.MergeFromWithOptions(latest.DeepCopy(), client.MergeFromWithOptimisticLock{})
		original := latest.Status.DeepCopy()

		latest.Status.ObservedGeneration = generation
		latest.Status.CurrentPeriod = currentPeriod
		latest.Status.Resources = resources
		meta.RemoveStatusCondition(&latest.Status.Conditions, legacyProcessedConditionType)
		meta.SetStatusCondition(&latest.Status.Conditions, condition)

		if flowStatusEqual(*original, latest.Status) {
			return nil
		}

		if err := s.client.Status().Patch(ctx, latest, patch); err != nil {
			return err
		}
		patched = true
		return nil
	})
	if err != nil {
		if errors.Is(err, shared.ErrStaleGeneration) {
			s.logger.Debug().Err(err).Str("name", flow.Name).Msg("flow spec changed during reconcile, skipping status write")
			return err
		}
		if apierrors.IsNotFound(err) {
			// Flow was deleted mid-reconcile — nothing to update.
			s.logger.Debug().Msg("flow vanished before status could be updated, skipping")
			return nil
		}
		s.logger.Error().Err(err).Msg("unable to update flow status")
		return err
	}

	if patched {
		s.logger.Info().
			Str("name", flow.Name).
			Str("condition", condition.Type).
			Str("status", string(condition.Status)).
			Str("reason", condition.Reason).
			Msg("flow status updated")
	}

	return nil
}

// flowStatusEqual reports whether a and b are semantically equal, so UpdateFlowStatus can
// skip the status patch when the desired status is unchanged from the current one.
func flowStatusEqual(a, b kubecloudscalerv1alpha3.FlowStatus) bool {
	return apiequality.Semantic.DeepEqual(a, b)
}

// RollupFlowReady computes the Flow Ready condition from its owned children and whether
// Flow-level processing (validation, resource mapping, child creation) failed this
// reconcile. Reasons are exactly these four:
//
//   - Reconciled: processing succeeded and every child is Ready=True, or there are no
//     children.
//   - ChildrenNotReady: a child exists with no Ready condition yet (empty status).
//   - ChildScalingFailed: any child is Ready=False. Checked before ChildrenNotReady so a
//     definite failure is never masked by an unrelated child that simply hasn't reported
//     yet.
//   - InvalidFlow: processing the Flow failed this reconcile (spec validation, period
//     evaluation, or any other processing failure, including transient API errors while
//     creating children). Wins over every child state: a Flow that could not be processed is
//     reported InvalidFlow regardless of what its (possibly stale) children say. The message
//     here is generic; callers overwrite it with the actual cause.
//
// ObservedGeneration is left zero; the caller (UpdateFlowStatus) sets it from the
// generation observed at the start of the reconcile. RollupFlowReady never assigns
// LastTransitionTime — meta.SetStatusCondition (inside UpdateFlowStatus) derives it, so it
// only moves when the condition status changes.
func RollupFlowReady(children []kubecloudscalerv1alpha3.FlowResourceStatus, processingFailed bool) metav1.Condition {
	if processingFailed {
		return metav1.Condition{
			Type:    shared.ConditionTypeReady,
			Status:  metav1.ConditionFalse,
			Reason:  shared.ReasonInvalidFlow,
			Message: "flow processing failed",
		}
	}

	var failedNames []string
	notReadyCount := 0
	for _, child := range children {
		switch child.Ready {
		case metav1.ConditionFalse:
			failedNames = append(failedNames, child.Name)
		case metav1.ConditionTrue:
			// nothing to report
		default:
			// metav1.ConditionUnknown or "" (no Ready condition reported yet)
			notReadyCount++
		}
	}

	if len(failedNames) > 0 {
		return metav1.Condition{
			Type:    shared.ConditionTypeReady,
			Status:  metav1.ConditionFalse,
			Reason:  shared.ReasonChildScalingFailed,
			Message: fmt.Sprintf("failing: %s", strings.Join(failedNames, ", ")),
		}
	}

	if notReadyCount > 0 {
		return metav1.Condition{
			Type:    shared.ConditionTypeReady,
			Status:  metav1.ConditionUnknown,
			Reason:  shared.ReasonChildrenNotReady,
			Message: fmt.Sprintf("%d of %d children have not reported Ready yet", notReadyCount, len(children)),
		}
	}

	return metav1.Condition{
		Type:    shared.ConditionTypeReady,
		Status:  metav1.ConditionTrue,
		Reason:  shared.ReasonReconciled,
		Message: fmt.Sprintf("%d children ready", len(children)),
	}
}
