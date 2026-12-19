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
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/gcp/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/shared"
	"github.com/kubecloudscaler/kubecloudscaler/internal/utils"
)

// StatusHandler updates the scaler status with operation results.
// This is the final handler in the chain and persists results to Kubernetes.
//
// Responsibilities:
//   - Handle finalizer cleanup if deletion is in progress
//   - Keep the finalizer, with the failures in status, while a restoreOnDelete restore fails
//     within RestoreOnDeleteTimeout
//   - Update scaler status with scaling results
//   - Persist status changes to Kubernetes
//   - Set requeue behavior for next reconciliation cycle
//
// Error Handling:
//   - Status update failures: Recoverable error (allows retry)
//   - Finalizer removal failures: Recoverable error (allows retry)
//   - Status update failures while holding the finalizer: Recoverable error (allows retry)
type StatusHandler struct {
	next service.Handler
}

// NewStatusHandler creates a new status update handler.
func NewStatusHandler() service.Handler {
	return &StatusHandler{}
}

// Execute implements the Handler interface.
// It updates the scaler status and handles finalizer cleanup.
func (h *StatusHandler) Execute(ctx *service.ReconciliationContext) error {
	scaler := ctx.Scaler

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
		ctx.RequeueAfter = transientRequeueAfter
		return service.NewRecoverableError(fmt.Errorf("update scaler status: %w", err))
	}

	logEvent := ctx.Logger.Info().
		Str("name", scaler.Name).
		Int("success", len(ctx.SuccessResults)).
		Int("failed", len(ctx.FailedResults))
	if ctx.Period != nil {
		logEvent = logEvent.Str("period", ctx.Period.Name)
	}
	logEvent.Msg("reconciled")

	// Requeue for the next reconciliation cycle (first-write-wins, like K8s)
	if ctx.RequeueAfter == 0 {
		ctx.RequeueAfter = utils.ReconcileSuccessDuration
	}
	return nil
}

// SetNext sets the next handler in the chain.
func (h *StatusHandler) SetNext(next service.Handler) {
	h.next = next
}

// finalize holds the finalizer while a restoreOnDelete restore fails within its deadline,
// and removes it otherwise.
func (h *StatusHandler) finalize(ctx *service.ReconciliationContext) error {
	scaler := ctx.Scaler
	if utils.HoldFinalizerForRestore(scaler.Spec.Config.RestoreOnDelete, ctx.FailedResults, scaler.DeletionTimestamp, time.Now()) {
		return h.holdFinalizer(ctx)
	}
	if scaler.Spec.Config.RestoreOnDelete && len(ctx.FailedResults) > 0 {
		ctx.Logger.Error().
			Interface("failed", ctx.FailedResults).
			Time("deadline", utils.RestoreOnDeleteDeadline(scaler.DeletionTimestamp)).
			Msg("restore on delete gave up, resources left unrestored")
	}
	ctx.Logger.Info().Str("name", scaler.Name).Msg("removing finalizer")
	if err := patchRemoveFinalizer(ctx); err != nil {
		if apierrors.IsNotFound(err) {
			// Scaler has already been fully deleted — cleanup is done.
			ctx.Logger.Debug().Msg("scaler already gone, finalizer cleanup is a no-op")
			return nil
		}
		ctx.Logger.Error().Err(err).Msg("failed to remove finalizer")
		ctx.RequeueAfter = transientRequeueAfter
		return service.NewRecoverableError(fmt.Errorf("remove finalizer: %w", err))
	}
	controllerutil.RemoveFinalizer(scaler, ScalerFinalizer)
	// Finalizer removed successfully, stop chain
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
		ctx.RequeueAfter = transientRequeueAfter
		return service.NewRecoverableError(fmt.Errorf("update scaler status: %w", err))
	}
	if ctx.RequeueAfter == 0 {
		ctx.RequeueAfter = utils.ReconcileSuccessDuration
	}
	return nil
}

// persistStatus writes the in-memory period, the scaling results, comments, observedGeneration
// and the Ready condition to the status subresource with a status Update (protected by the
// fetched resourceVersion), re-fetching and retrying on 409 conflicts. The write is skipped
// when the status is semantically unchanged, and abandoned with shared.ErrStaleGeneration when
// the stored generation is newer than the one this reconcile observed. ctx.Scaler is not
// replaced by the fetched copy.
func persistStatus(ctx *service.ReconciliationContext, comments string) error {
	scaler := ctx.Scaler
	if scaler.Status.CurrentPeriod == nil {
		scaler.Status.CurrentPeriod = &common.ScalerStatusPeriod{}
	}
	scaler.Status.CurrentPeriod.Successful = ctx.SuccessResults
	scaler.Status.CurrentPeriod.Failed = ctx.FailedResults

	// Snapshot via DeepCopy before the retry loop: re-fetching overwrites fields like
	// Spec/SpecSHA/Type/Name that PeriodHandler wrote, and a shallow *scaler.Status.CurrentPeriod
	// would alias the `Spec *TimePeriod` pointer and the Successful/Failed slices.
	desiredPeriod := scaler.Status.CurrentPeriod.DeepCopy()

	// observedGeneration is the generation this reconcile observed — the Fetch-time read, not
	// a later Get inside the retry below. A newer generation there means the spec changed
	// concurrently and this reconcile's resolved period no longer matches it.
	generation := scaler.Generation
	periodType := ""
	if ctx.Period != nil {
		periodType = string(ctx.Period.Type)
	}
	failedCount := len(ctx.FailedResults)
	successCount := len(ctx.SuccessResults)
	now := metav1.Now()

	// Re-fetching is also how PreservePeriodTransition sees the still-persisted previous
	// period: scaler.Status.CurrentPeriod was already overwritten in place by PeriodHandler
	// earlier in the chain.
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest := &kubecloudscalerv1alpha3.Gcp{}
		if err := ctx.Client.Get(ctx.Ctx, ctx.Request.NamespacedName, latest); err != nil {
			return err
		}

		if latest.Generation > generation {
			// The spec changed after this reconcile started. Publishing a status built from
			// the generation we observed would be stale; the generation change already
			// re-enqueues the object, so give up instead of retrying.
			return shared.NewStaleGenerationError(generation, latest.Generation)
		}

		original := latest.Status.DeepCopy()

		nextPeriod := desiredPeriod.DeepCopy()
		shared.PreservePeriodTransition(latest.Status.CurrentPeriod, nextPeriod, now)
		// Restore desired status onto the freshly-fetched object (preserves resourceVersion).
		latest.Status.CurrentPeriod = nextPeriod
		latest.Status.Comments = ptr.To(comments)
		shared.ApplyScalerReady(&latest.Status, generation, periodType, successCount, failedCount)

		if shared.ScalerStatusEqual(*original, latest.Status) {
			return nil
		}

		return ctx.Client.Status().Update(ctx.Ctx, latest)
	})
}

// patchRemoveFinalizer removes ScalerFinalizer via an optimistic-locked merge patch, re-fetching
// and retrying on 409 conflicts. Scoped to metadata.finalizers so neither spec nor status is
// transmitted. No-op if the finalizer is already absent.
func patchRemoveFinalizer(ctx *service.ReconciliationContext) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest := &kubecloudscalerv1alpha3.Gcp{}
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
