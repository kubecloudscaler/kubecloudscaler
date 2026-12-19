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
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/util/retry"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/k8s/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/shared"
	"github.com/kubecloudscaler/kubecloudscaler/internal/utils"
	k8sUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/resources"
)

// RequeueDelaySeconds is the delay in seconds before requeuing a run-once period.
const RequeueDelaySeconds = 5

// MinRequeueAfter is the minimum requeue delay applied when the computed value is non-positive
// (e.g. a run-once period that has already ended). Prevents hot-looping on immediate requeue.
const MinRequeueAfter = 30 * time.Second

// PeriodHandler is a handler that validates and determines the current time period for scaling operations.
type PeriodHandler struct {
	next service.Handler
}

// NewPeriodHandler creates a new period validation handler.
func NewPeriodHandler() service.Handler {
	return &PeriodHandler{}
}

// Execute validates and determines the current time period and adds it to the reconciliation context.
//
// Behavior:
//   - Configures resource management settings
//   - Validates time periods and determines current period
//   - If run-once period (and not finalizing): Sets RequeueAfter, stops chain. When status.observedGeneration
//     or the Ready condition is stale, a status-only refresh is written first
//   - If "noaction" period matches current status, the previous run had no failures, status.observedGeneration
//     equals metadata.generation and Ready exists (and not finalizing): Sets SkipRemaining, stops chain.
//     Otherwise the chain continues so status catches up
//   - During deletion (ShouldFinalize), never skips: StatusHandler must run to restore, hold, or remove the finalizer
func (h *PeriodHandler) Execute(ctx *service.ReconciliationContext) error {
	h.configureResourceSettings(ctx)

	prevPeriodType := previousPeriodType(ctx.Scaler.Status.CurrentPeriod)
	prevFailed := utils.HasFailures(ctx.Scaler.Status.CurrentPeriod)

	period, err := h.resolveActivePeriod(ctx)
	if err != nil {
		return err
	}
	ctx.Period = period
	ctx.ResourceConfig.K8s.Period = period

	if h.shouldSkipNoaction(ctx, prevPeriodType, prevFailed) {
		ctx.Logger.Debug().Str("period", periodPkg.NoactionPeriodName).Msg("no action period, skipping")
		ctx.SkipRemaining = true
		if ctx.RequeueAfter == 0 {
			ctx.RequeueAfter = utils.ReconcileSuccessDuration
		}
		return nil
	}

	ctx.Logger.Info().Str("period", ctx.Period.Name).Str("type", string(ctx.Period.Type)).Msg("active period set")

	if h.next != nil && !ctx.SkipRemaining {
		return h.next.Execute(ctx)
	}
	return nil
}

func (h *PeriodHandler) configureResourceSettings(ctx *service.ReconciliationContext) {
	ctx.ResourceConfig = resources.Config{
		K8s: &k8sUtils.Config{
			Client:                       ctx.K8sClient,
			DynamicClient:                ctx.DynamicClient,
			Names:                        ctx.Scaler.Spec.Resources.Names,
			Namespaces:                   ctx.Scaler.Spec.Config.Namespaces,
			ExcludeNamespaces:            ctx.Scaler.Spec.Config.ExcludeNamespaces,
			LabelSelector:                ctx.Scaler.Spec.Resources.LabelSelector,
			ForceExcludeSystemNamespaces: ctx.Scaler.Spec.Config.ForceExcludeSystemNamespaces,
		},
	}
}

// previousPeriodType returns the Type of the last observed period. Using Type (not Name)
// avoids false matches when a user creates a custom period literally named "noaction".
func previousPeriodType(cp *common.ScalerStatusPeriod) string {
	if cp != nil {
		return cp.Type
	}
	return ""
}

// resolveActivePeriod determines the active period, handling the run-once early exit
// unless the resource is being deleted (ShouldFinalize).
func (h *PeriodHandler) resolveActivePeriod(ctx *service.ReconciliationContext) (*periodPkg.Period, error) {
	periods := make([]*common.ScalerPeriod, len(ctx.Scaler.Spec.Periods))
	for i := range ctx.Scaler.Spec.Periods {
		periods[i] = &ctx.Scaler.Spec.Periods[i]
	}

	period, err := utils.SetActivePeriod(
		ctx.Logger,
		periods,
		&ctx.Scaler.Status,
		ctx.Scaler.Spec.Config.RestoreOnDelete && ctx.ShouldFinalize,
	)
	if err != nil {
		if errors.Is(err, utils.ErrRunOncePeriod) && !ctx.ShouldFinalize {
			h.handleRunOnce(ctx, period)
			return period, nil
		}

		ctx.Logger.Error().Err(err).Msg("unable to validate period")
		comments := ptr.To(err.Error())
		ctx.Scaler.Status.Comments = comments
		// Best-effort persist of Comments, Ready and observedGeneration so the user sees why
		// reconciliation failed. A CriticalError stops the chain before StatusHandler runs, so
		// without this the in-memory mutation would never reach the cluster. Patch failure is
		// only logged — the original validation error is still surfaced to the controller,
		// whose backoff retries the reconcile.
		if patchErr := patchPeriodInvalidStatus(ctx, comments); patchErr != nil {
			ctx.Logger.Error().Err(patchErr).Msg("failed to persist period-invalid status")
		}
		return nil, service.NewCriticalError(err)
	}
	return period, nil
}

