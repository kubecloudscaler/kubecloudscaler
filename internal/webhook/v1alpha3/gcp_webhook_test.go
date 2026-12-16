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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	gcpUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
)

// newGcpWithResources returns a minimal valid Gcp spec with the given resources.
func newGcpWithResources(res common.Resources) *kubecloudscalerv1alpha3.Gcp {
	return &kubecloudscalerv1alpha3.Gcp{
		Spec: kubecloudscalerv1alpha3.GcpSpec{
			Config: kubecloudscalerv1alpha3.GcpConfig{ProjectID: "my-project"},
			Periods: []common.ScalerPeriod{{
				Type: common.PeriodTypeDown,
				Time: common.TimePeriod{Recurring: &common.RecurringPeriod{
					Days:      []common.DayOfWeek{common.DaySaturday},
					StartTime: "00:00",
					EndTime:   "23:59",
				}},
			}},
			Resources: res,
		},
	}
}

var _ = Describe("Gcp resource selection validation", func() {
	validator := &GcpCustomValidator{}
	matchExpressions := &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
		{Key: "env", Operator: metav1.LabelSelectorOpExists},
	}}

	DescribeTable("rejects unsafe selections",
		func(res common.Resources, want error) {
			_, err := validator.ValidateCreate(context.Background(), newGcpWithResources(res))
			Expect(err).To(MatchError(want))
		},
		Entry("instance-group-managers without names or labelSelector",
			common.Resources{Types: []common.ResourceKind{common.ResourceInstanceGroupManagers}},
			gcpUtils.ErrMIGSelectionRequired),
		Entry("instance-group-managers with an empty labelSelector",
			common.Resources{
				Types:         []common.ResourceKind{common.ResourceInstanceGroupManagers},
				LabelSelector: &metav1.LabelSelector{},
			},
			gcpUtils.ErrMIGSelectionRequired),
		Entry("instance-group-managers with matchExpressions",
			common.Resources{
				Types:         []common.ResourceKind{common.ResourceInstanceGroupManagers},
				LabelSelector: matchExpressions,
			},
			gcpUtils.ErrMatchExpressionsUnsupported),
		Entry("vm-instances with matchExpressions",
			common.Resources{
				Types:         []common.ResourceKind{common.ResourceVMInstances},
				LabelSelector: matchExpressions,
			},
			gcpUtils.ErrMatchExpressionsUnsupported),
	)

	It("rejects names shared between instance-group-managers and another type", func() {
		_, err := validator.ValidateCreate(context.Background(), newGcpWithResources(common.Resources{
			Types: []common.ResourceKind{common.ResourceVMInstances, common.ResourceInstanceGroupManagers},
			Names: []string{"my-mig"},
		}))
		Expect(err).To(MatchError(ContainSubstring("cannot be shared between instance-group-managers")))
	})

	It("accepts instance-group-managers with labelSelector combined with vm-instances", func() {
		_, err := validator.ValidateCreate(context.Background(), newGcpWithResources(common.Resources{
			Types:         []common.ResourceKind{common.ResourceVMInstances, common.ResourceInstanceGroupManagers},
			LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "dev"}},
		}))
		Expect(err).NotTo(HaveOccurred())
	})
})

