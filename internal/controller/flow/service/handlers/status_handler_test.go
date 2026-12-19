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

package handlers_test

import (
	"context"
	"errors"
	"fmt"
	"slices"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rs/zerolog"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/flow/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/flow/service/handlers"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/flow/service/testutil"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/shared"
	"github.com/kubecloudscaler/kubecloudscaler/internal/utils"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

var _ = Describe("StatusHandler", func() {
	var (
		logger   zerolog.Logger
		scheme   *runtime.Scheme
		reconCtx *service.FlowReconciliationContext
		updater  *testutil.MockStatusUpdater
	)

	BeforeEach(func() {
		logger = zerolog.Nop()
		scheme = runtime.NewScheme()
		Expect(kubecloudscalerv1alpha3.AddToScheme(scheme)).To(Succeed())

		updater = &testutil.MockStatusUpdater{}
		reconCtx = &service.FlowReconciliationContext{
			Ctx:    context.Background(),
			Logger: &logger,
			Flow: &kubecloudscalerv1alpha3.Flow{
				ObjectMeta: metav1.ObjectMeta{Name: "test-flow", Generation: 3},
			},
			Client: fake.NewClientBuilder().WithScheme(scheme).Build(),
		}
	})

	Context("When processing succeeded and the Flow has no children", func() {
		It("persists Ready=True/Reconciled", func() {
			h := handlers.NewStatusHandler(updater)

			Expect(h.Execute(reconCtx)).To(Succeed())
			Expect(updater.CallCount).To(Equal(1))
			Expect(updater.LastCondition.Type).To(Equal(shared.ConditionTypeReady))
			Expect(updater.LastCondition.Status).To(Equal(metav1.ConditionTrue))
			Expect(updater.LastCondition.Reason).To(Equal(shared.ReasonReconciled))
			Expect(updater.LastGeneration).To(Equal(reconCtx.Flow.Generation))
			Expect(updater.LastResources).To(BeEmpty())
			Expect(reconCtx.RequeueAfter).To(Equal(utils.ReconcileSuccessDuration))
		})
	})

	Context("When ProcessingHandler recorded a ProcessingError", func() {
		It("persists Ready=False/InvalidFlow with the processing error as the message", func() {
			reconCtx.ProcessingError = service.NewValidationError(service.ReasonUnknownPeriod,
				fmt.Errorf("period foo referenced in flows but not defined"))
			h := handlers.NewStatusHandler(updater)

			Expect(h.Execute(reconCtx)).To(Succeed())
			Expect(updater.LastCondition.Status).To(Equal(metav1.ConditionFalse))
			Expect(updater.LastCondition.Reason).To(Equal(shared.ReasonInvalidFlow))
			Expect(updater.LastCondition.Message).To(ContainSubstring("period foo referenced in flows but not defined"))
			// A processing failure must not arm the success requeue cadence.
			Expect(reconCtx.RequeueAfter).To(BeZero())
		})
	})

	Context("When the Flow owns K8s and Gcp children", func() {
		It("builds status.resources from their labels, period, and Ready condition", func() {
			readyChild := &kubecloudscalerv1alpha3.K8s{
				ObjectMeta: metav1.ObjectMeta{
					Name:   "flow-test-flow-apps",
					Labels: map[string]string{"flow": "test-flow", "resource": "apps"},
				},
				Status: common.ScalerStatus{
					CurrentPeriod: &common.ScalerStatusPeriod{
						Type: "down",
						Name: "nightly",
						Successful: []common.ScalerStatusSuccess{
							{Kind: "deployment", Name: "api"},
						},
					},
					Conditions: []metav1.Condition{
						{Type: shared.ConditionTypeReady, Status: metav1.ConditionTrue, Reason: shared.ReasonPeriodApplied},
					},
				},
			}
			notReadyChild := &kubecloudscalerv1alpha3.Gcp{
				ObjectMeta: metav1.ObjectMeta{
					Name:   "flow-test-flow-vms",
					Labels: map[string]string{"flow": "test-flow", "resource": "vms"},
				},
			}
			reconCtx.Client = fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(readyChild, notReadyChild).
				Build()
			h := handlers.NewStatusHandler(updater)

			Expect(h.Execute(reconCtx)).To(Succeed())
			Expect(updater.LastResources).To(HaveLen(2))

			byName := map[string]kubecloudscalerv1alpha3.FlowResourceStatus{}
			for _, r := range updater.LastResources {
				byName[r.Name] = r
			}

			Expect(byName["apps"].Kind).To(Equal("K8s"))
			Expect(byName["apps"].PeriodType).To(Equal("down"))
			Expect(byName["apps"].PeriodName).To(Equal("nightly"))
			Expect(byName["apps"].Ready).To(Equal(metav1.ConditionTrue))
			Expect(byName["apps"].SuccessCount).To(Equal(int32(1)))

			Expect(byName["vms"].Kind).To(Equal("Gcp"))
			Expect(byName["vms"].Ready).To(BeEmpty())

			// One child has not reported Ready yet, so the rollup is Unknown, not True.
			Expect(updater.LastCondition.Status).To(Equal(metav1.ConditionUnknown))
			Expect(updater.LastCondition.Reason).To(Equal(shared.ReasonChildrenNotReady))
		})
	})

	Context("When the Flow declares a recurring period", func() {
		It("evaluates status.currentPeriod from spec.periods without any per-resource delay", func() {
			reconCtx.Flow.Spec.Periods = []common.ScalerPeriod{
				{
					Type: common.PeriodTypeDown,
					Name: "nightly",
					Time: common.TimePeriod{
						Recurring: &common.RecurringPeriod{
							Days:      []common.DayOfWeek{common.DayAll},
							StartTime: "00:00",
							EndTime:   "23:59",
						},
					},
				},
			}
			h := handlers.NewStatusHandler(updater)

			Expect(h.Execute(reconCtx)).To(Succeed())
			Expect(updater.LastCurrentPeriod).ToNot(BeNil())
			Expect(updater.LastCurrentPeriod.Name).To(Equal("nightly"))
			Expect(updater.LastCurrentPeriod.Type).To(Equal(string(common.PeriodTypeDown)))
		})
	})

	Context("When listing children fails", func() {
		It("returns a RecoverableError without calling the StatusUpdater", func() {
			reconCtx.Client = &erroringListClient{Client: reconCtx.Client}
			h := handlers.NewStatusHandler(updater)

			err := h.Execute(reconCtx)

			Expect(err).To(HaveOccurred())
			Expect(shared.IsRecoverableError(err)).To(BeTrue())
			Expect(updater.CallCount).To(Equal(0))
		})

		It("still publishes InvalidFlow with the previous resources when processing failed", func() {
			previous := []kubecloudscalerv1alpha3.FlowResourceStatus{{Kind: "K8s", Name: "web"}}
			reconCtx.Flow.Status.Resources = previous
			reconCtx.ProcessingError = errors.New("boom")
			reconCtx.Client = &erroringListClient{Client: reconCtx.Client}
			h := handlers.NewStatusHandler(updater)

			err := h.Execute(reconCtx)

			Expect(err).To(HaveOccurred())
			Expect(shared.IsRecoverableError(err)).To(BeTrue())
			Expect(updater.CallCount).To(Equal(1))
			Expect(updater.LastCondition.Reason).To(Equal(shared.ReasonInvalidFlow))
			Expect(updater.LastCondition.Message).To(Equal("boom"))
			Expect(updater.LastResources).To(Equal(previous))
		})
	})

	Context("When the client lists children in an unstable order", func() {
		It("sorts status.resources so a second reconcile does not patch again", func() {
			failingChild := func(resource string) *kubecloudscalerv1alpha3.K8s {
				return &kubecloudscalerv1alpha3.K8s{
					ObjectMeta: metav1.ObjectMeta{
						Name:   "flow-test-flow-" + resource,
						Labels: map[string]string{"flow": "test-flow", "resource": resource},
					},
					Status: common.ScalerStatus{
						Conditions: []metav1.Condition{
							{Type: shared.ConditionTypeReady, Status: metav1.ConditionFalse, Reason: shared.ReasonScalingFailed},
						},
					},
				}
			}
			flow := &kubecloudscalerv1alpha3.Flow{
				ObjectMeta: metav1.ObjectMeta{Name: "test-flow", Generation: 3},
			}

			// Every List flips the order, like the informer cache's map iteration would.
			var listCalls, patchCalls int
			reconCtx.Flow = flow.DeepCopy()
			reconCtx.Client = fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(flow, failingChild("apps"), failingChild("db"), failingChild("web")).
				WithStatusSubresource(flow).
				WithInterceptorFuncs(interceptor.Funcs{
					List: func(
						ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption,
					) error {
						if err := c.List(ctx, list, opts...); err != nil {
							return err
						}
						listCalls++
						if k8sList, ok := list.(*kubecloudscalerv1alpha3.K8sList); ok && listCalls%4 < 2 {
							slices.Reverse(k8sList.Items)
						}
						return nil
					},
					SubResourcePatch: func(
						ctx context.Context, c client.Client, _ string, obj client.Object, patch client.Patch,
						opts ...client.SubResourcePatchOption,
					) error {
						patchCalls++
						return c.Status().Patch(ctx, obj, patch, opts...)
					},
				}).
				Build()
			logger := zerolog.Nop()
			h := handlers.NewStatusHandler(service.NewStatusUpdaterService(reconCtx.Client, &logger))

			Expect(h.Execute(reconCtx)).To(Succeed())
			Expect(patchCalls).To(Equal(1))

			persisted := &kubecloudscalerv1alpha3.Flow{}
			Expect(reconCtx.Client.Get(reconCtx.Ctx, client.ObjectKeyFromObject(flow), persisted)).To(Succeed())
			Expect(persisted.Status.Resources).To(HaveLen(3))
			Expect([]string{
				persisted.Status.Resources[0].Name, persisted.Status.Resources[1].Name, persisted.Status.Resources[2].Name,
			}).To(Equal([]string{"apps", "db", "web"}))
			ready := meta.FindStatusCondition(persisted.Status.Conditions, shared.ConditionTypeReady)
			Expect(ready).ToNot(BeNil())
			Expect(ready.Message).To(Equal("failing: apps, db, web"))

			// The second reconcile lists the children in the opposite order.
			reconCtx.RequeueAfter = 0
			Expect(h.Execute(reconCtx)).To(Succeed())
			Expect(patchCalls).To(Equal(1), "an unchanged Flow must not be patched again")
		})
	})

	Context("When the Flow period cannot be evaluated", func() {
		It("reports Ready=False/InvalidFlow with the evaluation cause in the message", func() {
			// pkg/period rejects a recurring window that crosses midnight.
			reconCtx.Flow.Spec.Periods = []common.ScalerPeriod{
				{
					Type: common.PeriodTypeDown,
					Name: "overnight",
					Time: common.TimePeriod{
						Recurring: &common.RecurringPeriod{
							Days:      []common.DayOfWeek{common.DayAll},
							StartTime: "19:00",
							EndTime:   "07:00",
						},
					},
				},
			}
			h := handlers.NewStatusHandler(updater)

			err := h.Execute(reconCtx)

			// The status is still written, then the spec error is reported as critical so
			// metrics and logs agree with Ready=False.
			Expect(err).To(HaveOccurred())
			Expect(shared.IsCriticalError(err)).To(BeTrue())
			Expect(errors.Is(err, periodPkg.ErrStartAfterEnd)).To(BeTrue())
			Expect(reconCtx.RequeueAfter).To(BeZero(), "the success cadence must not be armed")
			Expect(updater.CallCount).To(Equal(1))
			Expect(updater.LastCondition.Status).To(Equal(metav1.ConditionFalse))
			Expect(updater.LastCondition.Reason).To(Equal(shared.ReasonInvalidFlow))
			Expect(updater.LastCondition.Message).To(ContainSubstring("evaluate flow period"))
			Expect(updater.LastCondition.Message).To(ContainSubstring(periodPkg.ErrStartAfterEnd.Error()))
			Expect(updater.LastCurrentPeriod).To(BeNil())
		})
	})

	Context("When the Flow moved to a newer generation during the reconcile", func() {
		It("requeues shortly instead of returning an error", func() {
			updater.UpdateFlowStatusFunc = func(
				_ context.Context,
				_ *kubecloudscalerv1alpha3.Flow,
				_ kubecloudscalerv1alpha3.FlowStatus,
			) error {
				return fmt.Errorf("update: %w", shared.NewStaleGenerationError(3, 4))
			}
			h := handlers.NewStatusHandler(updater)

			Expect(h.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.RequeueAfter).To(Equal(shared.StaleGenerationRequeueAfter))
		})
	})

	Context("When the status update fails", func() {
		It("returns a RecoverableError", func() {
			updater.UpdateFlowStatusFunc = func(
				_ context.Context,
				_ *kubecloudscalerv1alpha3.Flow,
				_ kubecloudscalerv1alpha3.FlowStatus,
			) error {
				return fmt.Errorf("boom")
			}
			h := handlers.NewStatusHandler(updater)

			err := h.Execute(reconCtx)

			Expect(err).To(HaveOccurred())
			Expect(shared.IsRecoverableError(err)).To(BeTrue())
		})
	})
})

// erroringListClient wraps a client.Client and fails every List call, so tests can exercise
// StatusHandler's error path when it cannot enumerate a Flow's children.
type erroringListClient struct {
	client.Client
}

func (e *erroringListClient) List(_ context.Context, _ client.ObjectList, _ ...client.ListOption) error {
	return fmt.Errorf("list failed")
}