// handleRunOnce stops the chain for a run-once period that was already applied and requeues
// at period end. A failed status refresh is retried soon instead, since period end can be
// hours away.
func (h *PeriodHandler) handleRunOnce(ctx *service.ReconciliationContext, period *periodPkg.Period) {
	ctx.Logger.Info().Msg("run-once period detected, requeuing until period ends")
	if refreshErr := h.refreshRunOnceStatus(ctx, period); refreshErr != nil {
		ctx.Logger.Error().Err(refreshErr).Msg("failed to refresh status for run-once period")
		if ctx.RequeueAfter == 0 {
			ctx.RequeueAfter = shared.TransientRequeueAfter
		}
	}
	if ctx.RequeueAfter == 0 {
		d := time.Until(period.EndTime.Add(RequeueDelaySeconds * time.Second))
		if d <= 0 {
			// Period already ended — avoid an immediate-requeue hot loop.
			d = MinRequeueAfter
		}
		ctx.RequeueAfter = d
	}
	ctx.SkipRemaining = true
}

// refreshRunOnceStatus writes a status-only refresh for a run-once period that was already
// applied, when status.observedGeneration or the Ready condition is stale (the spec was
// edited since, or the scaler predates Ready). The run-once early exit never reaches
// StatusHandler, so without this the status would stay behind until the period ends. The
// persisted success/failure results are kept: the period is not scaled again, only
// observedGeneration, Ready and comments are refreshed. A failure is returned so the caller
// can requeue the refresh soon instead of at period end.
func (h *PeriodHandler) refreshRunOnceStatus(ctx *service.ReconciliationContext, period *periodPkg.Period) error {
	if shared.StatusIsCurrent(&ctx.Scaler.Status, ctx.Scaler.Generation) {
		return nil
	}

	generation := ctx.Scaler.Generation
	return patchScalerStatus(ctx, func(status *common.ScalerStatus) {
		success, failed := 0, 0
		if status.CurrentPeriod != nil {
			success = len(status.CurrentPeriod.Successful)
			failed = len(status.CurrentPeriod.Failed)
		}
		status.Comments = ptr.To("time period processed")
		shared.ApplyScalerReady(status, generation, string(period.Type), success, failed)
	})
}

// patchPeriodInvalidStatus persists status.comments, the Ready condition, and
// observedGeneration for a period that could not be evaluated: Ready=False/PeriodInvalid,
// with comments (the evaluation error text) as the condition message and
// observedGeneration from the generation this reconcile observed (ctx.Scaler.Generation, the
// Fetch-time read).
func patchPeriodInvalidStatus(ctx *service.ReconciliationContext, comments *string) error {
	generation := ctx.Scaler.Generation

	return patchScalerStatus(ctx, func(status *common.ScalerStatus) {
		status.Comments = comments
		shared.ApplyScalerInvalid(status, generation, ptr.Deref(comments, ""))
	})
}

// patchScalerStatus applies mutate to a freshly fetched scaler and persists the result via a
// status-subresource patch with optimistic locking + retry on conflict. The patch is skipped
// when mutate leaves the status semantically unchanged. Two outcomes are treated as a no-op:
// NotFound from the inner Get (the scaler was deleted between FetchHandler and here; there is
// nothing to patch), and a stored generation newer than the one this reconcile observed (the
// spec changed concurrently; the generation change re-enqueues the object, and writing now
// would publish a status built from the older spec), same guard as persistStatus.
func patchScalerStatus(ctx *service.ReconciliationContext, mutate func(status *common.ScalerStatus)) error {
	generation := ctx.Scaler.Generation
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest := &kubecloudscalerv1alpha3.K8s{}
		if err := ctx.Client.Get(ctx.Ctx, ctx.Request.NamespacedName, latest); err != nil {
			return err
		}
		if latest.Generation > generation {
			return shared.NewStaleGenerationError(generation, latest.Generation)
		}
		patch := client.MergeFromWithOptions(latest.DeepCopy(), client.MergeFromWithOptimisticLock{})
		original := latest.Status.DeepCopy()

		mutate(&latest.Status)

		if shared.ScalerStatusEqual(*original, latest.Status) {
			return nil
		}
		return ctx.Client.Status().Patch(ctx.Ctx, latest, patch)
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if errors.Is(err, shared.ErrStaleGeneration) {
		ctx.Logger.Info().Err(err).Msg("scaler spec changed during reconcile, skipping status write")
		return nil
	}
	return err
}

// shouldSkipNoaction returns true when we can safely skip the rest of the chain because the
// scaler is in a true "noaction" steady state: the previous and current period types are both
// noaction, the previous run restored every resource, status.observedGeneration equals
// metadata.generation, and a Ready condition already exists. Otherwise the chain continues:
// a restore that left failures is retried, an idle scaler edited since its last write must
// publish the new generation, and a scaler reporting Ready=False/PeriodInvalid must flip once
// its spec is fixed. During deletion this must always return false so that the scaling handler
// restores and StatusHandler can hold or remove the finalizer.
// Comparison is on Type rather than Name so a user-defined period literally named
// "noaction" is not mistaken for the system fallback.
func (h *PeriodHandler) shouldSkipNoaction(ctx *service.ReconciliationContext, prevPeriodType string, prevFailed bool) bool {
	if ctx.ShouldFinalize || prevFailed {
		return false
	}
	return prevPeriodType == periodPkg.NoactionPeriodName &&
		string(ctx.Period.Type) == periodPkg.NoactionPeriodName &&
		shared.StatusIsCurrent(&ctx.Scaler.Status, ctx.Scaler.Generation)
}

// SetNext establishes the next handler in the chain.
func (h *PeriodHandler) SetNext(next service.Handler) {
	h.next = next
}
