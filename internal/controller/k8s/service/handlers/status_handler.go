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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/k8s/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/shared"
	"github.com/kubecloudscaler/kubecloudscaler/internal/utils"
)

// StatusHandler is a handler that updates the scaler status with operation results.
// This is typically the last handler in the chain.
type StatusHandler struct {
	next service.Handler
}

// NewStatusHandler creates a new StatusHandler.
func NewStatusHandler() service.Handler {
	return &StatusHandler{}
}

// Execute updates the scaler status and performs finalizer cleanup if needed.
//
// Behavior:
//   - If ShouldFinalize and a restoreOnDelete restore failed within RestoreOnDeleteTimeout:
//     keeps the finalizer, records the failures in status, requeues
//   - If ShouldFinalize otherwise: Removes finalizer, returns without requeue
//   - Otherwise: Updates status with success/failure results, sets requeue
func (h *StatusHandler) Execute(ctx *service.ReconciliationContext) error {
	// Handle finalizer cleanup if the object is being deleted
	if ctx.ShouldFinalize {
		return h.finalize(ctx)
	}

	if err := persistStatus(ctx, "time period processed"); err != nil {
		if errors.Is(err, shared.ErrStaleGeneration) {
			ctx.Logger.Info().Err(err).Msg("scaler spec changed during reconcile, skipping status write")
			ctx.RequeueAfter = shared.StaleGenerationRequeueAfter
			return nil
		}
		if apierrors.IsNotFound(err) {
			// Scaler was deleted mid-reconcile — nothing to update.
			ctx.Logger.Debug().Msg("scaler vanished before status could be updated, skipping")
			return nil
		}
		ctx.Logger.Error().Err(err).Msg("unable to update scaler status")
		ctx.RequeueAfter = utils.ReconcileErrorDuration
		return service.NewRecoverableError(err)
	}

	// Single summary log per successful reconciliation (period + counts)
	logEvent := ctx.Logger.Info().
		Str("name", ctx.Scaler.Name).
		Int("success", len(ctx.SuccessResults)).
		Int("failed", len(ctx.FailedResults))
	if ctx.Period != nil {
		logEvent = logEvent.Str("period", ctx.Period.Name)
	}
	logEvent.Msg("reconciled")

	// Set requeue for the next reconciliation cycle
	if ctx.RequeueAfter == 0 {
		ctx.RequeueAfter = utils.ReconcileSuccessDuration
	}

	// Call next handler in chain (if any)
	if h.next != nil && !ctx.SkipRemaining {
		return h.next.Execute(ctx)
	}
	return nil
}

// SetNext establishes the next handler in the chain.
func (h *StatusHandler) SetNext(next service.Handler) {
	h.next = next
}

// finalize holds the finalizer while a restoreOnDelete restore fails within its deadline,
// and removes it otherwise.
func (h *StatusHandler) finalize(ctx *service.ReconciliationContext) error {
	if utils.HoldFinalizerForRestore(ctx.Scaler.Spec.Config.RestoreOnDelete, ctx.FailedResults, ctx.Scaler.DeletionTimestamp, time.Now()) {
		return h.holdFinalizer(ctx)
	}
	if ctx.Scaler.Spec.Config.RestoreOnDelete && len(ctx.FailedResults) > 0 {
		ctx.Logger.Error().
			Interface("failed", ctx.FailedResults).
			Time("deadline", utils.RestoreOnDeleteDeadline(ctx.Scaler.DeletionTimestamp)).
			Msg("restore on delete gave up, resources left unrestored")
	}
	ctx.Logger.Info().Str("name", ctx.Scaler.Name).Msg("removing finalizer")
	if err := patchRemoveFinalizer(ctx); err != nil {
		if apierrors.IsNotFound(err) {
			// Scaler has already been fully deleted — cleanup is done.
			ctx.Logger.Debug().Msg("scaler already gone, finalizer cleanup is a no-op")
			ctx.RequeueAfter = 0
			return nil
		}
		ctx.Logger.Error().Err(err).Msg("failed to remove finalizer")
		ctx.RequeueAfter = utils.ReconcileErrorDuration
		return service.NewRecoverableError(err)
	}
	controllerutil.RemoveFinalizer(ctx.Scaler, ScalerFinalizer)
	// Finalizer removed successfully, no requeue needed
	ctx.RequeueAfter = 0
	return nil
}

