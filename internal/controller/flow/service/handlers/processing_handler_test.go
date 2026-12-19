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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rs/zerolog"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/flow/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/flow/service/handlers"
)

// stubProcessor returns a preset error or nil from ProcessFlow.
type stubProcessor struct {
	err error
}

func (s *stubProcessor) ProcessFlow(_ context.Context, _ *kubecloudscalerv1alpha3.Flow) error {
	return s.err
}

// recordingHandler captures whether its Execute was invoked and a snapshot of the context
// at the time of invocation, so tests can assert the chain continued past the previous
// handler with the expected state.
type recordingHandler struct {
	called      bool
	seenProcErr error
}

func (r *recordingHandler) Execute(ctx *service.FlowReconciliationContext) error {
	r.called = true
	r.seenProcErr = ctx.ProcessingError
	return nil
}

func (r *recordingHandler) SetNext(_ service.Handler) {}

var _ = Describe("ProcessingHandler", func() {
	var (
		logger   zerolog.Logger
		reconCtx *service.FlowReconciliationContext
	)

	BeforeEach(func() {
		logger = zerolog.Nop()
		reconCtx = &service.FlowReconciliationContext{
			Ctx:    context.Background(),
			Logger: &logger,
			Flow:   &kubecloudscalerv1alpha3.Flow{ObjectMeta: metav1.ObjectMeta{Name: "test-flow"}},
		}
	})

	Context("When ProcessFlow succeeds", func() {
		It("leaves ProcessingError nil", func() {
			h := handlers.NewProcessingHandler(&stubProcessor{})

			Expect(h.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.ProcessingError).ToNot(HaveOccurred())
		})
	})

	Context("When ProcessFlow returns a ValidationError", func() {
		It("stores the ValidationError, with its Reason, in ProcessingError", func() {
			h := handlers.NewProcessingHandler(&stubProcessor{
				err: service.NewValidationError(service.ReasonUnknownPeriod,
					fmt.Errorf("period foo referenced in flows but not defined")),
			})

			Expect(h.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.ProcessingError).To(HaveOccurred())
			Expect(service.IsValidationError(reconCtx.ProcessingError)).To(BeTrue())
			validationErr, ok := service.AsValidationError(reconCtx.ProcessingError)
			Expect(ok).To(BeTrue())
			Expect(validationErr.Reason).To(Equal(service.ReasonUnknownPeriod))
		})
	})

	Context("When ProcessFlow returns a transient error", func() {
		It("stores a non-validation ProcessingError", func() {
			h := handlers.NewProcessingHandler(&stubProcessor{err: fmt.Errorf("API down")})

			Expect(h.Execute(reconCtx)).To(Succeed())
			Expect(reconCtx.ProcessingError).To(HaveOccurred())
			Expect(service.IsValidationError(reconCtx.ProcessingError)).To(BeFalse())
		})
	})

	Context("Chain continuation contract", func() {
		It("invokes the next handler after a processing failure (does not short-circuit)", func() {
			h := handlers.NewProcessingHandler(&stubProcessor{
				err: service.NewValidationError(service.ReasonUnknownPeriod,
					fmt.Errorf("period foo referenced in flows but not defined")),
			})
			next := &recordingHandler{}
			h.SetNext(next)

			Expect(h.Execute(reconCtx)).To(Succeed())
			Expect(next.called).To(BeTrue())
			Expect(next.seenProcErr).To(HaveOccurred())
		})

		It("invokes the next handler after a success", func() {
			h := handlers.NewProcessingHandler(&stubProcessor{})
			next := &recordingHandler{}
			h.SetNext(next)

			Expect(h.Execute(reconCtx)).To(Succeed())
			Expect(next.called).To(BeTrue())
			Expect(next.seenProcErr).ToNot(HaveOccurred())
		})
	})
})
