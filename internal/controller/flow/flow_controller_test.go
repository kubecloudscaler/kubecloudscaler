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

package controller

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/event"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/shared"
)

func TestFlowController(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Flow Controller Suite")
}

// newWatchedChild builds a K8s child in the shape childEnqueuePredicate watches: a current
// period and a Ready condition, both of which collectChildResourceStatuses would read.
func newWatchedChild() *kubecloudscalerv1alpha3.K8s {
	return &kubecloudscalerv1alpha3.K8s{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "flow-demo-vms",
			Labels: map[string]string{"flow": "demo", "resource": "vms"},
		},
		Status: common.ScalerStatus{
			CurrentPeriod: &common.ScalerStatusPeriod{
				Type: "down",
				Name: "nightly",
			},
			Conditions: []metav1.Condition{
				{
					Type:   shared.ConditionTypeReady,
					Status: metav1.ConditionTrue,
					Reason: shared.ReasonPeriodApplied,
				},
			},
		},
	}
}

var _ = Describe("childEnqueuePredicate", func() {
	var pred interface {
		Update(event.UpdateEvent) bool
	}

	BeforeEach(func() {
		pred = childEnqueuePredicate()
	})

	It("TestChildStatusChangeEnqueuesFlow", func() {
		oldChild := newWatchedChild()
		newChild := newWatchedChild()
		// status.currentPeriod.failed grows; metadata.generation is unchanged on both.
		newChild.Status.CurrentPeriod.Failed = []common.ScalerStatusFailed{
			{Kind: "deployment", Name: "api", Reason: "boom"},
		}
		Expect(oldChild.Generation).To(Equal(newChild.Generation))

		Expect(pred.Update(event.UpdateEvent{ObjectOld: oldChild, ObjectNew: newChild})).To(BeTrue())
	})

	It("TestChildMetadataChangeIgnored", func() {
		oldChild := newWatchedChild()
		newChild := newWatchedChild()
		newChild.Annotations = map[string]string{"example.com/note": "unrelated"}

		Expect(pred.Update(event.UpdateEvent{ObjectOld: oldChild, ObjectNew: newChild})).To(BeFalse())
	})

	It("enqueues when only the successful count changes", func() {
		oldChild := newWatchedChild()
		newChild := newWatchedChild()
		newChild.Status.CurrentPeriod.Successful = []common.ScalerStatusSuccess{
			{Kind: "deployment", Name: "api"},
		}

		Expect(pred.Update(event.UpdateEvent{ObjectOld: oldChild, ObjectNew: newChild})).To(BeTrue())
	})

	It("enqueues when the child's metadata.generation changes", func() {
		oldChild := newWatchedChild()
		newChild := newWatchedChild()
		newChild.Generation = oldChild.Generation + 1

		Expect(pred.Update(event.UpdateEvent{ObjectOld: oldChild, ObjectNew: newChild})).To(BeTrue())
	})

	It("treats a Ready reason change as an enqueue-worthy update", func() {
		oldChild := newWatchedChild()
		newChild := newWatchedChild()
		newChild.Status.Conditions[0].Status = metav1.ConditionFalse
		newChild.Status.Conditions[0].Reason = shared.ReasonScalingFailed

		Expect(pred.Update(event.UpdateEvent{ObjectOld: oldChild, ObjectNew: newChild})).To(BeTrue())
	})

	It("does not enqueue when old and new are identical", func() {
		oldChild := newWatchedChild()
		newChild := newWatchedChild()

		Expect(pred.Update(event.UpdateEvent{ObjectOld: oldChild, ObjectNew: newChild})).To(BeFalse())
	})
})
