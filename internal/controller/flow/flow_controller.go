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

// Package controller provides flow controller functionality for the kubecloudscaler project.
package controller

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/flow/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/flow/service/handlers"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/shared"
	"github.com/kubecloudscaler/kubecloudscaler/internal/metrics"
	"github.com/kubecloudscaler/kubecloudscaler/internal/utils"
)

// FlowReconciler reconciles a Flow object.
// It manages the lifecycle of K8s and GCP resources by creating and deploying them
// based on configured periods and flow definitions with timing delays.
//
// This controller uses the Chain of Responsibility pattern following the classic
// refactoring.guru Go pattern where handlers have Execute() and SetNext() methods.
type FlowReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Logger   *zerolog.Logger
	recorder metrics.Recorder

	chain     service.Handler
	chainOnce sync.Once

	flowProcessor service.FlowProcessor
	statusUpdater service.StatusUpdater
}

// NewFlowReconciler creates a new FlowReconciler with all required services.
func NewFlowReconciler(
	client client.Client,
	scheme *runtime.Scheme,
	logger *zerolog.Logger,
	rec metrics.Recorder,
) *FlowReconciler {
	if logger == nil {
		nopLogger := zerolog.Nop()
		logger = &nopLogger
	}

	if rec == nil {
		rec = metrics.GetRecorder()
	}

	timeCalculator := service.NewTimeCalculatorService(logger)
	flowValidator := service.NewFlowValidatorService(timeCalculator, logger)
	resourceMapper := service.NewResourceMapperService(timeCalculator, logger)
	resourceCreator := service.NewResourceCreatorService(client, scheme, logger)
	flowProcessor := service.NewFlowProcessorService(flowValidator, resourceMapper, resourceCreator, logger)
	statusUpdater := service.NewStatusUpdaterService(client, logger)

	return &FlowReconciler{
		Client:        client,
		Scheme:        scheme,
		Logger:        logger,
		recorder:      rec,
		flowProcessor: flowProcessor,
		statusUpdater: statusUpdater,
	}
}

// +kubebuilder:rbac:groups=kubecloudscaler.cloud,resources=flows,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=kubecloudscaler.cloud,resources=flows/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=kubecloudscaler.cloud,resources=flows/finalizers,verbs=update

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
//
// The reconciliation process is implemented as a Chain of Responsibility:
// 1. FetchHandler: Fetches the Flow object from the cluster
// 2. FinalizerHandler: Manages finalizers for proper cleanup
// 3. ProcessingHandler: Validates flow and creates K8s/GCP child resources
// 4. StatusHandler: Updates the status with results
func (r *FlowReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	rec := r.recorder

	logger := r.Logger.With().Str("controller", "flow").Str("name", req.Name).Logger()

	reconCtx := &service.FlowReconciliationContext{
		Ctx:     ctx,
		Request: req,
		Client:  r.Client,
		Logger:  &logger,
	}

	r.chainOnce.Do(func() {
		if r.chain == nil {
			r.chain = r.initializeChain()
		}
	})

	chainErr := r.chain.Execute(reconCtx)
	duration := time.Since(start).Seconds()

	// ProcessingError classification dominates the chain's returned error: a user-config
	// ValidationError must surface as Critical (no requeue) even when StatusHandler itself
	// failed to persist the condition, otherwise the controller would hot-loop on a spec it
	// knows is broken. When both errors are present we aggregate via errors.Join so neither
	// is lost for logging; classification is driven by ProcessingError.
	var err error
	switch {
	case reconCtx.ProcessingError != nil && service.IsValidationError(reconCtx.ProcessingError):
		err = shared.NewCriticalError(errors.Join(reconCtx.ProcessingError, chainErr))
	case reconCtx.ProcessingError != nil:
		err = shared.NewRecoverableError(errors.Join(reconCtx.ProcessingError, chainErr))
	default:
		err = chainErr
	}

	if err != nil {
		if shared.IsCriticalError(err) {
			rec.RecordReconcile(metrics.ControllerFlow, metrics.ResultCriticalError, duration)
			logger.Error().Err(err).Msg("critical error during reconciliation")
			return ctrl.Result{}, client.IgnoreNotFound(err)
		}
		if shared.IsRecoverableError(err) {
			rec.RecordReconcile(metrics.ControllerFlow, metrics.ResultRecoverableError, duration)
			logger.Warn().Err(err).Msg("recoverable error during reconciliation, will requeue")
			requeue := utils.ReconcileErrorDuration
			if reconCtx.RequeueAfter > 0 {
				requeue = reconCtx.RequeueAfter
			}
			return ctrl.Result{RequeueAfter: requeue}, nil
		}
		rec.RecordReconcile(metrics.ControllerFlow, metrics.ResultRecoverableError, duration)
		logger.Error().Err(err).Msg("unexpected error during reconciliation")
		return ctrl.Result{RequeueAfter: utils.ReconcileErrorDuration}, nil
	}

	rec.RecordReconcile(metrics.ControllerFlow, metrics.ResultSuccess, duration)

	if reconCtx.RequeueAfter > 0 {
		return ctrl.Result{RequeueAfter: reconCtx.RequeueAfter}, nil
	}
	return ctrl.Result{}, nil
}

