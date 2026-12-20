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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rs/zerolog"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/gcp/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/gcp/service/handlers"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/shared"
	gcpUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

var _ = Describe("PeriodHandler", func() {
	var (
		logger        zerolog.Logger
		scheme        *runtime.Scheme
		periodHandler service.Handler
		reconCtx      *service.ReconciliationContext
		scaler        *kubecloudscalerv1alpha3.Gcp
	)

	BeforeEach(func() {
		logger = zerolog.Nop()
		scheme = runtime.NewScheme()
		Expect(kubecloudscalerv1alpha3.AddToScheme(scheme)).To(Succeed())

		scaler = &kubecloudscalerv1alpha3.Gcp{}
		scaler.SetName("test-scaler")
		scaler.SetNamespace("default")
		scaler.Spec.Config.ProjectID = "test-project"
		scaler.Spec.Config.Region = "us-central1"
		scaler.Spec.Config.DefaultPeriodType = "down"

		periodHandler = handlers.NewPeriodHandler()
	})

	Context("When an always-active period is configured", func() {
		BeforeEach(func() {
			// Every day across the full 24h window — eliminates time-based non-determinism.
			scaler.Spec.Periods = []common.ScalerPeriod{
				{
					Name: "always-up",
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
			}

			k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(scaler).Build()
			reconCtx = &service.ReconciliationContext{
				Ctx:       context.Background(),
				Request:   ctrl.Request{},
				Client:    k8sClient,
				Logger:    &logger,
				Scaler:    scaler,
				GCPClient: &gcpUtils.ClientSet{},
			}
		})

		It("should resolve the period and populate the context deterministically", func() {
			Expect(periodHandler.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.Period).ToNot(BeNil())
			Expect(reconCtx.Period.Name).To(Equal("always-up"))
			Expect(reconCtx.SkipRemaining).To(BeFalse())
		})

		It("should copy DryRun and WaitForOperation into the resource config", func() {
			scaler.Spec.DryRun = true
			scaler.Spec.Config.WaitForOperation = true

			Expect(periodHandler.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.ResourceConfig.GCP).ToNot(BeNil())
			Expect(reconCtx.ResourceConfig.GCP.DryRun).To(BeTrue())
			Expect(reconCtx.ResourceConfig.GCP.WaitForOperation).To(BeTrue())
		})
	})

	Context("When transitioning from an active period to noaction", func() {
		BeforeEach(func() {
			// Empty Spec.Periods forces SetActivePeriod to return the system-fallback noaction.
			// Status.CurrentPeriod captures the previous active period so prevPeriodName != "noaction".
			scaler.Spec.Periods = []common.ScalerPeriod{}
			scaler.Status = common.ScalerStatus{
				CurrentPeriod: &common.ScalerStatusPeriod{
					Name: "business-hours",
					Type: string(common.PeriodTypeUp),
				},
			}

			k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(scaler).Build()
			reconCtx = &service.ReconciliationContext{
				Ctx:       context.Background(),
				Request:   ctrl.Request{},
				Client:    k8sClient,
				Logger:    &logger,
				Scaler:    scaler,
				GCPClient: &gcpUtils.ClientSet{},
			}
		})

		It("should NOT skip remaining — scaling handler must run to restore resource state", func() {
			// Regression guard for the 4db0412 fix: prevPeriodName must be snapshotted BEFORE
			// SetActivePeriod rewrites status.CurrentPeriod. If the snapshot moves after the
			// call, every reconcile sees prevPeriodName == "noaction" and the chain skips
			// silently, leaving resources in the wrong state.
			Expect(periodHandler.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.SkipRemaining).To(BeFalse())
			Expect(reconCtx.Period).ToNot(BeNil())
			Expect(reconCtx.Period.Name).To(Equal("noaction"))
			Expect(reconCtx.Scaler.Status.CurrentPeriod).ToNot(BeNil())
			Expect(reconCtx.Scaler.Status.CurrentPeriod.Name).To(Equal("noaction"))
		})
	})

	Context("When period is 'noaction' and status matches", func() {
		BeforeEach(func() {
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

			// A true steady state: already noaction, observedGeneration equals generation, and
			// a Ready condition exists.
			scaler.Status = common.ScalerStatus{
				CurrentPeriod: &common.ScalerStatusPeriod{
					Name: "noaction",
					Type: "noaction",
				},
			}
			shared.ApplyScalerReady(&scaler.Status, scaler.Generation, "noaction", 0, 0)

			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:       context.Background(),
				Request:   ctrl.Request{},
				Client:    k8sClient,
				Logger:    &logger,
				Scaler:    scaler,
				GCPClient: &gcpUtils.ClientSet{},
			}
		})

		It("should skip remaining handlers", func() {
			err := periodHandler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.SkipRemaining).To(BeTrue())
		})

		It("should NOT skip when a user period is named 'noaction' but typed 'down' (Type-based comparison)", func() {
			scaler.Spec.Periods[0].Type = common.PeriodTypeDown
			scaler.Status.CurrentPeriod.Type = string(common.PeriodTypeDown)

			err := periodHandler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.SkipRemaining).To(BeFalse())
		})

		It("should NOT skip remaining when ShouldFinalize is true", func() {
			reconCtx.ShouldFinalize = true

			err := periodHandler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.SkipRemaining).To(BeFalse())
		})

		It("should NOT skip remaining when the previous noaction run reported failures", func() {
			scaler.Status.CurrentPeriod.Failed = []common.ScalerStatusFailed{
				{Kind: "vm-instances", Name: "vm-1", Reason: "operation failed"},
			}
			next := &nextSpy{}
			periodHandler.SetNext(next)

			err := periodHandler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.SkipRemaining).To(BeFalse())
			Expect(next.called).To(BeTrue())
		})
	})

	Context("When handling finalizer deletion", func() {
		BeforeEach(func() {
			scaler.Spec.Config.RestoreOnDelete = true
			scaler.Spec.Periods = []common.ScalerPeriod{
				{
					Name: "down",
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

			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:            context.Background(),
				Request:        ctrl.Request{},
				Client:         k8sClient,
				Logger:         &logger,
				Scaler:         scaler,
				GCPClient:      &gcpUtils.ClientSet{},
				ShouldFinalize: true, // Deletion in progress
			}
		})

		It("should succeed and keep the chain alive so the scaling handler can restore state", func() {
			Expect(periodHandler.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.SkipRemaining).To(BeFalse())
		})
	})

	Context("When period validation fails (invalid period spec)", func() {
		BeforeEach(func() {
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

			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				WithStatusSubresource(scaler).
				Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:       context.Background(),
				Request:   ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:    k8sClient,
				Logger:    &logger,
				Scaler:    scaler,
				GCPClient: &gcpUtils.ClientSet{},
			}
		})

		It("TestGcpPeriodInvalidSetsReady", func() {
			err := periodHandler.Execute(reconCtx)

			Expect(err).To(HaveOccurred())
			Expect(service.IsCriticalError(err)).To(BeTrue())

			persisted := &kubecloudscalerv1alpha3.Gcp{}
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
		var idle *kubecloudscalerv1alpha3.Gcp

		// idle is a scaler whose active period is the "noaction" fallback and whose previous
		// period was already noaction, so only the generation / Ready guard decides whether
		// the chain still runs.
		BeforeEach(func() {
			idle = scaler.DeepCopy()
			idle.Spec.Periods = nil
			idle.Status.CurrentPeriod = &common.ScalerStatusPeriod{Name: "noaction", Type: "noaction"}
		})

		runChain := func() *kubecloudscalerv1alpha3.Gcp {
			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(idle).
				WithStatusSubresource(idle).
				Build()
			reconCtx = &service.ReconciliationContext{
				Ctx:       context.Background(),
				Request:   ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:    k8sClient,
				Logger:    &logger,
				Scaler:    idle.DeepCopy(),
				GCPClient: &gcpUtils.ClientSet{},
			}

			periodHandler.SetNext(handlers.NewStatusHandler())
			Expect(periodHandler.Execute(reconCtx)).To(Succeed())

			persisted := &kubecloudscalerv1alpha3.Gcp{}
			Expect(k8sClient.Get(reconCtx.Ctx, reconCtx.Request.NamespacedName, persisted)).To(Succeed())
			return persisted
		}

		It("TestGcpIdleScalerObservedGenerationCatchesUp", func() {
			idle.Generation = 4
			shared.ApplyScalerReady(&idle.Status, 3, "noaction", 0, 0)

			persisted := runChain()

			Expect(persisted.Status.ObservedGeneration).To(Equal(int64(4)))
			cond := meta.FindStatusCondition(persisted.Status.Conditions, shared.ConditionTypeReady)
			Expect(cond).ToNot(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			Expect(cond.Reason).To(Equal(shared.ReasonNoAction))
			Expect(cond.ObservedGeneration).To(Equal(int64(4)))
		})

		It("writes Ready for an idle scaler that has none yet", func() {
			idle.Generation = 2
			idle.Status.ObservedGeneration = 2

			persisted := runChain()

			cond := meta.FindStatusCondition(persisted.Status.Conditions, shared.ConditionTypeReady)
			Expect(cond).ToNot(BeNil())
			Expect(cond.Reason).To(Equal(shared.ReasonNoAction))
		})

		It("TestGcpPeriodInvalidIdleScalerFlipsOnceSpecIsFixed", func() {
			idle.Generation = 3
			idle.Status.Comments = ptr.To("unable to load period")
			shared.ApplyScalerInvalid(&idle.Status, 2, "unable to load period")

			persisted := runChain()

			Expect(persisted.Status.ObservedGeneration).To(Equal(int64(3)))
			cond := meta.FindStatusCondition(persisted.Status.Conditions, shared.ConditionTypeReady)
			Expect(cond).ToNot(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			Expect(cond.Reason).To(Equal(shared.ReasonNoAction))
			Expect(persisted.Status.Comments).ToNot(BeNil())
			Expect(*persisted.Status.Comments).To(Equal("time period processed"))
		})

		It("recovers from a failed noaction restore, then skips the chain again", func() {
			idle.Generation = 4
			idle.Status.CurrentPeriod.Failed = []common.ScalerStatusFailed{
				{Kind: "vm-instances", Name: "vm-1", Reason: "operation failed"},
			}
			shared.ApplyScalerReady(&idle.Status, 4, "noaction", 0, 1)

			// The previous run left failures, so the chain runs and the successful retry
			// clears them: Ready flips to True/NoAction.
			persisted := runChain()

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
			periodHandler.SetNext(nil)

			Expect(periodHandler.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.SkipRemaining).To(BeTrue())
		})

		It("still skips the chain in a true steady state", func() {
			idle.Generation = 4
			shared.ApplyScalerReady(&idle.Status, 4, "noaction", 0, 0)
			reconCtx = &service.ReconciliationContext{
				Ctx:       context.Background(),
				Request:   ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:    fake.NewClientBuilder().WithScheme(scheme).WithObjects(idle).WithStatusSubresource(idle).Build(),
				Logger:    &logger,
				Scaler:    idle.DeepCopy(),
				GCPClient: &gcpUtils.ClientSet{},
			}
			periodHandler.SetNext(nil)

			Expect(periodHandler.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.SkipRemaining).To(BeTrue())
		})
	})

	Context("When a run-once period was already applied", func() {
		var (
			runOnce         *kubecloudscalerv1alpha3.Gcp
			initialResource string
		)

		BeforeEach(func() {
			runOnce = scaler.DeepCopy()
			runOnce.Generation = 5
			runOnce.Spec.Periods = []common.ScalerPeriod{
				{
					Name: "once-up",
					Type: common.PeriodTypeUp,
					Time: common.TimePeriod{
						Recurring: &common.RecurringPeriod{
							Days:      []common.DayOfWeek{common.DayAll},
							StartTime: "00:00",
							EndTime:   "23:59",
							Once:      ptr.To(true),
						},
					},
				},
			}

			active, err := periodPkg.New(&runOnce.Spec.Periods[0])
			Expect(err).ToNot(HaveOccurred())
			runOnce.Status.CurrentPeriod = &common.ScalerStatusPeriod{
				Name:       "once-up",
				Type:       string(common.PeriodTypeUp),
				SpecSHA:    active.Hash,
				Successful: []common.ScalerStatusSuccess{{Kind: "instance", Name: "vm-1"}},
			}
		})

		execute := func() *kubecloudscalerv1alpha3.Gcp {
			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(runOnce).
				WithStatusSubresource(runOnce).
				Build()
			reconCtx = &service.ReconciliationContext{
				Ctx:       context.Background(),
				Request:   ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:    k8sClient,
				Logger:    &logger,
				Scaler:    runOnce.DeepCopy(),
				GCPClient: &gcpUtils.ClientSet{},
			}

			stored := &kubecloudscalerv1alpha3.Gcp{}
			Expect(k8sClient.Get(reconCtx.Ctx, reconCtx.Request.NamespacedName, stored)).To(Succeed())
			initialResource = stored.ResourceVersion

			Expect(periodHandler.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.SkipRemaining).To(BeTrue())

			persisted := &kubecloudscalerv1alpha3.Gcp{}
			Expect(k8sClient.Get(reconCtx.Ctx, reconCtx.Request.NamespacedName, persisted)).To(Succeed())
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

		newContext := func(c client.Client) {
			reconCtx = &service.ReconciliationContext{
				Ctx:       context.Background(),
				Request:   ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:    c,
				Logger:    &logger,
				Scaler:    runOnce.DeepCopy(),
				GCPClient: &gcpUtils.ClientSet{},
			}
		}

		It("requeues the refresh soon when the status write fails", func() {
			shared.ApplyScalerReady(&runOnce.Status, 4, "up", 1, 0)
			newContext(fake.NewClientBuilder().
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
				Build())

			Expect(periodHandler.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.SkipRemaining).To(BeTrue())
			Expect(reconCtx.RequeueAfter).To(BeNumerically(">", 0))
			Expect(reconCtx.RequeueAfter).To(BeNumerically("<=", 5*time.Second))
		})

		It("does not publish the refresh when the stored generation is newer", func() {
			shared.ApplyScalerReady(&runOnce.Status, 4, "up", 1, 0)
			stored := runOnce.DeepCopy()
			stored.Generation = 6
			var patches int
			newContext(fake.NewClientBuilder().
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
				Build())

			Expect(periodHandler.Execute(reconCtx)).To(Succeed())
			Expect(patches).To(BeZero())
		})

		It("does not write when the status is already current", func() {
			shared.ApplyScalerReady(&runOnce.Status, 5, "up", 1, 0)

			persisted := execute()

			Expect(persisted.ResourceVersion).To(Equal(initialResource), "no status patch was sent")
		})
	})
})

// nextSpy records whether the handler chain reached it.
type nextSpy struct {
	called bool
}

func (n *nextSpy) Execute(_ *service.ReconciliationContext) error {
	n.called = true
	return nil
}

func (n *nextSpy) SetNext(_ service.Handler) {}
