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

package handlers

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/flow/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/shared"
	"github.com/kubecloudscaler/kubecloudscaler/internal/utils"
)

// flowChildLabel and resourceNameLabel are the labels ResourceCreatorService stamps on
// every K8s/Gcp child it creates (see resource_creator.go). flowChildLabel selects a
// Flow's children; resourceNameLabel is spec.resources.*.name (FlowResourceStatus.Name),
// distinct from the generated child CR name.
const (
	flowChildLabel    = "flow"
	resourceNameLabel = "resource"
)

var _ service.Handler = (*StatusHandler)(nil)

// StatusHandler is the last handler in the Flow chain. It lists the K8s and Gcp children
// labelled with this Flow's name, builds status.resources from their Ready condition and current period,
// evaluates status.currentPeriod as the parent window (spec.periods, without any
// per-resource delay), rolls all of that into the Ready condition via
// service.RollupFlowReady, and persists the result through the StatusUpdater service.
type StatusHandler struct {
	next          service.Handler
	statusUpdater service.StatusUpdater
}

// NewStatusHandler creates a new StatusHandler with the given StatusUpdater.
func NewStatusHandler(statusUpdater service.StatusUpdater) service.Handler {
	return &StatusHandler{statusUpdater: statusUpdater}
}

func (h *StatusHandler) Execute(ctx *service.FlowReconciliationContext) error {
	// generation is the generation this reconcile observed at Fetch time, not a later Get
	// inside UpdateFlowStatus's retry — same rule as the K8s/Gcp status handlers.
	generation := ctx.Flow.Generation
	processingFailed := ctx.ProcessingError != nil

	resources, listErr := childResourcesForStatus(ctx)
	if listErr != nil && !processingFailed {
		// Nothing worth publishing without the children: a Ready computed from stale rows
		// could flip the wrong way. The controller logs the error and requeues.
		return shared.NewRecoverableError(listErr)
	}

	currentPeriod, periodErr := flowPeriod(ctx)
	if periodErr != nil {
		ctx.Logger.Error().Err(periodErr).Msg("unable to evaluate flow period")
		processingFailed = true
		currentPeriod = nil
	}

	condition := readyCondition(ctx, resources, processingFailed, periodErr)

	desired := kubecloudscalerv1alpha3.FlowStatus{
		ObservedGeneration: generation,
		Conditions:         []metav1.Condition{condition},
		CurrentPeriod:      currentPeriod,
		Resources:          resources,
	}
	if err := h.statusUpdater.UpdateFlowStatus(ctx.Ctx, ctx.Flow, desired); err != nil {
		if errors.Is(err, shared.ErrStaleGeneration) {
			// The Flow's spec changed during this reconcile. The generation change already
			// re-enqueues it, so requeue shortly instead of reporting a failure.
			ctx.Logger.Info().Err(err).Msg("flow spec changed during reconcile, status write skipped")
			ctx.RequeueAfter = shared.StaleGenerationRequeueAfter
			return nil
		}
		return shared.NewRecoverableError(errors.Join(fmt.Errorf("update flow status: %w", err), listErr))
	}

	if listErr != nil {
		return shared.NewRecoverableError(listErr)
	}

	if periodErr != nil {
		// A period that cannot be evaluated is a spec problem: report it as critical so
		// metrics and logs agree with Ready=False/InvalidFlow. A spec fix re-enqueues the Flow.
		return shared.NewCriticalError(fmt.Errorf("evaluate flow period: %w", periodErr))
	}

	// Only arm the success cadence when processing actually succeeded. A recoverable
	// processing failure must fall through to the controller's error-requeue default
	// (ReconcileErrorDuration) rather than hot-loop every ReconcileSuccessDuration.
	if ctx.RequeueAfter == 0 && ctx.ProcessingError == nil {
		ctx.RequeueAfter = utils.ReconcileSuccessDuration
	}

	if h.next != nil && !ctx.SkipRemaining {
		return h.next.Execute(ctx)
	}
	return nil
}

// childResourcesForStatus lists the Flow's children for status.resources. When listing
// fails it returns the previous status.resources with the wrapped error, so a processing
// failure can still be published as InvalidFlow with its cause.
func childResourcesForStatus(ctx *service.FlowReconciliationContext) ([]kubecloudscalerv1alpha3.FlowResourceStatus, error) {
	resources, err := collectChildResourceStatuses(ctx)
	if err == nil {
		return resources, nil
	}
	err = fmt.Errorf("list flow children: %w", err)
	if ctx.ProcessingError != nil {
		ctx.Logger.Error().Err(err).Msg("unable to list flow children, keeping previous status.resources")
	}
	return ctx.Flow.Status.Resources, err
}

