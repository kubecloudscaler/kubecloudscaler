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

// Package testutil provides mock implementations for testing flow service components.
package testutil

import (
	"context"
	"time"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/flow/types"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// MockFlowValidator is a mock implementation of FlowValidator
type MockFlowValidator struct {
	ExtractFlowDataFunc       func(flow *kubecloudscalerv1alpha3.Flow) (map[string]bool, map[string]bool, error)
	ValidatePeriodTimingsFunc func(flow *kubecloudscalerv1alpha3.Flow, periodNames map[string]bool) error
}

func (m *MockFlowValidator) ExtractFlowData(flow *kubecloudscalerv1alpha3.Flow) (map[string]bool, map[string]bool, error) {
	if m.ExtractFlowDataFunc != nil {
		return m.ExtractFlowDataFunc(flow)
	}
	return map[string]bool{}, map[string]bool{}, nil
}

func (m *MockFlowValidator) ValidatePeriodTimings(flow *kubecloudscalerv1alpha3.Flow, periodNames map[string]bool) error {
	if m.ValidatePeriodTimingsFunc != nil {
		return m.ValidatePeriodTimingsFunc(flow, periodNames)
	}
	return nil
}

// MockResourceMapper is a mock implementation of ResourceMapper
type MockResourceMapper struct {
	CreateResourceMappingsFunc func(
		flow *kubecloudscalerv1alpha3.Flow,
		resourceNames map[string]bool,
	) (map[string]types.ResourceInfo, error)
}

func (m *MockResourceMapper) CreateResourceMappings(
	flow *kubecloudscalerv1alpha3.Flow,
	resourceNames map[string]bool,
) (map[string]types.ResourceInfo, error) {
	if m.CreateResourceMappingsFunc != nil {
		return m.CreateResourceMappingsFunc(flow, resourceNames)
	}
	return map[string]types.ResourceInfo{}, nil
}

// MockResourceCreator is a mock implementation of ResourceCreator
type MockResourceCreator struct {
	CreateK8sResourceFunc func(
		ctx context.Context,
		flow *kubecloudscalerv1alpha3.Flow,
		resourceName string,
		k8sResource kubecloudscalerv1alpha3.K8sResource,
		periodsWithDelay []types.PeriodWithDelay,
	) error
	CreateGcpResourceFunc func(
		ctx context.Context,
		flow *kubecloudscalerv1alpha3.Flow,
		resourceName string,
		gcpResource kubecloudscalerv1alpha3.GcpResource,
		periodsWithDelay []types.PeriodWithDelay,
	) error
	DeleteOrphanedChildrenFunc func(context.Context, *kubecloudscalerv1alpha3.Flow) error
}

func (m *MockResourceCreator) CreateK8sResource(
	ctx context.Context,
	flow *kubecloudscalerv1alpha3.Flow,
	resourceName string,
	k8sResource kubecloudscalerv1alpha3.K8sResource,
	periodsWithDelay []types.PeriodWithDelay,
) error {
	if m.CreateK8sResourceFunc != nil {
		return m.CreateK8sResourceFunc(ctx, flow, resourceName, k8sResource, periodsWithDelay)
	}
	return nil
}

func (m *MockResourceCreator) CreateGcpResource(
	ctx context.Context,
	flow *kubecloudscalerv1alpha3.Flow,
	resourceName string,
	gcpResource kubecloudscalerv1alpha3.GcpResource,
	periodsWithDelay []types.PeriodWithDelay,
) error {
	if m.CreateGcpResourceFunc != nil {
		return m.CreateGcpResourceFunc(ctx, flow, resourceName, gcpResource, periodsWithDelay)
	}
	return nil
}

func (m *MockResourceCreator) DeleteOrphanedChildren(ctx context.Context, flow *kubecloudscalerv1alpha3.Flow) error {
	if m.DeleteOrphanedChildrenFunc != nil {
		return m.DeleteOrphanedChildrenFunc(ctx, flow)
	}
	return nil
}

// MockTimeCalculator is a mock implementation of TimeCalculator
type MockTimeCalculator struct {
	CalculatePeriodStartTimeFunc func(period *common.ScalerPeriod, delay time.Duration) (time.Time, error)
	CalculatePeriodEndTimeFunc   func(period *common.ScalerPeriod, delay time.Duration) (time.Time, error)
	GetPeriodDurationFunc        func(period *common.ScalerPeriod) (time.Duration, error)
}

func (m *MockTimeCalculator) CalculatePeriodStartTime(period *common.ScalerPeriod, delay time.Duration) (time.Time, error) {
	if m.CalculatePeriodStartTimeFunc != nil {
		return m.CalculatePeriodStartTimeFunc(period, delay)
	}
	return time.Now(), nil
}

func (m *MockTimeCalculator) CalculatePeriodEndTime(period *common.ScalerPeriod, delay time.Duration) (time.Time, error) {
	if m.CalculatePeriodEndTimeFunc != nil {
		return m.CalculatePeriodEndTimeFunc(period, delay)
	}
	return time.Now().Add(time.Hour), nil
}

func (m *MockTimeCalculator) GetPeriodDuration(period *common.ScalerPeriod) (time.Duration, error) {
	if m.GetPeriodDurationFunc != nil {
		return m.GetPeriodDurationFunc(period)
	}
	return time.Hour, nil
}

// MockStatusUpdater is a mock implementation of the StatusUpdater interface.
// The last arguments passed to UpdateFlowStatus are kept on the LastXxx fields so tests can
// assert what the handler computed even when the call succeeds.
type MockStatusUpdater struct {
	UpdateFlowStatusFunc func(
		ctx context.Context,
		flow *kubecloudscalerv1alpha3.Flow,
		desired kubecloudscalerv1alpha3.FlowStatus,
	) error
	LastStatus        *kubecloudscalerv1alpha3.FlowStatus
	LastCondition     *metav1.Condition
	LastGeneration    int64
	LastCurrentPeriod *kubecloudscalerv1alpha3.FlowPeriodStatus
	LastResources     []kubecloudscalerv1alpha3.FlowResourceStatus
	CallCount         int
}

// UpdateFlowStatus records the desired status (and its first condition, the Ready condition
// the handler builds) and delegates to UpdateFlowStatusFunc when set.
func (m *MockStatusUpdater) UpdateFlowStatus(
	ctx context.Context,
	flow *kubecloudscalerv1alpha3.Flow,
	desired kubecloudscalerv1alpha3.FlowStatus,
) error {
	m.CallCount++
	copied := desired.DeepCopy()
	m.LastStatus = copied
	m.LastCondition = nil
	if len(copied.Conditions) > 0 {
		m.LastCondition = &copied.Conditions[0]
	}
	m.LastGeneration = desired.ObservedGeneration
	m.LastCurrentPeriod = desired.CurrentPeriod
	m.LastResources = desired.Resources
	if m.UpdateFlowStatusFunc != nil {
		return m.UpdateFlowStatusFunc(ctx, flow, desired)
	}
	return nil
}