// initializeChain creates and links the handler chain in fixed order.
//
// Handler Order:
// 1. FetchHandler → 2. FinalizerHandler → 3. ProcessingHandler → 4. StatusHandler
func (r *FlowReconciler) initializeChain() service.Handler {
	fetchHandler := handlers.NewFetchHandler()
	finalizerHandler := handlers.NewFinalizerHandler()
	processingHandler := handlers.NewProcessingHandler(r.flowProcessor)
	statusHandler := handlers.NewStatusHandler(r.statusUpdater)

	fetchHandler.SetNext(finalizerHandler)
	finalizerHandler.SetNext(processingHandler)
	processingHandler.SetNext(statusHandler)

	return fetchHandler
}

// SetupWithManager sets up the controller with the Manager.
//
// The Flow object itself keeps IgnoreDeletionPredicate (generation change or deletion
// timestamp). Owned K8s and Gcp children get their own predicate — childEnqueuePredicate —
// so a child status update that actually changes the Flow's rollup enqueues the Flow, while
// IgnoreDeletionPredicate's generation-only rule would otherwise have ignored it (a status
// update does not bump the child's own generation).
func (r *FlowReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.chain = r.initializeChain()

	return ctrl.NewControllerManagedBy(mgr).
		For(&kubecloudscalerv1alpha3.Flow{}, builder.WithPredicates(utils.IgnoreDeletionPredicate())).
		Owns(&kubecloudscalerv1alpha3.K8s{}, builder.WithPredicates(childEnqueuePredicate())).
		Owns(&kubecloudscalerv1alpha3.Gcp{}, builder.WithPredicates(childEnqueuePredicate())).
		Named("flow").
		Complete(r)
}

// childWatchSignature is the subset of a K8s/Gcp child's status that determines whether a
// Flow's rollup (status.resources, Ready) needs to be recomputed: two children with equal
// signatures produce identical FlowResourceStatus / RollupFlowReady output, so comparing
// this struct is sufficient to decide whether a status update is worth an enqueue. Every
// status field a FlowResourceStatus row publishes is in it.
type childWatchSignature struct {
	periodType   string
	periodName   string
	successCount int
	failedCount  int
	readyStatus  metav1.ConditionStatus
	readyReason  string
}

// childStatusGetter is implemented by *kubecloudscalerv1alpha3.K8s and *.Gcp.
type childStatusGetter interface {
	client.Object
	GetStatus() *common.ScalerStatus
}

// childWatchSignatureOf extracts the watch-relevant status fields from a K8s or Gcp child.
// ok is false for any other object type, which should not occur given this predicate is
// only ever registered on Owns(&K8s{}) / Owns(&Gcp{}).
func childWatchSignatureOf(obj client.Object) (childWatchSignature, bool) {
	getter, ok := obj.(childStatusGetter)
	if !ok {
		return childWatchSignature{}, false
	}

	status := getter.GetStatus()
	sig := childWatchSignature{}
	if status.CurrentPeriod != nil {
		sig.periodType = status.CurrentPeriod.Type
		sig.periodName = status.CurrentPeriod.Name
		sig.successCount = len(status.CurrentPeriod.Successful)
		sig.failedCount = len(status.CurrentPeriod.Failed)
	}
	if ready := meta.FindStatusCondition(status.Conditions, shared.ConditionTypeReady); ready != nil {
		sig.readyStatus = ready.Status
		sig.readyReason = ready.Reason
	}
	return sig, true
}

// childEnqueuePredicate enqueues the owning Flow when a K8s or Gcp child's
// status.currentPeriod.type, status.currentPeriod.name, the length of
// status.currentPeriod.successful or .failed, or the Ready condition's status/reason
// changes, or when the child's metadata.generation changes (a manual edit of the child's spec
// drifting from what the Flow generated, which the Flow must revert). A metadata-only child
// update (e.g. an annotation change) does not. Create and delete events always enqueue —
// predicate.Funcs defaults Create/Delete to true when CreateFunc/DeleteFunc are left unset,
// so the creation or removal of a child still enqueues the Flow.
func childEnqueuePredicate() predicate.Predicate {
	return predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			if e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration() {
				return true
			}
			oldSig, oldOK := childWatchSignatureOf(e.ObjectOld)
			newSig, newOK := childWatchSignatureOf(e.ObjectNew)
			if !oldOK || !newOK {
				// Unexpected object type for this predicate; enqueue rather than silently
				// drop the event.
				return true
			}
			return oldSig != newSig
		},
	}
}
