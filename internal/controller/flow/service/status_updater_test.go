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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rs/zerolog"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/shared"
)

var _ = Describe("RollupFlowReady", func() {
	It("TestRollupFlowReady", func() {
		cases := []struct {
			description      string
			children         []kubecloudscalerv1alpha3.FlowResourceStatus
			processingFailed bool
			wantStatus       metav1.ConditionStatus
			wantReason       string
		}{
			{
				description:      "no children, processing ok",
				children:         nil,
				processingFailed: false,
				wantStatus:       metav1.ConditionTrue,
				wantReason:       shared.ReasonReconciled,
			},
			{
				description: "one child Ready True",
				children: []kubecloudscalerv1alpha3.FlowResourceStatus{
					{Name: "apps", Kind: "K8s", Ready: metav1.ConditionTrue},
				},
				processingFailed: false,
				wantStatus:       metav1.ConditionTrue,
				wantReason:       shared.ReasonReconciled,
			},
			{
				description: "one child with empty Ready",
				children: []kubecloudscalerv1alpha3.FlowResourceStatus{
					{Name: "apps", Kind: "K8s"},
				},
				processingFailed: false,
				wantStatus:       metav1.ConditionUnknown,
				wantReason:       shared.ReasonChildrenNotReady,
			},
			{
				description: "one child Ready False named vms",
				children: []kubecloudscalerv1alpha3.FlowResourceStatus{
					{Name: "vms", Kind: "Gcp", Ready: metav1.ConditionFalse},
				},
				processingFailed: false,
				wantStatus:       metav1.ConditionFalse,
				wantReason:       shared.ReasonChildScalingFailed,
			},
			{
				description:      "processing failed, no children",
				children:         nil,
				processingFailed: true,
				wantStatus:       metav1.ConditionFalse,
				wantReason:       shared.ReasonInvalidFlow,
			},
		}

		for _, tc := range cases {
			cond := RollupFlowReady(tc.children, tc.processingFailed)
			Expect(cond.Type).To(Equal(shared.ConditionTypeReady), tc.description)
			Expect(cond.Status).To(Equal(tc.wantStatus), tc.description)
			Expect(cond.Reason).To(Equal(tc.wantReason), tc.description)
		}

		// The ChildScalingFailed row asserts the message contains the failing child's name.
		failed := RollupFlowReady([]kubecloudscalerv1alpha3.FlowResourceStatus{
			{Name: "vms", Kind: "Gcp", Ready: metav1.ConditionFalse},
		}, false)
		Expect(failed.Message).To(ContainSubstring("vms"))
	})
})

