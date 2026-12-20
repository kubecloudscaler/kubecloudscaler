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

package handlers

import (
	"context"
	"errors"
	"fmt"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/gcp/service"
	gcpUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/resources"
)

// ScalingHandler scales GCP resources based on the current period.
// This handler performs the actual resource scaling operations.
//
// Responsibilities:
//   - Validate and filter resource types
//   - Scale each resource type according to period configuration
//   - Collect success and failure results
//   - Continue chain even if individual resources fail (tracked in FailedResults)
//
// Error Handling:
//   - Individual resource failures: Continue chain, track in FailedResults
//   - Critical failures: Should be rare, most scaling errors are recoverable
type ScalingHandler struct {
	next service.Handler
}

// NewScalingHandler creates a new resource scaling handler.
func NewScalingHandler() service.Handler {
	return &ScalingHandler{}
}

// Execute implements the Handler interface.
// It scales GCP resources based on the current period configuration.
func (h *ScalingHandler) Execute(ctx *service.ReconciliationContext) error {
	if ctx.SkipScaling {
		return executeNext(ctx, h.next)
	}

	var (
		successResults []common.ScalerStatusSuccess
		failedResults  []common.ScalerStatusFailed
		errs           []error
	)

	resourceList := validResourceList(ctx.Scaler)
	for _, resource := range resourceList {
		if err := h.processResource(ctx, resource, &successResults, &failedResults, &errs); err != nil {
			ctx.SuccessResults = append(ctx.SuccessResults, successResults...)
			ctx.FailedResults = append(ctx.FailedResults, failedResults...)
			return err
		}
	}

	ctx.SuccessResults = append(ctx.SuccessResults, successResults...)
	ctx.FailedResults = append(ctx.FailedResults, failedResults...)
	ctx.Logger.Debug().
		Int("success", len(successResults)).
		Int("failed", len(failedResults)).
		Strs("resources", resourceList).
		Msg("scaling done")

	if err := executeNext(ctx, h.next); err != nil {
		return err
	}
	if err := contextError(errs); err != nil {
		return err
	}
	if len(errs) > 0 {
		return service.NewRecoverableError(errors.Join(errs...))
	}
	return nil
}

func (h *ScalingHandler) processResource(
	ctx *service.ReconciliationContext,
	resource string,
	successResults *[]common.ScalerStatusSuccess,
	failedResults *[]common.ScalerStatusFailed,
	errs *[]error,
) error {
	curResource, err := resources.NewResource(ctx.Ctx, resource, ctx.ResourceConfig, ctx.Logger)
	if err != nil {
		ctx.Logger.Error().Err(err).Str("resource", resource).Msg("unable to get resource handler")
		*failedResults = append(*failedResults, common.ScalerStatusFailed{
			Kind:   resource,
			Name:   resource,
			Reason: fmt.Sprintf("unable to get resource handler: %v", err),
		})
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		*errs = append(*errs, err)
		return nil
	}

	success, failed, err := curResource.SetState(gcpUtils.WithDryRun(ctx.Ctx, ctx.Scaler.Spec.DryRun))
	*successResults = append(*successResults, success...)
	*failedResults = append(*failedResults, failed...)
	if err != nil {
		ctx.Logger.Error().Err(err).Str("resource", resource).Msg("unable to set resource state")
		*failedResults = append(*failedResults, common.ScalerStatusFailed{
			Kind:   resource,
			Name:   resource,
			Reason: fmt.Sprintf("unable to set resource state: %v", err),
		})
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		*errs = append(*errs, err)
	}
	return nil
}

func contextError(errs []error) error {
	for _, err := range errs {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
	}
	return nil
}

// SetNext sets the next handler in the chain.
func (h *ScalingHandler) SetNext(next service.Handler) {
	h.next = next
}

// validResourceList validates and filters the list of resources to be scaled.
// It ensures that only valid resource types are included for GCP resources.
func validResourceList(scaler *kubecloudscalerv1alpha3.Gcp) []string {
	// Default to compute instances if no resources are specified
	if len(scaler.Spec.Resources.Types) == 0 {
		return []string{resources.DefaultGCPResourceType}
	}
	out := make([]string, len(scaler.Spec.Resources.Types))
	for i, t := range scaler.Spec.Resources.Types {
		out[i] = string(t)
	}
	return out
}