// readyCondition rolls the children and the processing outcome into the Ready condition.
// RollupFlowReady's message is a fixed, generic string for InvalidFlow so the function stays
// a pure (children, bool) -> Condition mapping. The message must name the failing step when
// there is one: the processing error when processing failed, otherwise the period
// evaluation error.
func readyCondition(
	ctx *service.FlowReconciliationContext,
	resources []kubecloudscalerv1alpha3.FlowResourceStatus,
	processingFailed bool,
	periodErr error,
) metav1.Condition {
	condition := service.RollupFlowReady(resources, processingFailed)
	switch {
	case ctx.ProcessingError != nil:
		condition.Message = ctx.ProcessingError.Error()
	case periodErr != nil:
		condition.Message = fmt.Sprintf("evaluate flow period: %v", periodErr)
	}
	return condition
}

func (h *StatusHandler) SetNext(next service.Handler) {
	h.next = next
}

// childStatusGetter is implemented by *kubecloudscalerv1alpha3.K8s and *.Gcp, letting
// collectChildResourceStatuses read either kind's status without a type switch per field.
type childStatusGetter interface {
	client.Object
	GetStatus() *common.ScalerStatus
}

// collectChildResourceStatuses lists the K8s and Gcp children of ctx.Flow (selected by
// the "flow" label ResourceCreatorService stamps on every child it creates) and builds one
// FlowResourceStatus per child. The result is sorted by Kind, then Name: the manager's cached
// client lists in map-iteration order, and an unstable order would defeat the equal-status
// skip and make the "failing: ..." message flap between reconciles.
func collectChildResourceStatuses(ctx *service.FlowReconciliationContext) ([]kubecloudscalerv1alpha3.FlowResourceStatus, error) {
	selector := client.MatchingLabels{flowChildLabel: ctx.Flow.Name}

	var k8sList kubecloudscalerv1alpha3.K8sList
	if err := ctx.Client.List(ctx.Ctx, &k8sList, selector); err != nil {
		return nil, fmt.Errorf("list K8s children: %w", err)
	}

	var gcpList kubecloudscalerv1alpha3.GcpList
	if err := ctx.Client.List(ctx.Ctx, &gcpList, selector); err != nil {
		return nil, fmt.Errorf("list Gcp children: %w", err)
	}

	resources := make([]kubecloudscalerv1alpha3.FlowResourceStatus, 0, len(k8sList.Items)+len(gcpList.Items))
	for i := range k8sList.Items {
		resources = append(resources, childResourceStatus(&k8sList.Items[i], "K8s"))
	}
	for i := range gcpList.Items {
		resources = append(resources, childResourceStatus(&gcpList.Items[i], "Gcp"))
	}

	slices.SortStableFunc(resources, func(a, b kubecloudscalerv1alpha3.FlowResourceStatus) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name))
	})

	return resources, nil
}

// childResourceStatus builds one FlowResourceStatus row from a child's labels and status.
// Ready is left at its zero value ("") when the child has no Ready condition yet.
func childResourceStatus(obj childStatusGetter, kind string) kubecloudscalerv1alpha3.FlowResourceStatus {
	status := obj.GetStatus()

	row := kubecloudscalerv1alpha3.FlowResourceStatus{
		Name: obj.GetLabels()[resourceNameLabel],
		Kind: kind,
	}

	if status.CurrentPeriod != nil {
		row.PeriodType = status.CurrentPeriod.Type
		row.PeriodName = status.CurrentPeriod.Name
		row.SuccessCount = int32(len(status.CurrentPeriod.Successful)) //nolint:gosec // per-scaler result count, far below MaxInt32
		row.FailedCount = int32(len(status.CurrentPeriod.Failed))      //nolint:gosec // per-scaler result count, far below MaxInt32
	}

	if ready := meta.FindStatusCondition(status.Conditions, shared.ConditionTypeReady); ready != nil {
		row.Ready = ready.Status
	}

	return row
}

// flowPeriod evaluates the Flow's own spec.periods — the parent window, before any
// per-resource start/end delay — the same way utils.SetActivePeriod evaluates a scaler's
// periods. A fresh, throwaway common.ScalerStatus is passed in only so SetActivePeriod has
// somewhere to write; only the resulting active period's Type/Name is kept.
func flowPeriod(ctx *service.FlowReconciliationContext) (*kubecloudscalerv1alpha3.FlowPeriodStatus, error) {
	specPeriods := ctx.Flow.Spec.Periods
	periods := make([]*common.ScalerPeriod, len(specPeriods))
	for i := range specPeriods {
		periods[i] = &specPeriods[i]
	}

	var scratch common.ScalerStatus
	onPeriod, err := utils.SetActivePeriod(ctx.Logger, periods, &scratch, false)
	if err != nil {
		return nil, err
	}

	return &kubecloudscalerv1alpha3.FlowPeriodStatus{
		Name: onPeriod.Name,
		Type: string(onPeriod.Type),
	}, nil
}