var _ = Describe("StatusUpdaterService Ready migration", func() {
	It("TestFlowReadyLastTransitionTimeStable", func() {
		scheme := runtime.NewScheme()
		Expect(kubecloudscalerv1alpha3.AddToScheme(scheme)).To(Succeed())

		logger := zerolog.Nop()
		k8sClient := fake.NewClientBuilder().
			WithScheme(scheme).
			WithStatusSubresource(&kubecloudscalerv1alpha3.Flow{}).
			Build()
		svc := NewStatusUpdaterService(k8sClient, &logger)

		// Seeded with a Ready=True condition whose lastTransitionTime is an hour old, so an
		// implementation that stamps time.Now() on every write moves it by far more than the
		// second-level precision the fake client round-trips. Also seeded with the legacy
		// "Processed" condition type this Flow would have carried before Ready replaced it,
		// so the test exercises the cleanup, not just the absence of ever having written one.
		seededTransition := metav1.NewTime(time.Now().Add(-time.Hour)).Rfc3339Copy()
		flow := &kubecloudscalerv1alpha3.Flow{
			ObjectMeta: metav1.ObjectMeta{Name: "stable-flow"},
			Status: kubecloudscalerv1alpha3.FlowStatus{
				Conditions: []metav1.Condition{
					{
						Type:               shared.ConditionTypeReady,
						Status:             metav1.ConditionTrue,
						Reason:             shared.ReasonReconciled,
						Message:            "0 children ready",
						LastTransitionTime: seededTransition,
					},
					{
						Type:               legacyProcessedConditionType,
						Status:             metav1.ConditionTrue,
						Reason:             "ProcessingSucceeded",
						Message:            "flow processed successfully",
						LastTransitionTime: metav1.Now(),
					},
				},
			},
		}
		Expect(k8sClient.Create(context.Background(), flow)).To(Succeed())

		condition := metav1.Condition{
			Type:    shared.ConditionTypeReady,
			Status:  metav1.ConditionTrue,
			Reason:  shared.ReasonReconciled,
			Message: "0 children ready",
		}

		// First write: Ready stays True, so lastTransitionTime keeps the seeded value.
		Expect(svc.UpdateFlowStatus(context.Background(), flow, kubecloudscalerv1alpha3.FlowStatus{
			ObservedGeneration: flow.Generation,
			Conditions:         []metav1.Condition{condition},
		})).To(Succeed())

		persisted := &kubecloudscalerv1alpha3.Flow{}
		Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(flow), persisted)).To(Succeed())

		ready := meta.FindStatusCondition(persisted.Status.Conditions, shared.ConditionTypeReady)
		Expect(ready).ToNot(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionTrue))
		Expect(ready.LastTransitionTime.Time).To(BeTemporally("==", seededTransition.Time))
		firstTransition := ready.LastTransitionTime

		Expect(meta.FindStatusCondition(persisted.Status.Conditions, legacyProcessedConditionType)).To(BeNil())

		// Second write, same Ready=True status: lastTransitionTime must not move.
		Expect(svc.UpdateFlowStatus(context.Background(), flow, kubecloudscalerv1alpha3.FlowStatus{
			ObservedGeneration: flow.Generation,
			Conditions:         []metav1.Condition{condition},
		})).To(Succeed())

		Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(flow), persisted)).To(Succeed())

		readyAgain := meta.FindStatusCondition(persisted.Status.Conditions, shared.ConditionTypeReady)
		Expect(readyAgain).ToNot(BeNil())
		Expect(readyAgain.LastTransitionTime.Time).To(BeTemporally("==", firstTransition.Time))

		Expect(meta.FindStatusCondition(persisted.Status.Conditions, legacyProcessedConditionType)).To(BeNil())
	})
})

var _ = Describe("StatusUpdaterService stale generation", func() {
	It("returns ErrStaleGeneration without writing when the stored Flow is newer", func() {
		scheme := runtime.NewScheme()
		Expect(kubecloudscalerv1alpha3.AddToScheme(scheme)).To(Succeed())

		logger := zerolog.Nop()
		k8sClient := fake.NewClientBuilder().
			WithScheme(scheme).
			WithStatusSubresource(&kubecloudscalerv1alpha3.Flow{}).
			Build()
		svc := NewStatusUpdaterService(k8sClient, &logger)

		flow := &kubecloudscalerv1alpha3.Flow{
			ObjectMeta: metav1.ObjectMeta{Name: "moving-flow", Generation: 4},
		}
		Expect(k8sClient.Create(context.Background(), flow)).To(Succeed())

		condition := metav1.Condition{
			Type:   shared.ConditionTypeReady,
			Status: metav1.ConditionTrue,
			Reason: shared.ReasonReconciled,
		}

		err := svc.UpdateFlowStatus(context.Background(), flow, kubecloudscalerv1alpha3.FlowStatus{
			ObservedGeneration: flow.Generation - 1,
			Conditions:         []metav1.Condition{condition},
		})

		Expect(err).To(MatchError(shared.ErrStaleGeneration))

		persisted := &kubecloudscalerv1alpha3.Flow{}
		Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(flow), persisted)).To(Succeed())
		Expect(persisted.Status.Conditions).To(BeEmpty())
		Expect(persisted.Status.ObservedGeneration).To(BeZero())
	})
})
