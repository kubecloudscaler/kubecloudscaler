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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rs/zerolog"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/k8s/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/k8s/service/handlers"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/k8s/service/testutil"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/shared"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

var _ = Describe("PeriodHandler", func() {
	var (
		handler  service.Handler
		reconCtx *service.ReconciliationContext
		logger   zerolog.Logger
		scheme   *runtime.Scheme
		scaler   *kubecloudscalerv1alpha3.K8s
	)

	BeforeEach(func() {
		handler = handlers.NewPeriodHandler()
		logger = zerolog.Nop()
		scheme = runtime.NewScheme()
		Expect(kubecloudscalerv1alpha3.AddToScheme(scheme)).To(Succeed())

		// Period spans every day across the full 24h window so it is always active
		// regardless of when the test runs — eliminates time-based non-determinism.
		scaler = &kubecloudscalerv1alpha3.K8s{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "test-scaler",
				Namespace: "default",
			},
			Spec: kubecloudscalerv1alpha3.K8sSpec{
				Periods: []common.ScalerPeriod{
					{
						Name: "test-period",
						Type: common.PeriodTypeUp,
						Time: common.TimePeriod{
							Recurring: &common.RecurringPeriod{
								Days:      []common.DayOfWeek{common.DayAll},
								StartTime: "00:00",
								EndTime:   "23:59",
								Once:      ptr.To(false),
							},
						},
					},
				},
			},
		}

		reconCtx = &service.ReconciliationContext{
			Ctx: context.Background(),
			Request: ctrl.Request{
				NamespacedName: types.NamespacedName{
					Name:      "test-scaler",
					Namespace: "default",
				},
			},
			Client:    fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(scaler).Build(),
			Logger:    &logger,
			Scaler:    scaler,
			K8sClient: fake.NewSimpleClientset(), // Mock K8s client
		}
	})

	Context("When an always-active period is configured", func() {
		It("should resolve the period and chain to the next handler", func() {
			nextCalled := false
			handler.SetNext(&testutil.MockHandler{
				ExecuteFunc: func(ctx *service.ReconciliationContext) error {
					nextCalled = true
					return nil
				},
			})

			err := handler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.Period).ToNot(BeNil())
			Expect(reconCtx.Period.Name).To(Equal("test-period"))
			Expect(reconCtx.SkipRemaining).To(BeFalse())
			Expect(nextCalled).To(BeTrue())
		})

		It("should propagate DryRun through the reconciliation context", func() {
			scaler.Spec.DryRun = true

			Expect(handler.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.ResourceConfig.K8s).ToNot(BeNil())
			Expect(reconCtx.Scaler.Spec.DryRun).To(BeTrue())
		})
	})

	Context("When noaction period is detected", func() {
		BeforeEach(func() {
			// A true steady state: already noaction, observedGeneration equals generation, and
			// a Ready condition exists.
			scaler.Status.CurrentPeriod = &common.ScalerStatusPeriod{
				Name: "noaction",
				Type: "noaction",
			}
			shared.ApplyScalerReady(&scaler.Status, scaler.Generation, "noaction", 0, 0)
			scaler.Spec.Periods = []common.ScalerPeriod{
				{
					Name: "noaction",
					Type: "noaction",
					Time: common.TimePeriod{
						Recurring: &common.RecurringPeriod{
							Days:      []common.DayOfWeek{common.DayAll},
							StartTime: "00:00",
							EndTime:   "23:59",
							Once:      ptr.To(false),
						},
					},
				},
			}
		})

		It("should set SkipRemaining when current period is noaction", func() {
			nextCalled := false
			mockNext := &testutil.MockHandler{
				ExecuteFunc: func(ctx *service.ReconciliationContext) error {
					nextCalled = true
					return nil
				},
			}
			handler.SetNext(mockNext)

			err := handler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.SkipRemaining).To(BeTrue())
			Expect(nextCalled).To(BeFalse())
		})

		It("should NOT skip remaining when ShouldFinalize is true", func() {
			reconCtx.ShouldFinalize = true

			nextCalled := false
			mockNext := &testutil.MockHandler{
				ExecuteFunc: func(ctx *service.ReconciliationContext) error {
					nextCalled = true
					return nil
				},
			}
			handler.SetNext(mockNext)

			err := handler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.SkipRemaining).To(BeFalse())
			Expect(nextCalled).To(BeTrue())
		})

		It("should NOT skip remaining when the previous noaction run reported failures", func() {
			scaler.Status.CurrentPeriod.Failed = []common.ScalerStatusFailed{
				{Kind: "deployments", Name: "app", Reason: "conflict"},
			}

			nextCalled := false
			handler.SetNext(&testutil.MockHandler{
				ExecuteFunc: func(ctx *service.ReconciliationContext) error {
					nextCalled = true
					return nil
				},
			})

			err := handler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.SkipRemaining).To(BeFalse())
			Expect(nextCalled).To(BeTrue())
		})
	})

	Context("When period validation fails (invalid period spec)", func() {
		It("returns a CriticalError AND persists status.comments so operators see why", func() {
			scaler.Spec.Periods = []common.ScalerPeriod{
				{
					Name: "broken",
					Type: common.PeriodTypeUp,
					Time: common.TimePeriod{
						Recurring: &common.RecurringPeriod{
							Days:      []common.DayOfWeek{common.DayAll},
							StartTime: "not-a-time",
							EndTime:   "also-broken",
							Once:      ptr.To(false),
						},
					},
				},
			}
			reconCtx.Client = fakeclient.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				WithStatusSubresource(scaler).
				Build()
			reconCtx.Scaler = scaler

			err := handler.Execute(reconCtx)

			Expect(err).To(HaveOccurred())
			Expect(service.IsCriticalError(err)).To(BeTrue())

			persisted := &kubecloudscalerv1alpha3.K8s{}
			Expect(reconCtx.Client.Get(reconCtx.Ctx, reconCtx.Request.NamespacedName, persisted)).To(Succeed())
			Expect(persisted.Status.Comments).ToNot(BeNil(),
				"status.comments must be persisted before CriticalError short-circuits the chain")
			Expect(*persisted.Status.Comments).ToNot(BeEmpty())
		})

		It("TestPeriodInvalidSetsReady", func() {
			scaler.Spec.Periods = []common.ScalerPeriod{
				{
					Name: "broken",
					Type: common.PeriodTypeUp,
					Time: common.TimePeriod{
						Recurring: &common.RecurringPeriod{
							Days:      []common.DayOfWeek{common.DayAll},
							StartTime: "not-a-time",
							EndTime:   "also-broken",
							Once:      ptr.To(false),
						},
					},
				},
			}
			reconCtx.Client = fakeclient.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				WithStatusSubresource(scaler).
				Build()
			reconCtx.Scaler = scaler

			err := handler.Execute(reconCtx)

			Expect(err).To(HaveOccurred())
			Expect(service.IsCriticalError(err)).To(BeTrue())

			persisted := &kubecloudscalerv1alpha3.K8s{}
			Expect(reconCtx.Client.Get(reconCtx.Ctx, reconCtx.Request.NamespacedName, persisted)).To(Succeed())
			Expect(persisted.Status.Comments).ToNot(BeNil())
			Expect(*persisted.Status.Comments).ToNot(BeEmpty())

			cond := meta.FindStatusCondition(persisted.Status.Conditions, shared.ConditionTypeReady)
			Expect(cond).ToNot(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionFalse))
			Expect(cond.Reason).To(Equal(shared.ReasonPeriodInvalid))
			// The message is the evaluation error text, not an empty success/failure count.
			Expect(cond.Message).To(Equal(*persisted.Status.Comments))
			Expect(cond.Message).To(ContainSubstring("unable to load period"))
			Expect(cond.Message).ToNot(ContainSubstring("0 succeeded"))
		})
	})

	Context("When the scaler is idle but its status is stale", func() {
		// idleScaler is a scaler whose active period is the "noaction" fallback and whose
		// previous period type was already noaction, so only the generation / Ready guard
		// decides whether the chain still runs.
		idleScaler := func(generation int64) *kubecloudscalerv1alpha3.K8s {
			idle := scaler.DeepCopy()
			idle.Generation = generation
			idle.Spec.Periods = nil
			idle.Status.CurrentPeriod = &common.ScalerStatusPeriod{Name: "noaction", Type: "noaction"}
			return idle
		}

		runChain := func(idle *kubecloudscalerv1alpha3.K8s) (*kubecloudscalerv1alpha3.K8s, error) {
			reconCtx.Client = fakeclient.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(idle).
				WithStatusSubresource(idle).
				Build()
			reconCtx.Scaler = idle.DeepCopy()

			handler.SetNext(handlers.NewStatusHandler())
			err := handler.Execute(reconCtx)

			persisted := &kubecloudscalerv1alpha3.K8s{}
			Expect(reconCtx.Client.Get(reconCtx.Ctx, reconCtx.Request.NamespacedName, persisted)).To(Succeed())
			return persisted, err
		}

		It("TestIdleScalerObservedGenerationCatchesUp", func() {
			idle := idleScaler(4)
			shared.ApplyScalerReady(&idle.Status, 3, "noaction", 0, 0)

			persisted, err := runChain(idle)

			Expect(err).ToNot(HaveOccurred())
			Expect(persisted.Status.ObservedGeneration).To(Equal(int64(4)))
			cond := meta.FindStatusCondition(persisted.Status.Conditions, shared.ConditionTypeReady)
			Expect(cond).ToNot(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			Expect(cond.Reason).To(Equal(shared.ReasonNoAction))
			Expect(cond.ObservedGeneration).To(Equal(int64(4)))
		})

		It("writes Ready for an idle scaler that has none yet", func() {
			idle := idleScaler(2)
			idle.Status.ObservedGeneration = 2

			persisted, err := runChain(idle)

			Expect(err).ToNot(HaveOccurred())
			cond := meta.FindStatusCondition(persisted.Status.Conditions, shared.ConditionTypeReady)
			Expect(cond).ToNot(BeNil())
			Expect(cond.Reason).To(Equal(shared.ReasonNoAction))
		})

		It("TestPeriodInvalidIdleScalerFlipsOnceSpecIsFixed", func() {
			idle := idleScaler(3)
			idle.Status.Comments = ptr.To("unable to load period")
			shared.ApplyScalerInvalid(&idle.Status, 2, "unable to load period")

			persisted, err := runChain(idle)

			Expect(err).ToNot(HaveOccurred())
			Expect(persisted.Status.ObservedGeneration).To(Equal(int64(3)))
			cond := meta.FindStatusCondition(persisted.Status.Conditions, shared.ConditionTypeReady)
			Expect(cond).ToNot(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			Expect(cond.Reason).To(Equal(shared.ReasonNoAction))
			Expect(persisted.Status.Comments).ToNot(BeNil())
			Expect(*persisted.Status.Comments).To(Equal("time period processed"))
		})

		It("recovers from a failed noaction restore, then skips the chain again", func() {
			idle := idleScaler(4)
			idle.Status.CurrentPeriod.Failed = []common.ScalerStatusFailed{
				{Kind: "deployments", Name: "app", Reason: "conflict"},
			}
			shared.ApplyScalerReady(&idle.Status, 4, "noaction", 0, 1)

			// The previous run left failures, so the chain runs and the successful retry
			// clears them: Ready flips to True/NoAction.
			persisted, err := runChain(idle)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.SkipRemaining).To(BeFalse())
			Expect(persisted.Status.CurrentPeriod.Failed).To(BeEmpty())
			cond := meta.FindStatusCondition(persisted.Status.Conditions, shared.ConditionTypeReady)
			Expect(cond).ToNot(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			Expect(cond.Reason).To(Equal(shared.ReasonNoAction))

			// The next reconcile is a true steady state and skips the chain.
			reconCtx.Scaler = persisted.DeepCopy()
			reconCtx.SkipRemaining = false
			reconCtx.RequeueAfter = 0
			nextCalled := false
			handler.SetNext(&testutil.MockHandler{
				ExecuteFunc: func(_ *service.ReconciliationContext) error {
					nextCalled = true
					return nil
				},
			})

			Expect(handler.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.SkipRemaining).To(BeTrue())
			Expect(nextCalled).To(BeFalse())
		})

		It("still skips the chain in a true steady state", func() {
			idle := idleScaler(4)
			shared.ApplyScalerReady(&idle.Status, 4, "noaction", 0, 0)
			reconCtx.Scaler = idle

			nextCalled := false
			handler.SetNext(&testutil.MockHandler{
				ExecuteFunc: func(_ *service.ReconciliationContext) error {
					nextCalled = true
					return nil
				},
			})

			Expect(handler.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.SkipRemaining).To(BeTrue())
			Expect(nextCalled).To(BeFalse())
		})
	})

	Context("When a run-once period was already applied", func() {
		var (
			runOnce         *kubecloudscalerv1alpha3.K8s
			initialResource string
		)

		BeforeEach(func() {
			runOnce = scaler.DeepCopy()
			runOnce.Generation = 5
			runOnce.Spec.Periods[0].Time.Recurring.Once = ptr.To(true)

			active, err := periodPkg.New(&runOnce.Spec.Periods[0])
			Expect(err).ToNot(HaveOccurred())
			runOnce.Status.CurrentPeriod = &common.ScalerStatusPeriod{
				Name:       "test-period",
				Type:       string(common.PeriodTypeUp),
				SpecSHA:    active.Hash,
				Successful: []common.ScalerStatusSuccess{{Kind: "deployment", Name: "api"}},
			}
		})

		execute := func() *kubecloudscalerv1alpha3.K8s {
			reconCtx.Client = fakeclient.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(runOnce).
				WithStatusSubresource(runOnce).
				Build()
			reconCtx.Scaler = runOnce.DeepCopy()

			stored := &kubecloudscalerv1alpha3.K8s{}
			Expect(reconCtx.Client.Get(reconCtx.Ctx, reconCtx.Request.NamespacedName, stored)).To(Succeed())
			initialResource = stored.ResourceVersion

			Expect(handler.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.SkipRemaining).To(BeTrue())
			Expect(reconCtx.RequeueAfter).To(BeNumerically(">", 0))

			persisted := &kubecloudscalerv1alpha3.K8s{}
			Expect(reconCtx.Client.Get(reconCtx.Ctx, reconCtx.Request.NamespacedName, persisted)).To(Succeed())
			return persisted
		}

		It("refreshes observedGeneration and Ready when the status is stale", func() {
			shared.ApplyScalerReady(&runOnce.Status, 4, "up", 1, 0)

			persisted := execute()

			Expect(persisted.Status.ObservedGeneration).To(Equal(int64(5)))
			cond := meta.FindStatusCondition(persisted.Status.Conditions, shared.ConditionTypeReady)
			Expect(cond).ToNot(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			Expect(cond.Reason).To(Equal(shared.ReasonPeriodApplied))
			Expect(cond.ObservedGeneration).To(Equal(int64(5)))
			// The applied results are kept: the period is not scaled again.
			Expect(persisted.Status.CurrentPeriod).ToNot(BeNil())
			Expect(persisted.Status.CurrentPeriod.Successful).To(HaveLen(1))
		})

		It("requeues the refresh soon when the status write fails", func() {
			shared.ApplyScalerReady(&runOnce.Status, 4, "up", 1, 0)
			reconCtx.Client = fakeclient.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(runOnce).
				WithStatusSubresource(runOnce).
				WithInterceptorFuncs(interceptor.Funcs{
					SubResourcePatch: func(
						_ context.Context, _ client.Client, _ string, _ client.Object, _ client.Patch,
						_ ...client.SubResourcePatchOption,
					) error {
						return errors.New("status patch failure")
					},
				}).
				Build()
			reconCtx.Scaler = runOnce.DeepCopy()

			Expect(handler.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.SkipRemaining).To(BeTrue())
			Expect(reconCtx.RequeueAfter).To(Equal(shared.TransientRequeueAfter))
		})

		It("does not publish the refresh when the stored generation is newer", func() {
			shared.ApplyScalerReady(&runOnce.Status, 4, "up", 1, 0)
			stored := runOnce.DeepCopy()
			stored.Generation = 6
			var patches int
			reconCtx.Client = fakeclient.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(stored).
				WithStatusSubresource(stored).
				WithInterceptorFuncs(interceptor.Funcs{
					SubResourcePatch: func(
						ctx context.Context, c client.Client, _ string, obj client.Object, patch client.Patch,
						opts ...client.SubResourcePatchOption,
					) error {
						patches++
						return c.Status().Patch(ctx, obj, patch, opts...)
					},
				}).
				Build()
			reconCtx.Scaler = runOnce.DeepCopy()

			Expect(handler.Execute(reconCtx)).To(Succeed())
			Expect(patches).To(BeZero())
		})

		It("does not write when the status is already current", func() {
			shared.ApplyScalerReady(&runOnce.Status, 5, "up", 1, 0)

			persisted := execute()

			Expect(persisted.ResourceVersion).To(Equal(initialResource), "no status patch was sent")
		})
	})

	Context("When the previous period name collides with 'noaction' but its Type is not", func() {
		It("should not skip remaining (Type-based comparison, not Name)", func() {
			// A user legitimately creates a period literally named "noaction" but typed "down".
			// The system must not confuse it for the fallback noaction period.
			scaler.Status.CurrentPeriod = &common.ScalerStatusPeriod{
				Name: "noaction",
				Type: string(common.PeriodTypeDown),
			}
			scaler.Spec.Periods = []common.ScalerPeriod{
				{
					Name: "noaction",
					Type: common.PeriodTypeDown,
					Time: common.TimePeriod{
						Recurring: &common.RecurringPeriod{
							Days:      []common.DayOfWeek{common.DayAll},
							StartTime: "00:00",
							EndTime:   "23:59",
							Once:      ptr.To(false),
						},
					},
				},
			}

			nextCalled := false
			handler.SetNext(&testutil.MockHandler{
				ExecuteFunc: func(ctx *service.ReconciliationContext) error {
					nextCalled = true
					return nil
				},
			})

			err := handler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.SkipRemaining).To(BeFalse())
			Expect(nextCalled).To(BeTrue())
		})
	})
})
