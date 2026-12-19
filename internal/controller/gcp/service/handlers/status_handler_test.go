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
	"fmt"
	"slices"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rs/zerolog"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/gcp/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/gcp/service/handlers"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/shared"
	"github.com/kubecloudscaler/kubecloudscaler/internal/utils"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

var _ = Describe("StatusHandler", func() {
	var (
		logger        zerolog.Logger
		scheme        *runtime.Scheme
		statusHandler service.Handler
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

		statusHandler = handlers.NewStatusHandler()
	})

	Context("When updating status with successful results", func() {
		BeforeEach(func() {
			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				WithStatusSubresource(scaler).
				Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:     context.Background(),
				Request: ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:  k8sClient,
				Logger:  &logger,
				Scaler:  scaler,
				SuccessResults: []common.ScalerStatusSuccess{
					{Name: "instance-1", Kind: "instance"},
				},
				FailedResults: []common.ScalerStatusFailed{},
			}
		})

		It("should update status successfully", func() {
			err := statusHandler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.RequeueAfter).To(Equal(utils.ReconcileSuccessDuration))
		})

	})

	Context("When updating status with failed results", func() {
		BeforeEach(func() {
			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				WithStatusSubresource(scaler).
				Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:            context.Background(),
				Request:        ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:         k8sClient,
				Logger:         &logger,
				Scaler:         scaler,
				SuccessResults: []common.ScalerStatusSuccess{},
				FailedResults: []common.ScalerStatusFailed{
					{Name: "instance-2", Kind: "instance", Reason: "API error"},
				},
			}
		})

		It("should update status with failures", func() {
			err := statusHandler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.RequeueAfter).To(Equal(utils.ReconcileSuccessDuration))
		})
	})

	Context("When handling finalizer cleanup", func() {
		BeforeEach(func() {
			// Add finalizer to scaler
			scaler.SetFinalizers([]string{handlers.ScalerFinalizer})

			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:            context.Background(),
				Request:        ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:         k8sClient,
				Logger:         &logger,
				Scaler:         scaler,
				ShouldFinalize: true, // Deletion in progress
			}
		})

		It("should remove finalizer", func() {
			err := statusHandler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
		})
	})

	Context("When client Patch fails during finalizer removal", func() {
		BeforeEach(func() {
			scaler.SetFinalizers([]string{handlers.ScalerFinalizer})

			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				WithInterceptorFuncs(interceptor.Funcs{
					Patch: func(
						ctx context.Context,
						c client.WithWatch,
						obj client.Object,
						patch client.Patch,
						opts ...client.PatchOption,
					) error {
						return fmt.Errorf("persistent patch failure")
					},
				}).
				Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:            context.Background(),
				Request:        ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:         k8sClient,
				Logger:         &logger,
				Scaler:         scaler,
				ShouldFinalize: true,
			}
		})

		It("should return a recoverable error and set RequeueAfter", func() {
			err := statusHandler.Execute(reconCtx)

			Expect(err).To(HaveOccurred())
			Expect(service.IsRecoverableError(err)).To(BeTrue())
			Expect(reconCtx.RequeueAfter).To(Equal(5 * time.Second))
		})
	})

	Context("When client Status Patch fails", func() {
		BeforeEach(func() {
			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				WithStatusSubresource(scaler).
				WithInterceptorFuncs(interceptor.Funcs{
					SubResourcePatch: func(
						_ context.Context,
						_ client.Client,
						_ string,
						_ client.Object,
						_ client.Patch,
						_ ...client.SubResourcePatchOption,
					) error {
						return fmt.Errorf("status patch failure")
					},
				}).
				Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:            context.Background(),
				Request:        ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:         k8sClient,
				Logger:         &logger,
				Scaler:         scaler,
				SuccessResults: []common.ScalerStatusSuccess{},
				FailedResults:  []common.ScalerStatusFailed{},
			}
		})

		It("should return a recoverable error and set RequeueAfter", func() {
			err := statusHandler.Execute(reconCtx)

			Expect(err).To(HaveOccurred())
			Expect(service.IsRecoverableError(err)).To(BeTrue())
			Expect(reconCtx.RequeueAfter).To(Equal(5 * time.Second))
		})
	})

	Context("DeepCopy isolation between snapshot and the fetched scaler", func() {
		It("writes the ctx-sourced Successful/Failed slices, not the server-side state", func() {
			// Pre-populate the server-side Status with different slice contents than what the
			// handler will write from ctx — a shallow *scaler.Status.CurrentPeriod copy would
			// alias the Successful/Failed slices and surface server state after the Get.
			serverScaler := scaler.DeepCopy()
			serverScaler.Status.CurrentPeriod = &common.ScalerStatusPeriod{
				Name:       "prior-period",
				Successful: []common.ScalerStatusSuccess{{Name: "stale-from-server", Kind: "instance"}},
				Failed:     []common.ScalerStatusFailed{{Name: "stale-failed", Kind: "instance", Reason: "old"}},
			}
			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(serverScaler).
				WithStatusSubresource(serverScaler).
				Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:     context.Background(),
				Request: ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:  k8sClient,
				Logger:  &logger,
				Scaler:  scaler,
				SuccessResults: []common.ScalerStatusSuccess{
					{Name: "fresh-success", Kind: "instance"},
				},
				FailedResults: []common.ScalerStatusFailed{},
			}

			Expect(statusHandler.Execute(reconCtx)).To(Succeed())

			persisted := &kubecloudscalerv1alpha3.Gcp{}
			Expect(k8sClient.Get(reconCtx.Ctx, reconCtx.Request.NamespacedName, persisted)).To(Succeed())
			Expect(persisted.Status.CurrentPeriod).ToNot(BeNil())
			Expect(persisted.Status.CurrentPeriod.Successful).To(ConsistOf(
				common.ScalerStatusSuccess{Name: "fresh-success", Kind: "instance"},
			))
			Expect(persisted.Status.CurrentPeriod.Failed).To(BeEmpty())

			// Mutate the ctx source after the write — persisted data must not shift (no alias).
			reconCtx.SuccessResults[0].Name = "mutated-after-write"
			Expect(persisted.Status.CurrentPeriod.Successful[0].Name).To(Equal("fresh-success"))
		})
	})

	Context("Retry-on-conflict when updating status", func() {
		It("retries once on a 409 and succeeds on the second Patch", func() {
			gvr := schema.GroupResource{Group: "kubecloudscaler.cloud", Resource: "gcps"}
			var calls int
			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				WithStatusSubresource(scaler).
				WithInterceptorFuncs(interceptor.Funcs{
					SubResourcePatch: func(
						ctx context.Context,
						c client.Client,
						_ string,
						obj client.Object,
						patch client.Patch,
						opts ...client.SubResourcePatchOption,
					) error {
						calls++
						if calls == 1 {
							return apierrors.NewConflict(gvr, obj.GetName(), fmt.Errorf("conflict"))
						}
						return c.Status().Patch(ctx, obj, patch, opts...)
					},
				}).
				Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:            context.Background(),
				Request:        ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:         k8sClient,
				Logger:         &logger,
				Scaler:         scaler,
				SuccessResults: []common.ScalerStatusSuccess{{Name: "ok", Kind: "instance"}},
				FailedResults:  []common.ScalerStatusFailed{},
			}

			Expect(statusHandler.Execute(reconCtx)).To(Succeed())

			persisted := &kubecloudscalerv1alpha3.Gcp{}
			Expect(k8sClient.Get(reconCtx.Ctx, reconCtx.Request.NamespacedName, persisted)).To(Succeed())
			Expect(persisted.Status.CurrentPeriod.Successful).To(ConsistOf(
				common.ScalerStatusSuccess{Name: "ok", Kind: "instance"},
			))
		})
	})

	Context("When the restoreOnDelete restore fails during deletion", func() {
		var failed []common.ScalerStatusFailed

		setupDeleting := func(deletedAt time.Time) {
			scaler.Spec.Config.RestoreOnDelete = true
			scaler.SetFinalizers([]string{handlers.ScalerFinalizer})
			scaler.SetDeletionTimestamp(&metav1.Time{Time: deletedAt})
			scaler.Generation = 5
			failed = []common.ScalerStatusFailed{{Kind: "vm-instances", Name: "vm-1", Reason: "operation failed"}}
			reconCtx = &service.ReconciliationContext{
				Ctx:            context.Background(),
				Request:        ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:         fake.NewClientBuilder().WithScheme(scheme).WithObjects(scaler).WithStatusSubresource(scaler).Build(),
				Logger:         &logger,
				Scaler:         scaler,
				ShouldFinalize: true,
				FailedResults:  failed,
			}
		}

		finalizerOnServer := func() bool {
			latest := &kubecloudscalerv1alpha3.Gcp{}
			Expect(reconCtx.Client.Get(reconCtx.Ctx, reconCtx.Request.NamespacedName, latest)).To(Succeed())
			return slices.Contains(latest.GetFinalizers(), handlers.ScalerFinalizer)
		}

		It("keeps the finalizer, reports the failure in status and requeues within the bound", func() {
			setupDeleting(time.Now())

			err := statusHandler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.RequeueAfter).To(Equal(utils.ReconcileSuccessDuration))
			Expect(finalizerOnServer()).To(BeTrue())
			latest := &kubecloudscalerv1alpha3.Gcp{}
			Expect(reconCtx.Client.Get(reconCtx.Ctx, reconCtx.Request.NamespacedName, latest)).To(Succeed())
			Expect(latest.Status.CurrentPeriod.Failed).To(Equal(failed))
			Expect(*latest.Status.Comments).To(ContainSubstring("restore on delete failed"))
			Expect(latest.Status.ObservedGeneration).To(Equal(int64(5)))
			cond := meta.FindStatusCondition(latest.Status.Conditions, shared.ConditionTypeReady)
			Expect(cond).NotTo(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionFalse))
			Expect(cond.Reason).To(Equal(shared.ReasonScalingFailed))
			Expect(cond.ObservedGeneration).To(Equal(int64(5)))
		})

		It("keeps the finalizer and requeues shortly when the stored generation is newer", func() {
			setupDeleting(time.Now())
			stored := scaler.DeepCopy()
			stored.Generation = 6

			var writes int
			reconCtx.Client = fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(stored).
				WithStatusSubresource(stored).
				WithInterceptorFuncs(interceptor.Funcs{
					Patch: func(
						ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption,
					) error {
						writes++
						return c.Patch(ctx, obj, patch, opts...)
					},
					SubResourcePatch: func(
						ctx context.Context, c client.Client, _ string, obj client.Object, patch client.Patch,
						opts ...client.SubResourcePatchOption,
					) error {
						writes++
						return c.Status().Patch(ctx, obj, patch, opts...)
					},
				}).
				Build()

			Expect(statusHandler.Execute(reconCtx)).To(Succeed())

			Expect(writes).To(BeZero(), "neither status nor finalizer may be written")
			Expect(reconCtx.RequeueAfter).To(Equal(shared.StaleGenerationRequeueAfter))
			Expect(finalizerOnServer()).To(BeTrue())
		})

		It("does not write again while the restore keeps failing the same way", func() {
			setupDeleting(time.Now())
			var patches int
			reconCtx.Client = fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				WithStatusSubresource(scaler).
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

			Expect(statusHandler.Execute(reconCtx)).To(Succeed())
			Expect(patches).To(Equal(1))

			reconCtx.RequeueAfter = 0
			Expect(statusHandler.Execute(reconCtx)).To(Succeed())
			Expect(patches).To(Equal(1), "the comment deadline derives from deletionTimestamp, so the status is unchanged")
		})

		It("removes the finalizer once the bound is reached", func() {
			setupDeleting(time.Now().Add(-utils.RestoreOnDeleteTimeout - time.Minute))

			Expect(statusHandler.Execute(reconCtx)).To(Succeed())
			Expect(slices.Contains(reconCtx.Scaler.GetFinalizers(), handlers.ScalerFinalizer)).To(BeFalse())
		})

		It("removes the finalizer when the restore succeeds", func() {
			setupDeleting(time.Now())
			reconCtx.FailedResults = nil

			Expect(statusHandler.Execute(reconCtx)).To(Succeed())
			Expect(slices.Contains(reconCtx.Scaler.GetFinalizers(), handlers.ScalerFinalizer)).To(BeFalse())
		})

		It("removes the finalizer when restoreOnDelete is disabled", func() {
			setupDeleting(time.Now())
			scaler.Spec.Config.RestoreOnDelete = false

			Expect(statusHandler.Execute(reconCtx)).To(Succeed())
			Expect(slices.Contains(reconCtx.Scaler.GetFinalizers(), handlers.ScalerFinalizer)).To(BeFalse())
		})

		It("keeps the finalizer and returns a recoverable error when the status write fails", func() {
			setupDeleting(time.Now())
			reconCtx.Client = fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				WithStatusSubresource(scaler).
				WithInterceptorFuncs(interceptor.Funcs{
					SubResourcePatch: func(
						_ context.Context,
						_ client.Client,
						_ string,
						_ client.Object,
						_ client.Patch,
						_ ...client.SubResourcePatchOption,
					) error {
						return fmt.Errorf("status patch failure")
					},
				}).
				Build()

			err := statusHandler.Execute(reconCtx)

			Expect(err).To(HaveOccurred())
			Expect(service.IsRecoverableError(err)).To(BeTrue())
			Expect(reconCtx.RequeueAfter).To(Equal(5 * time.Second))
			Expect(finalizerOnServer()).To(BeTrue())
		})

		It("returns nil without requeue when the scaler is gone", func() {
			setupDeleting(time.Now())
			reconCtx.Client = fake.NewClientBuilder().WithScheme(scheme).Build()

			Expect(statusHandler.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.RequeueAfter).To(BeZero())
		})
	})

	Context("When the scaler is deleted between Fetch and the finalizer-remove Patch", func() {
		It("completes without error (cleanup is idempotent)", func() {
			scaler.SetFinalizers([]string{handlers.ScalerFinalizer})
			// Fake client WITHOUT the scaler — any Get inside patchRemoveFinalizer returns NotFound.
			k8sClient := fake.NewClientBuilder().WithScheme(scheme).Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:            context.Background(),
				Request:        ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:         k8sClient,
				Logger:         &logger,
				Scaler:         scaler,
				ShouldFinalize: true,
			}

			err := statusHandler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.RequeueAfter).To(BeZero())
		})
	})

	Context("Retry-on-conflict when removing the finalizer", func() {
		It("retries once on a 409 and succeeds on the second Patch", func() {
			scaler.SetFinalizers([]string{handlers.ScalerFinalizer})
			now := metav1.Now()
			scaler.SetDeletionTimestamp(&now)

			gvr := schema.GroupResource{Group: "kubecloudscaler.cloud", Resource: "gcps"}
			var patchCalls int
			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				WithInterceptorFuncs(interceptor.Funcs{
					Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
						patchCalls++
						if patchCalls == 1 {
							return apierrors.NewConflict(gvr, obj.GetName(), fmt.Errorf("conflict"))
						}
						return c.Patch(ctx, obj, patch, opts...)
					},
				}).
				Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:            context.Background(),
				Request:        ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:         k8sClient,
				Logger:         &logger,
				Scaler:         scaler,
				ShouldFinalize: true,
			}

			Expect(statusHandler.Execute(reconCtx)).To(Succeed())
			Expect(patchCalls).To(Equal(2))
		})
	})

	Context("When both success and failed results exist", func() {
		BeforeEach(func() {
			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				WithStatusSubresource(scaler).
				Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:     context.Background(),
				Request: ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:  k8sClient,
				Logger:  &logger,
				Scaler:  scaler,
				SuccessResults: []common.ScalerStatusSuccess{
					{Name: "instance-1", Kind: "instance"},
					{Name: "instance-3", Kind: "instance"},
				},
				FailedResults: []common.ScalerStatusFailed{
					{Name: "instance-2", Kind: "instance", Reason: "timeout"},
				},
			}
		})

		It("should update status with both success and failures", func() {
			err := statusHandler.Execute(reconCtx)

			Expect(err).ToNot(HaveOccurred())
			Expect(reconCtx.RequeueAfter).To(Equal(utils.ReconcileSuccessDuration))
		})
	})

	Context("Ready condition and observedGeneration", func() {
		It("TestGcpStatusHandlerSetsReady", func() {
			scaler.Generation = 7
			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				WithStatusSubresource(scaler).
				Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:     context.Background(),
				Request: ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:  k8sClient,
				Logger:  &logger,
				Scaler:  scaler,
				Period:  &periodPkg.Period{Type: common.PeriodTypeDown, Name: "nightly-down"},
				SuccessResults: []common.ScalerStatusSuccess{
					{Kind: "instance", Name: "instance-1"},
				},
				FailedResults: []common.ScalerStatusFailed{},
			}

			Expect(statusHandler.Execute(reconCtx)).To(Succeed())

			persisted := &kubecloudscalerv1alpha3.Gcp{}
			Expect(k8sClient.Get(reconCtx.Ctx, reconCtx.Request.NamespacedName, persisted)).To(Succeed())
			Expect(persisted.Status.ObservedGeneration).To(Equal(scaler.Generation))

			cond := meta.FindStatusCondition(persisted.Status.Conditions, shared.ConditionTypeReady)
			Expect(cond).ToNot(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			Expect(cond.Reason).To(Equal(shared.ReasonPeriodApplied))
		})

		It("skips the status Patch when nothing changed", func() {
			var patches int
			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(scaler).
				WithStatusSubresource(scaler).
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
			reconCtx = &service.ReconciliationContext{
				Ctx:            context.Background(),
				Request:        ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:         k8sClient,
				Logger:         &logger,
				Scaler:         scaler,
				Period:         &periodPkg.Period{Type: common.PeriodTypeDown, Name: "nightly-down"},
				SuccessResults: []common.ScalerStatusSuccess{{Kind: "vm-instances", Name: "vm-1"}},
				FailedResults:  []common.ScalerStatusFailed{},
			}

			Expect(statusHandler.Execute(reconCtx)).To(Succeed())
			Expect(patches).To(Equal(1))

			Expect(statusHandler.Execute(reconCtx)).To(Succeed())
			Expect(patches).To(Equal(1), "the second run computes the same status and must not patch again")
		})

		It("returns nil without an error when the scaler is deleted before the status write", func() {
			reconCtx = &service.ReconciliationContext{
				Ctx:     context.Background(),
				Request: ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:  fake.NewClientBuilder().WithScheme(scheme).Build(),
				Logger:  &logger,
				Scaler:  scaler,
			}

			Expect(statusHandler.Execute(reconCtx)).To(Succeed())
		})

		It("requeues without writing or retrying when the stored generation is newer", func() {
			stored := scaler.DeepCopy()
			stored.Generation = 4
			scaler.Generation = 3

			var gets, patches int
			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(stored).
				WithStatusSubresource(stored).
				WithInterceptorFuncs(interceptor.Funcs{
					Get: func(
						ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption,
					) error {
						gets++
						return c.Get(ctx, key, obj, opts...)
					},
					SubResourcePatch: func(
						ctx context.Context, c client.Client, _ string, obj client.Object, patch client.Patch,
						opts ...client.SubResourcePatchOption,
					) error {
						patches++
						return c.Status().Patch(ctx, obj, patch, opts...)
					},
				}).
				Build()

			reconCtx = &service.ReconciliationContext{
				Ctx:     context.Background(),
				Request: ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-scaler", Namespace: "default"}},
				Client:  k8sClient,
				Logger:  &logger,
				Scaler:  scaler,
				Period:  &periodPkg.Period{Type: common.PeriodTypeDown, Name: "nightly-down"},
			}

			Expect(statusHandler.Execute(reconCtx)).To(Succeed())

			Expect(gets).To(Equal(1), "a stale generation must not burn the conflict retries")
			Expect(patches).To(BeZero())
			Expect(reconCtx.RequeueAfter).To(Equal(shared.StaleGenerationRequeueAfter))

			persisted := &kubecloudscalerv1alpha3.Gcp{}
			Expect(k8sClient.Get(reconCtx.Ctx, reconCtx.Request.NamespacedName, persisted)).To(Succeed())
			Expect(persisted.Status.ObservedGeneration).To(BeZero())
			Expect(persisted.Status.Conditions).To(BeEmpty())
		})
	})
})
