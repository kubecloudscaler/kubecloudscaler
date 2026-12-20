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

// Package service provides interfaces for the flow service.
package service

import (
	"context"
	"time"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/flow/types"
)

// FlowProcessor defines the interface for processing flow resources
type FlowProcessor interface {
	ProcessFlow(ctx context.Context, flow *kubecloudscalerv1alpha3.Flow) error
}

// ResourceCreator defines the interface for creating K8s and GCP resources and
// removing orphaned children only when they are controlled by the flow and absent
// from the corresponding per-kind resource list.
type ResourceCreator interface {
	CreateK8sResource(
		ctx context.Context,
		flow *kubecloudscalerv1alpha3.Flow,
		resourceName string,
		k8sResource kubecloudscalerv1alpha3.K8sResource,
		periodsWithDelay []types.PeriodWithDelay,
	) error
	CreateGcpResource(
		ctx context.Context,
		flow *kubecloudscalerv1alpha3.Flow,
		resourceName string,
		gcpResource kubecloudscalerv1alpha3.GcpResource,
		periodsWithDelay []types.PeriodWithDelay,
	) error
	DeleteOrphanedChildren(ctx context.Context, flow *kubecloudscalerv1alpha3.Flow) error
}

// FlowValidator defines the interface for validating flow configurations
type FlowValidator interface {
	ValidatePeriodTimings(flow *kubecloudscalerv1alpha3.Flow, periodNames map[string]bool) error
	ExtractFlowData(flow *kubecloudscalerv1alpha3.Flow) (map[string]bool, map[string]bool, error)
}

// TimeCalculator defines the interface for time-related calculations
type TimeCalculator interface {
	CalculatePeriodStartTime(period *common.ScalerPeriod, delay time.Duration) (time.Time, error)
	CalculatePeriodEndTime(period *common.ScalerPeriod, delay time.Duration) (time.Time, error)
	GetPeriodDuration(period *common.ScalerPeriod) (time.Duration, error)
}

// ResourceMapper defines the interface for mapping resources with periods
type ResourceMapper interface {
	CreateResourceMappings(
		flow *kubecloudscalerv1alpha3.Flow,
		resourceNames map[string]bool,
	) (map[string]types.ResourceInfo, error)
}

// StatusUpdater defines the interface for updating flow status.
// Returns error only; caller is responsible for requeue timing.
//
// flow only identifies the object to write. desired is the status built by the status
// handler from ctx.ProcessingError and the Flow's K8s/Gcp children:
//   - desired.ObservedGeneration is the single source of the generation this reconcile
//     observed. A stored Flow at a newer generation makes UpdateFlowStatus return
//     shared.ErrStaleGeneration without writing. Every condition in desired.Conditions is
//     written with this ObservedGeneration.
//   - desired.Conditions holds the Ready condition computed by RollupFlowReady.
//   - desired.CurrentPeriod is the parent window, evaluated without per-resource delays.
//     nil when it could not be evaluated.
//   - desired.Resources is the latest observation of each child, replaced as a whole.
type StatusUpdater interface {
	UpdateFlowStatus(ctx context.Context, flow *kubecloudscalerv1alpha3.Flow, desired kubecloudscalerv1alpha3.FlowStatus) error
}