// holdFinalizer keeps the finalizer of a scaler being deleted while its restore fails, so the
// restore is retried; the failures stay visible in its status.
func (h *StatusHandler) holdFinalizer(ctx *service.ReconciliationContext) error {
	deadline := utils.RestoreOnDeleteDeadline(ctx.Scaler.DeletionTimestamp)
	ctx.Logger.Warn().
		Int("failed", len(ctx.FailedResults)).
		Time("deadline", deadline).
		Msg("restore on delete failed, keeping finalizer to retry")
	if err := persistStatus(ctx, utils.RestoreOnDeleteComment(deadline)); err != nil {
		if errors.Is(err, shared.ErrStaleGeneration) {
			ctx.Logger.Info().Err(err).Msg("scaler spec changed during reconcile, skipping status write")
			ctx.RequeueAfter = shared.StaleGenerationRequeueAfter
			return nil
		}
		if apierrors.IsNotFound(err) {
			ctx.Logger.Debug().Msg("scaler gone while holding finalizer, nothing to retry")
			return nil
		}
		ctx.Logger.Error().Err(err).Msg("unable to update scaler status")
		ctx.RequeueAfter = shared.TransientRequeueAfter
		return service.NewRecoverableError(fmt.Errorf("update scaler status: %w", err))
	}
	if ctx.RequeueAfter == 0 {
		ctx.RequeueAfter = utils.ReconcileSuccessDuration
	}
	return nil
}

// persistStatus writes the in-memory period, the scaling results, comments, observedGeneration
// and the Ready condition to the status subresource via an optimistic-locked merge patch,
// re-fetching and retrying on 409 conflicts. The patch is skipped when the status is
// semantically unchanged, and abandoned with shared.ErrStaleGeneration when the stored
// generation is newer than the one this reconcile observed.
func persistStatus(ctx *service.ReconciliationContext, comments string) error {
	if ctx.Scaler.Status.CurrentPeriod == nil {
		ctx.Scaler.Status.CurrentPeriod = &common.ScalerStatusPeriod{}
	}
	ctx.Scaler.Status.CurrentPeriod.Successful = ctx.SuccessResults
	ctx.Scaler.Status.CurrentPeriod.Failed = ctx.FailedResults
	ctx.Scaler.Status.Comments = ptr.To(comments)

	// DeepCopy so the retry loop's fresh Get cannot alias the Successful/Failed slices.
	desiredPeriod := ctx.Scaler.Status.CurrentPeriod.DeepCopy()

	// observedGeneration is the generation this reconcile observed — the Fetch-time read, not
	// a later Get inside the retry below. A newer generation there means the spec changed
	// concurrently and this reconcile's resolved period no longer matches it.
	generation := ctx.Scaler.Generation
	periodType := ""
	if ctx.Period != nil {
		periodType = string(ctx.Period.Type)
	}
	failedCount := len(ctx.FailedResults)
	successCount := len(ctx.SuccessResults)
	now := metav1.Now()

	// Retry re-fetches the latest object inside the closure so each attempt builds its patch
	// base from fresh state, and so PreservePeriodTransition sees the still-persisted previous
	// period (ctx.Scaler.Status.CurrentPeriod was already overwritten in place by PeriodHandler
	// earlier in the chain).
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest := &kubecloudscalerv1alpha3.K8s{}
		if err := ctx.Client.Get(ctx.Ctx, ctx.Request.NamespacedName, latest); err != nil {
			return err
		}

		if latest.Generation > generation {
			// The spec changed after this reconcile started. Publishing a status built from
			// the generation we observed would be stale; the generation change already
			// re-enqueues the object, so give up instead of retrying.
			return shared.NewStaleGenerationError(generation, latest.Generation)
		}

		patch := client.MergeFromWithOptions(latest.DeepCopy(), client.MergeFromWithOptimisticLock{})
		original := latest.Status.DeepCopy()

		nextPeriod := desiredPeriod.DeepCopy()
		shared.PreservePeriodTransition(latest.Status.CurrentPeriod, nextPeriod, now)
		latest.Status.CurrentPeriod = nextPeriod
		latest.Status.Comments = ptr.To(comments)
		shared.ApplyScalerReady(&latest.Status, generation, periodType, successCount, failedCount)

		if shared.ScalerStatusEqual(*original, latest.Status) {
			return nil
		}

		return ctx.Client.Status().Patch(ctx.Ctx, latest, patch)
	})
}

// patchRemoveFinalizer removes ScalerFinalizer via an optimistic-locked merge patch, re-fetching
// and retrying on 409 conflicts. Scoped to metadata.finalizers so neither spec nor status is
// transmitted. No-op if the finalizer is already absent.
func patchRemoveFinalizer(ctx *service.ReconciliationContext) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest := &kubecloudscalerv1alpha3.K8s{}
		if err := ctx.Client.Get(ctx.Ctx, ctx.Request.NamespacedName, latest); err != nil {
			return err
		}
		if !controllerutil.ContainsFinalizer(latest, ScalerFinalizer) {
			return nil
		}
		patch := client.MergeFromWithOptions(latest.DeepCopy(), client.MergeFromWithOptimisticLock{})
		controllerutil.RemoveFinalizer(latest, ScalerFinalizer)
		return ctx.Client.Patch(ctx.Ctx, latest, patch)
	})
}
