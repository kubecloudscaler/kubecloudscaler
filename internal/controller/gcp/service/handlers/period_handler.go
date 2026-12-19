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
	"errors"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/util/retry"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/gcp/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/shared"
	"github.com/kubecloudscaler/kubecloudscaler/internal/utils"
	gcpUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/resources"
)

const (
	// RequeueDelaySeconds is the delay in seconds before requeuing a run-once period.
	RequeueDelaySeconds = 5
)

// PeriodHandler validates and determines the current time period.
// This handler validates period configuration and sets the active period for scaling.
//
// Responsibilities:
//   - Validate period configuration
//   - Determine current active period
//   - Configure resource management settings
//   - Skip remaining handlers on a steady "noaction" period, unless finalizing or the previous
//     run left failures
//   - Handle run-once periods (requeue until period ends)
//
// Error Handling:
//   - Invalid period configuration: Critical error (stops chain)
//   - Run-once period: Set RequeueAfter and return nil (not an error)
type PeriodHandler struct {
	next service.Handler
}

// NewPeriodHandler creates a new period validation handler.
func NewPeriodHandler() service.Handler {
	return &PeriodHandler{}
}

// Execute implements the Handler interface.
// It validates periods and determines the current active period.
func (h *PeriodHandler) Execute(ctx *service.ReconciliationContext) error {
	scaler := ctx.Scaler

	// Configure resource management settings
	resourceConfig := resources.Config{
		GCP: &gcpUtils.Config{
			Client:            ctx.GCPClient,
			ProjectID:         scaler.Spec.Config.ProjectID,
			Region:            scaler.Spec.Config.Region,
			Names:             scaler.Spec.Resources.Names,
			LabelSelector:     scaler.Spec.Resources.LabelSelector,
			DefaultPeriodType: scaler.Spec.Config.DefaultPeriodType,
		},
	}

	// Convert []common.ScalerPeriod to []*common.ScalerPeriod for utils.SetActivePeriod
	periods := make([]*common.ScalerPeriod, len(scaler.Spec.Periods))
	for i := range scaler.Spec.Periods {
		periods[i] = &scaler.Spec.Periods[i]
	}

	// Capture previous period name before SetActivePeriod mutates the status in-place.
	// Same fix as the K8s controller: SetActivePeriod overwrites status.CurrentPeriod
	// immediately, so comparing scaler.Status.CurrentPeriod.Name after the call always
	// sees the new value, causing the noaction skip to fire on every transition.
	prevPeriodName := ""
	if scaler.Status.CurrentPeriod != nil {
		prevPeriodName = scaler.Status.CurrentPeriod.Name
	}
	prevFailed := utils.HasFailures(scaler.Status.CurrentPeriod)

	// Validate and determine the current time period
	period, err := utils.SetActivePeriod(
		ctx.Logger,
		periods,
		&scaler.Status,
		scaler.Spec.Config.RestoreOnDelete && ctx.ShouldFinalize,
	)
	if err != nil {
		// Handle run-once period - requeue until the period ends
		// During deletion (ShouldFinalize), never skip: StatusHandler must run to remove the finalizer.
		if errors.Is(err, utils.ErrRunOncePeriod) && !ctx.ShouldFinalize {
			requeueAfter := time.Until(period.EndTime.Add(RequeueDelaySeconds * time.Second))
			ctx.Logger.Info().Dur("requeue_after", requeueAfter).Msg("run-once period active, requeuing")
			ctx.RequeueAfter = requeueAfter
			ctx.SkipRemaining = true
			return nil
		}

		// Invalid period configuration - critical error. Best-effort persist of Comments and
		// Ready so the user sees why reconciliation failed: a CriticalError stops the chain
		// before StatusHandler runs, so without this the in-memory mutation would never
		// reach the cluster. Patch failure is only logged — the original validation error is
		// still surfaced to the controller.
		ctx.Logger.Error().Err(err).Msg("period validation failed")
		comments := ptr.To(err.Error())
		scaler.Status.Comments = comments
		if patchErr := patchStatusComments(ctx, comments); patchErr != nil {
			ctx.Logger.Warn().Err(patchErr).Msg("failed to persist status.comments")
		}
		return service.NewCriticalError(fmt.Errorf("period validation: %w", err))
	}

	resourceConfig.GCP.Period = period
	ctx.Period = period
	ctx.ResourceConfig = resourceConfig

	// Skip reconciliation only when the controller was already in "noaction" on the previous
	// cycle. If we just transitioned from an active period the scaling handler must still run
	// to restore resource state, and so must a retry of a restore that left failures.
	// During deletion (ShouldFinalize), never skip: StatusHandler must run to restore, hold, or remove the finalizer.
	if shouldSkipNoaction(ctx, prevPeriodName, prevFailed) {
		ctx.Logger.Debug().Str("period", periodPkg.NoactionPeriodName).Msg("no action period, skipping")
		ctx.SkipRemaining = true
		ctx.RequeueAfter = utils.ReconcileSuccessDuration
		return nil
	}

	ctx.Logger.Info().Str("period", period.Name).Str("type", string(period.Type)).Msg("active period set")
	if h.next != nil && !ctx.SkipRemaining {
		return h.next.Execute(ctx)
	}
	return nil
}

// shouldSkipNoaction reports whether the period is still "noaction" (steady state) and the previous
// run restored every resource. During deletion it is always false.
func shouldSkipNoaction(ctx *service.ReconciliationContext, prevPeriodName string, prevFailed bool) bool {
	if ctx.ShouldFinalize || prevFailed {
		return false
	}
	return prevPeriodName == periodPkg.NoactionPeriodName && ctx.Period.Name == periodPkg.NoactionPeriodName
}

// SetNext sets the next handler in the chain.
func (h *PeriodHandler) SetNext(next service.Handler) {
	h.next = next
}

// patchStatusComments persists status.comments, the Ready condition, and observedGeneration
// via a status-subresource patch with optimistic locking + retry on conflict. This is the
// period-invalid path (design 7.1): Ready=False/PeriodInvalid, observedGeneration from the
// generation this reconcile observed (ctx.Scaler.Generation, the Fetch-time read — PeriodHandler
// runs before any later Get, so this is also the generation at the time of this call).
// NotFound from the inner Get is treated as a no-op (the scaler was deleted between
// FetchHandler and here; there is nothing to patch).
func patchStatusComments(ctx *service.ReconciliationContext, comments *string) error {
	generation := ctx.Scaler.Generation

	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest := &kubecloudscalerv1alpha3.Gcp{}
		if err := ctx.Client.Get(ctx.Ctx, ctx.Request.NamespacedName, latest); err != nil {
			return err
		}
		patch := client.MergeFromWithOptions(latest.DeepCopy(), client.MergeFromWithOptimisticLock{})
		original := latest.Status.DeepCopy()

		latest.Status.Comments = comments
		shared.ApplyScalerReady(&latest.Status, generation, "", 0, 0, true)

		if shared.ScalerStatusEqual(*original, latest.Status) {
			return nil
		}
		return ctx.Client.Status().Patch(ctx.Ctx, latest, patch)
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
