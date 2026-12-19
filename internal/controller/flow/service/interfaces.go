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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// FlowProcessor defines the interface for processing flow resources
type FlowProcessor interface {
	ProcessFlow(ctx context.Context, flow *kubecloudscalerv1alpha3.Flow) error
}

// ResourceCreator defines the interface for creating K8s and GCP resources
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
// Parameters, built by the status handler from ctx.ProcessingError and the owned K8s/Gcp
// children:
//   - generation is metadata.generation observed at the start of this reconcile — the
//     Fetch-time read, not a later Get inside UpdateFlowStatus's retry (same rule as the
//     K8s/Gcp status handlers). A stored Flow at a newer generation makes UpdateFlowStatus
//     return shared.ErrStaleGeneration without writing.
//   - condition is the Ready condition computed by RollupFlowReady. Its ObservedGeneration
//     is set by UpdateFlowStatus from generation above.
//   - currentPeriod is the parent window, evaluated without per-resource delays. nil when
//     it could not be evaluated.
//   - resources is the latest observation of each owned child, replaced as a whole.
//
// Takes plain parameters rather than a bundled struct so this interface has no dependency
// from the mock in testutil back onto this package (which would be an import cycle, since
// some *_test.go files here are in-package and already import testutil).
type StatusUpdater interface {
	UpdateFlowStatus(
		ctx context.Context,
		flow *kubecloudscalerv1alpha3.Flow,
		generation int64,
		condition metav1.Condition,
		currentPeriod *kubecloudscalerv1alpha3.FlowPeriodStatus,
		resources []kubecloudscalerv1alpha3.FlowResourceStatus,
	) error
}