var _ = Describe("Gcp Webhook Validation", func() {
	var (
		validator *GcpCustomValidator
		ctx       context.Context
	)

	BeforeEach(func() {
		validator = &GcpCustomValidator{}
		ctx = context.Background()
	})

	Context("When validating Gcp creation", func() {
		It("should accept valid minimal spec", func() {
			gcp := &kubecloudscalerv1alpha3.Gcp{
				Spec: kubecloudscalerv1alpha3.GcpSpec{
					Config: kubecloudscalerv1alpha3.GcpConfig{
						ProjectID: "my-project",
					},
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday, common.DayTuesday},
									StartTime: "09:00",
									EndTime:   "17:00",
								},
							},
						},
					},
					Resources: common.Resources{
						Types: []common.ResourceKind{common.ResourceVMInstances},
					},
				},
			}

			warnings, err := validator.ValidateCreate(ctx, gcp)
			Expect(err).NotTo(HaveOccurred())
			Expect(warnings).To(BeNil())
		})

		It("should reject empty projectId", func() {
			gcp := &kubecloudscalerv1alpha3.Gcp{
				Spec: kubecloudscalerv1alpha3.GcpSpec{
					Config: kubecloudscalerv1alpha3.GcpConfig{
						ProjectID: "",
					},
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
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

			warnings, err := validator.ValidateCreate(ctx, gcp)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("config.projectId is required"))
			Expect(warnings).To(BeNil())
		})

		It("should reject empty periods", func() {
			gcp := &kubecloudscalerv1alpha3.Gcp{
				Spec: kubecloudscalerv1alpha3.GcpSpec{
					Config: kubecloudscalerv1alpha3.GcpConfig{
						ProjectID: "my-project",
					},
					Periods: []common.ScalerPeriod{},
				},
			}

			warnings, err := validator.ValidateCreate(ctx, gcp)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("at least one period is required"))
			Expect(warnings).To(BeNil())
		})

		It("should reject invalid period type", func() {
			gcp := &kubecloudscalerv1alpha3.Gcp{
				Spec: kubecloudscalerv1alpha3.GcpSpec{
					Config: kubecloudscalerv1alpha3.GcpConfig{
						ProjectID: "my-project",
					},
					Periods: []common.ScalerPeriod{
						{
							Type: "invalid",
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

			warnings, err := validator.ValidateCreate(ctx, gcp)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("type must be 'up' or 'down'"))
			Expect(warnings).To(BeNil())
		})
		It("should accept labelSelector alone on instance-group-managers (MIG discovery via instance labels)", func() {
			gcp := &kubecloudscalerv1alpha3.Gcp{
				Spec: kubecloudscalerv1alpha3.GcpSpec{
					Config: kubecloudscalerv1alpha3.GcpConfig{
						ProjectID: "my-project",
					},
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeDown,
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DaySaturday, common.DaySunday},
									StartTime: "00:00",
									EndTime:   "23:59",
								},
							},
						},
					},
					Resources: common.Resources{
						Types: []common.ResourceKind{common.ResourceInstanceGroupManagers},
						LabelSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{"lifecyclemanager": "kubecloudscaler"},
						},
					},
				},
			}

			warnings, err := validator.ValidateCreate(ctx, gcp)
			Expect(err).NotTo(HaveOccurred())
			Expect(warnings).To(BeNil())
		})

		It("should reject both names and labelSelector on instance-group-managers", func() {
			gcp := &kubecloudscalerv1alpha3.Gcp{
				Spec: kubecloudscalerv1alpha3.GcpSpec{
					Config: kubecloudscalerv1alpha3.GcpConfig{
						ProjectID: "my-project",
					},
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeDown,
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DaySaturday, common.DaySunday},
									StartTime: "00:00",
									EndTime:   "23:59",
								},
							},
						},
					},
					Resources: common.Resources{
						Types: []common.ResourceKind{common.ResourceInstanceGroupManagers},
						Names: []string{"my-mig"},
						LabelSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{"lifecyclemanager": "kubecloudscaler"},
						},
					},
				},
			}

			warnings, err := validator.ValidateCreate(ctx, gcp)
			Expect(err).To(HaveOccurred())
			Expect(err).To(MatchError(gcpUtils.ErrNamesAndLabelSelector))
			Expect(warnings).To(BeNil())
		})
	})

	Context("When validating Gcp updates", func() {
		It("should accept valid spec on update", func() {
			oldGcp := &kubecloudscalerv1alpha3.Gcp{
				Spec: kubecloudscalerv1alpha3.GcpSpec{
					Config: kubecloudscalerv1alpha3.GcpConfig{
						ProjectID: "my-project",
					},
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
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

			newGcp := &kubecloudscalerv1alpha3.Gcp{
				Spec: kubecloudscalerv1alpha3.GcpSpec{
					Config: kubecloudscalerv1alpha3.GcpConfig{
						ProjectID: "my-project",
					},
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeDown,
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DayMonday, common.DayFriday},
									StartTime: "18:00",
									EndTime:   "08:00",
								},
							},
						},
					},
				},
			}

			warnings, err := validator.ValidateUpdate(ctx, oldGcp, newGcp)
			Expect(err).NotTo(HaveOccurred())
			Expect(warnings).To(BeNil())
		})

		It("should reject both names and labelSelector on instance-group-managers update", func() {
			oldGcp := &kubecloudscalerv1alpha3.Gcp{
				Spec: kubecloudscalerv1alpha3.GcpSpec{
					Config: kubecloudscalerv1alpha3.GcpConfig{ProjectID: "my-project"},
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeDown,
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DaySaturday},
									StartTime: "00:00",
									EndTime:   "23:59",
								},
							},
						},
					},
					Resources: common.Resources{
						Types: []common.ResourceKind{common.ResourceInstanceGroupManagers},
						Names: []string{"my-mig"},
					},
				},
			}
			newGcp := oldGcp.DeepCopy()
			newGcp.Spec.Resources.LabelSelector = &metav1.LabelSelector{
				MatchLabels: map[string]string{"lifecyclemanager": "kubecloudscaler"},
			}

			warnings, err := validator.ValidateUpdate(ctx, oldGcp, newGcp)
			Expect(err).To(HaveOccurred())
			Expect(err).To(MatchError(gcpUtils.ErrNamesAndLabelSelector))
			Expect(warnings).To(BeNil())
		})

		It("should accept names-only instance-group-managers on update", func() {
			oldGcp := &kubecloudscalerv1alpha3.Gcp{
				Spec: kubecloudscalerv1alpha3.GcpSpec{
					Config: kubecloudscalerv1alpha3.GcpConfig{ProjectID: "my-project"},
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeDown,
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DaySaturday},
									StartTime: "00:00",
									EndTime:   "23:59",
								},
							},
						},
					},
				},
			}
			newGcp := oldGcp.DeepCopy()
			newGcp.Spec.Resources = common.Resources{
				Types: []common.ResourceKind{common.ResourceInstanceGroupManagers},
				Names: []string{"my-mig"},
			}

			warnings, err := validator.ValidateUpdate(ctx, oldGcp, newGcp)
			Expect(err).NotTo(HaveOccurred())
			Expect(warnings).To(BeNil())
		})

		It("should allow both names and labelSelector on vm-instances", func() {
			oldGcp := &kubecloudscalerv1alpha3.Gcp{
				Spec: kubecloudscalerv1alpha3.GcpSpec{
					Config: kubecloudscalerv1alpha3.GcpConfig{ProjectID: "my-project"},
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeDown,
							Time: common.TimePeriod{
								Recurring: &common.RecurringPeriod{
									Days:      []common.DayOfWeek{common.DaySaturday},
									StartTime: "00:00",
									EndTime:   "23:59",
								},
							},
						},
					},
				},
			}
			newGcp := oldGcp.DeepCopy()
			newGcp.Spec.Resources = common.Resources{
				Types: []common.ResourceKind{common.ResourceVMInstances},
				Names: []string{"vm-1"},
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"env": "dev"},
				},
			}

			warnings, err := validator.ValidateUpdate(ctx, oldGcp, newGcp)
			Expect(err).NotTo(HaveOccurred())
			Expect(warnings).To(BeNil())
		})
	})

	Context("When validating Gcp deletion", func() {
		It("should always allow deletion", func() {
			gcp := &kubecloudscalerv1alpha3.Gcp{
				Spec: kubecloudscalerv1alpha3.GcpSpec{
					Config: kubecloudscalerv1alpha3.GcpConfig{
						ProjectID: "my-project",
					},
					Periods: []common.ScalerPeriod{
						{
							Type: common.PeriodTypeUp,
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

			warnings, err := validator.ValidateDelete(ctx, gcp)
			Expect(err).NotTo(HaveOccurred())
			Expect(warnings).To(BeNil())
		})
	})
})
