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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rs/zerolog"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/k8s/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/k8s/service/handlers"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/k8s/service/testutil"
	internalUtils "github.com/kubecloudscaler/kubecloudscaler/internal/utils"
	k8sUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/period"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/resources"
)

var (
	clickhouseInstallationsGVR = schema.GroupVersionResource{
		Group:    "clickhouse.altinity.com",
		Version:  "v1",
		Resource: "clickhouseinstallations",
	}
	clickhouseKeeperInstallationsGVR = schema.GroupVersionResource{
		Group:    "clickhouse-keeper.altinity.com",
		Version:  "v1",
		Resource: "clickhousekeeperinstallations",
	}
	scaledObjectsGVR = schema.GroupVersionResource{Group: "keda.sh", Version: "v1alpha1", Resource: "scaledobjects"}
)

func newAltinityDynamicClient() *dynamicfake.FakeDynamicClient {
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			clickhouseInstallationsGVR:       "ClickHouseInstallationList",
			clickhouseKeeperInstallationsGVR: "ClickHouseKeeperInstallationList",
			scaledObjectsGVR:                 "ScaledObjectList",
		},
	)
}

var _ = Describe("ScalingHandler", func() {
	var (
		handler  service.Handler
		reconCtx *service.ReconciliationContext
		logger   zerolog.Logger
		scheme   *runtime.Scheme
		scaler   *kubecloudscalerv1alpha3.K8s
	)

	BeforeEach(func() {
		handler = handlers.NewScalingHandler()
		logger = zerolog.Nop()
		scheme = runtime.NewScheme()
		Expect(kubecloudscalerv1alpha3.AddToScheme(scheme)).To(Succeed())

		scaler = &kubecloudscalerv1alpha3.K8s{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "test-scaler",
				Namespace: "default",
			},
			Spec: kubecloudscalerv1alpha3.K8sSpec{
				Resources: common.Resources{
					Types: []common.ResourceKind{common.ResourceDeployments},
				},
			},
		}

		mockK8sClient := fake.NewSimpleClientset()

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
			K8sClient: mockK8sClient,
			Period:    &period.Period{Name: "up", Type: common.PeriodTypeUp},
			ResourceConfig: resources.Config{
				K8s: &k8sUtils.Config{
					Client: mockK8sClient,
				},
			},
		}
	})

	Context("When resource configuration is valid", func() {
		It("should attempt to scale resources and continue", func() {
			nextCalled := false
			mockNext := &testutil.MockHandler{
				ExecuteFunc: func(ctx *service.ReconciliationContext) error {
					nextCalled = true
					return nil
				},
			}
			handler.SetNext(mockNext)

			err := handler.Execute(reconCtx)

			// Scaling may fail due to no actual resources, but handler should continue
			Expect(err).ToNot(HaveOccurred())
			Expect(nextCalled).To(BeTrue())
		})

	})

	Context("When no resource types are specified", func() {
		It("should default to deployment and attempt to scale", func() {
			scaler.Spec.Resources.Types = []common.ResourceKind{} // No types specified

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
			Expect(nextCalled).To(BeTrue())
		})
	})

	Context("When scaling operations produce results", func() {
		It("should continue chain and collect results", func() {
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
			// Results may be empty or nil if no resources are found, but chain should continue
			Expect(nextCalled).To(BeTrue())
		})
	})

	Context("When ClickHouse types are combined with app or HPA types", func() {
		BeforeEach(func() {
			reconCtx.ResourceConfig.K8s.DynamicClient = newAltinityDynamicClient()
			reconCtx.ResourceConfig.K8s.Namespaces = []string{"default"}
		})

		DescribeTable("AC19 accepts the combination and reports no failure",
			func(kinds []common.ResourceKind) {
				scaler.Spec.Resources.Types = kinds

				Expect(handler.Execute(reconCtx)).To(Succeed())

				Expect(reconCtx.FailedResults).To(BeEmpty())
			},
			Entry("AC19 deployments with altinity-clickhouse-installations",
				[]common.ResourceKind{common.ResourceDeployments, common.ResourceAltinityClickHouseInstallations}),
			Entry("AC19 scaledobjects with altinity-clickhouse-keeper-installations",
				[]common.ResourceKind{common.ResourceScaledObjects, common.ResourceAltinityClickHouseKeeperInstallations}),
		)

		It("AC19 control: deployments with scaledobjects is still rejected", func() {
			scaler.Spec.Resources.Types = []common.ResourceKind{common.ResourceDeployments, common.ResourceScaledObjects}

			err := handler.Execute(reconCtx)
			Expect(err).To(HaveOccurred())
			Expect(service.IsRecoverableError(err)).To(BeTrue())

			Expect(reconCtx.FailedResults).To(ConsistOf(common.ScalerStatusFailed{
				Kind:   "N/A",
				Name:   "N/A",
				Reason: internalUtils.ErrMixedAppsHPA.Error(),
			}))
		})
	})

	Context("When the Altinity CRDs are not installed", func() {
		It("AC20 reports one N/A failure and still processes the other types", func() {
			deployment := &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default"},
				Spec:       appsv1.DeploymentSpec{Replicas: ptr.To(int32(2))},
			}
			k8sClient := fake.NewSimpleClientset(deployment)
			dyn := newAltinityDynamicClient()
			dyn.PrependReactor("list", "clickhouseinstallations", func(_ k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, apierrors.NewNotFound(clickhouseInstallationsGVR.GroupResource(), "")
			})
			reconCtx.K8sClient = k8sClient
			reconCtx.ResourceConfig = resources.Config{K8s: &k8sUtils.Config{
				Client:        k8sClient,
				DynamicClient: dyn,
				Namespaces:    []string{"default"},
				Period: &period.Period{
					Name:      "down",
					Type:      common.PeriodTypeDown,
					IsActive:  true,
					StartTime: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
					EndTime:   time.Date(2024, 1, 1, 8, 0, 0, 0, time.UTC),
					Spec:      &common.RecurringPeriod{Timezone: ptr.To("UTC")},
				},
			}}
			scaler.Spec.Resources.Types = []common.ResourceKind{common.ResourceAltinityClickHouseInstallations, common.ResourceDeployments}

			err := handler.Execute(reconCtx)
			Expect(err).To(HaveOccurred())
			Expect(service.IsRecoverableError(err)).To(BeTrue())

			Expect(reconCtx.FailedResults).To(HaveLen(1))
			Expect(reconCtx.FailedResults[0].Kind).To(Equal(string(common.ResourceAltinityClickHouseInstallations)))
			Expect(reconCtx.FailedResults[0].Name).To(Equal("N/A"))
			Expect(reconCtx.FailedResults[0].Reason).ToNot(BeEmpty())
			Expect(reconCtx.SuccessResults).To(ContainElement(HaveField("Name", "web")))
		})
	})
})
