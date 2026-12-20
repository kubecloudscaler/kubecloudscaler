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

package v1alpha3

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
)

var _ = Describe("Flow Webhook Validation", func() {
	var (
		validator *FlowCustomValidator
		ctx       context.Context
	)

	BeforeEach(func() {
		validator = &FlowCustomValidator{}
		ctx = context.Background()
	})

	Context("When validating Flow creation", func() {
		It("should accept valid flow", func() {
			flow := &kubecloudscalerv1alpha3.Flow{
				Spec: kubecloudscalerv1alpha3.FlowSpec{
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
							Name: "test-period",
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday, common.DayTuesday},
									StartTime: "09:00",
									EndTime:   "17:00",
								},
							},
						},
					},
					Resources: kubecloudscalerv1alpha3.Resources{
						K8s: []kubecloudscalerv1alpha3.K8sResource{
							{
								Name: "test-k8s-resource",
								Resources: common.Resources{
									Types: []common.ResourceKind{common.ResourceDeployments},
								},
							},
						},
					},
					Flows: []kubecloudscalerv1alpha3.Flows{
						{
							PeriodName: "test-period",
							Resources: []kubecloudscalerv1alpha3.FlowResource{
								{
									Name:           "test-k8s-resource",
									StartTimeDelay: "5m",
								},
							},
						},
					},
				},
			}

			warnings, err := validator.ValidateCreate(ctx, flow)
			Expect(err).NotTo(HaveOccurred())
			Expect(warnings).To(BeNil())
		})

		It("should reject a GCP child without projectId", func() {
			flow := &kubecloudscalerv1alpha3.Flow{
				Spec: kubecloudscalerv1alpha3.FlowSpec{
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeDown,
							Name: "night",
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday},
									StartTime: "20:00",
									EndTime:   "23:00",
								},
							},
						},
					},
					Resources: kubecloudscalerv1alpha3.Resources{
						Gcp: []kubecloudscalerv1alpha3.GcpResource{
							{
								Name: "gcp-child",
								Resources: common.Resources{
									Types: []common.ResourceKind{common.ResourceVMInstances},
								},
							},
						},
					},
					Flows: []kubecloudscalerv1alpha3.Flows{
						{
							PeriodName: "night",
							Resources: []kubecloudscalerv1alpha3.FlowResource{
								{Name: "gcp-child", StartTimeDelay: "0m"},
							},
						},
					},
				},
			}

			_, err := validator.ValidateCreate(ctx, flow)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("projectId"))
		})

		It("should reject flow with duplicate period names", func() {
			flow := &kubecloudscalerv1alpha3.Flow{
				Spec: kubecloudscalerv1alpha3.FlowSpec{
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
							Name: "duplicate-name",
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday},
									StartTime: "09:00",
									EndTime:   "17:00",
								},
							},
						},
						{
							Type: common.PeriodTypeDown,
							Name: "duplicate-name", // Duplicate name
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayTuesday},
									StartTime: "09:00",
									EndTime:   "17:00",
								},
							},
						},
					},
				},
			}

			warnings, err := validator.ValidateCreate(ctx, flow)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("duplicate period name"))
			Expect(warnings).To(BeNil())
		})

		It("should reject flow with missing period names", func() {
			flow := &kubecloudscalerv1alpha3.Flow{
				Spec: kubecloudscalerv1alpha3.FlowSpec{
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
							// Name is nil
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday},
									StartTime: "09:00",
									EndTime:   "17:00",
								},
							},
						},
					},
				},
			}

			warnings, err := validator.ValidateCreate(ctx, flow)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("has no name"))
			Expect(warnings).To(BeNil())
		})

		It("should reject flow with duplicate K8s resource names", func() {
			flow := &kubecloudscalerv1alpha3.Flow{
				Spec: kubecloudscalerv1alpha3.FlowSpec{
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
							Name: "test-period",
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday},
									StartTime: "09:00",
									EndTime:   "17:00",
								},
							},
						},
					},
					Resources: kubecloudscalerv1alpha3.Resources{
						K8s: []kubecloudscalerv1alpha3.K8sResource{
							{
								Name: "duplicate-name",
								Resources: common.Resources{
									Types: []common.ResourceKind{common.ResourceDeployments},
								},
							},
							{
								Name: "duplicate-name", // Duplicate name
								Resources: common.Resources{
									Types: []common.ResourceKind{common.ResourceStatefulSets},
								},
							},
						},
					},
				},
			}

			warnings, err := validator.ValidateCreate(ctx, flow)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("duplicate K8s resource name"))
			Expect(warnings).To(BeNil())
		})

		It("should reject flow with cross-type resource name conflicts", func() {
			flow := &kubecloudscalerv1alpha3.Flow{
				Spec: kubecloudscalerv1alpha3.FlowSpec{
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
							Name: "test-period",
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday},
									StartTime: "09:00",
									EndTime:   "17:00",
								},
							},
						},
					},
					Resources: kubecloudscalerv1alpha3.Resources{
						K8s: []kubecloudscalerv1alpha3.K8sResource{
							{
								Name: "conflict-name",
								Resources: common.Resources{
									Types: []common.ResourceKind{common.ResourceDeployments},
								},
							},
						},
						Gcp: []kubecloudscalerv1alpha3.GcpResource{
							{
								Name: "conflict-name", // Same name as K8s resource
								Resources: common.Resources{
									Types: []common.ResourceKind{common.ResourceVMInstances},
								},
							},
						},
					},
				},
			}

			warnings, err := validator.ValidateCreate(ctx, flow)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("is used in both K8s and GCP resources"))
			Expect(warnings).To(BeNil())
		})

		It("should reject flow with timing constraints violation", func() {
			flow := &kubecloudscalerv1alpha3.Flow{
				Spec: kubecloudscalerv1alpha3.FlowSpec{
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
							Name: "short-period",
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday},
									StartTime: "09:00",
									EndTime:   "10:00", // 1 hour period
								},
							},
						},
					},
					Resources: kubecloudscalerv1alpha3.Resources{
						K8s: []kubecloudscalerv1alpha3.K8sResource{
							{
								Name: "test-k8s-resource",
								Resources: common.Resources{
									Types: []common.ResourceKind{common.ResourceDeployments},
								},
							},
						},
					},
					Flows: []kubecloudscalerv1alpha3.Flows{
						{
							PeriodName: "short-period",
							Resources: []kubecloudscalerv1alpha3.FlowResource{
								{
									Name:           "test-k8s-resource",
									StartTimeDelay: "70m", // Exceeds 1 hour period
								},
							},
						},
					},
				},
			}

			warnings, err := validator.ValidateCreate(ctx, flow)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("exceeds period duration"))
			Expect(warnings).To(BeNil())
		})

		It("should reject flow with invalid delay format", func() {
			flow := &kubecloudscalerv1alpha3.Flow{
				Spec: kubecloudscalerv1alpha3.FlowSpec{
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
							Name: "test-period",
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday},
									StartTime: "09:00",
									EndTime:   "17:00",
								},
							},
						},
					},
					Resources: kubecloudscalerv1alpha3.Resources{
						K8s: []kubecloudscalerv1alpha3.K8sResource{
							{
								Name: "test-k8s-resource",
								Resources: common.Resources{
									Types: []common.ResourceKind{common.ResourceDeployments},
								},
							},
						},
					},
					Flows: []kubecloudscalerv1alpha3.Flows{
						{
							PeriodName: "test-period",
							Resources: []kubecloudscalerv1alpha3.FlowResource{
								{
									Name:           "test-k8s-resource",
									StartTimeDelay: "invalid-duration", // Invalid format
								},
							},
						},
					},
				},
			}

			warnings, err := validator.ValidateCreate(ctx, flow)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("invalid delay format"))
			Expect(warnings).To(BeNil())
		})
	})

	Context("When validating Flow updates", func() {
		It("should accept valid flow update", func() {
			oldFlow := &kubecloudscalerv1alpha3.Flow{
				Spec: kubecloudscalerv1alpha3.FlowSpec{
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
							Name: "test-period",
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday},
									StartTime: "09:00",
									EndTime:   "17:00",
								},
							},
						},
					},
				},
			}

			newFlow := &kubecloudscalerv1alpha3.Flow{
				Spec: kubecloudscalerv1alpha3.FlowSpec{
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
							Name: "test-period",
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday, common.DayTuesday}, // Added Tuesday
									StartTime: "09:00",
									EndTime:   "17:00",
								},
							},
						},
					},
				},
			}

			warnings, err := validator.ValidateUpdate(ctx, oldFlow, newFlow)
			Expect(err).NotTo(HaveOccurred())
			Expect(warnings).To(BeNil())
		})

		It("should reject invalid flow update", func() {
			oldFlow := &kubecloudscalerv1alpha3.Flow{
				Spec: kubecloudscalerv1alpha3.FlowSpec{
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
							Name: "test-period",
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday},
									StartTime: "09:00",
									EndTime:   "17:00",
								},
							},
						},
					},
				},
			}

			newFlow := &kubecloudscalerv1alpha3.Flow{
				Spec: kubecloudscalerv1alpha3.FlowSpec{
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
							Name: "duplicate-name",
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday},
									StartTime: "09:00",
									EndTime:   "17:00",
								},
							},
						},
						{
							Type: common.PeriodTypeDown,
							Name: "duplicate-name", // Duplicate name
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayTuesday},
									StartTime: "09:00",
									EndTime:   "17:00",
								},
							},
						},
					},
				},
			}

			warnings, err := validator.ValidateUpdate(ctx, oldFlow, newFlow)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("duplicate period name"))
			Expect(warnings).To(BeNil())
		})
	})

	Context("When validating Flow deletion", func() {
		It("should always allow deletion", func() {
			flow := &kubecloudscalerv1alpha3.Flow{
				Spec: kubecloudscalerv1alpha3.FlowSpec{
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
							Name: "test-period",
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday},
									StartTime: "09:00",
									EndTime:   "17:00",
								},
							},
						},
					},
				},
			}

			warnings, err := validator.ValidateDelete(ctx, flow)
			Expect(err).NotTo(HaveOccurred())
			Expect(warnings).To(BeNil())
		})
	})

	// Note: "invalid object type" tests were removed as the typed interface
	// in controller-runtime v0.23.0+ enforces type safety at compile time.
})
