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
	"slices"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/k8s/service"
	"github.com/kubecloudscaler/kubecloudscaler/internal/utils"
	k8sUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/resources"
)

const unknownResource = "N/A"

// ScalingHandler is a handler that scales K8s resources based on the determined period.
type ScalingHandler struct {
	next service.Handler
}

// NewScalingHandler creates a new ScalingHandler.
func NewScalingHandler() service.Handler {
	return &ScalingHandler{}
}

// Execute scales K8s resources and updates the reconciliation context with results.
//
// Behavior:
//   - Validates and filters resource list
//   - Processes each resource type for scaling
//   - Collects success and failure results
//   - Always continues to next handler (errors are collected, not returned)
func (h *ScalingHandler) Execute(ctx *service.ReconciliationContext) error {
	if ctx.SkipScaling {
		return executeNext(ctx, h.next)
	}

	var (
		recSuccess []common.ScalerStatusSuccess
		recFailed  []common.ScalerStatusFailed
		errs       []error
	)

	resourceList, err := h.validResourceList(ctx)
	if err != nil {
		ctx.Logger.Error().Err(err).Msg("unable to get valid resources")
		recFailed = append(recFailed, common.ScalerStatusFailed{
			Kind:   unknownResource,
			Name:   unknownResource,
			Reason: err.Error(),
		})
		errs = append(errs, err)
	} else {
		for _, resource := range resourceList {
			if err := h.processResource(ctx, resource, &recSuccess, &recFailed, &errs); err != nil {
				ctx.SuccessResults = append(ctx.SuccessResults, recSuccess...)
				ctx.FailedResults = append(ctx.FailedResults, recFailed...)
				return err
			}
		}
	}

	ctx.SuccessResults = append(ctx.SuccessResults, recSuccess...)
	ctx.FailedResults = append(ctx.FailedResults, recFailed...)
	ctx.Logger.Debug().
		Int("success", len(recSuccess)).
		Int("failed", len(recFailed)).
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
	recSuccess *[]common.ScalerStatusSuccess,
	recFailed *[]common.ScalerStatusFailed,
	errs *[]error,
) error {
	curResource, err := resources.NewResource(ctx.Ctx, resource, ctx.ResourceConfig, ctx.Logger)
	if err != nil {
		ctx.Logger.Error().Err(err).Str("resource", resource).Msg("unable to get resource handler")
		*recFailed = append(*recFailed, common.ScalerStatusFailed{
			Kind:   resource,
			Name:   unknownResource,
			Reason: err.Error(),
		})
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		*errs = append(*errs, err)
		return nil
	}

	success, failed, err := curResource.SetState(k8sUtils.WithDryRun(ctx.Ctx, ctx.Scaler.Spec.DryRun))
	*recSuccess = append(*recSuccess, success...)
	*recFailed = append(*recFailed, failed...)
	if err != nil {
		ctx.Logger.Error().Err(err).Str("resource", resource).Msg("unable to set resource state")
		*recFailed = append(*recFailed, common.ScalerStatusFailed{
			Kind:   resource,
			Name:   unknownResource,
			Reason: err.Error(),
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

// SetNext establishes the next handler in the chain.
func (h *ScalingHandler) SetNext(next service.Handler) {
	h.next = next
}

// validResourceList validates and filters the list of resources to be scaled.
// It ensures that only valid resource types are included and prevents mixing
// of application resources (deployments, statefulsets) with HPA resources.
func (h *ScalingHandler) validResourceList(ctx *service.ReconciliationContext) ([]string, error) {
	kinds := ctx.Scaler.Spec.Resources.Types

	// Convert ResourceKind to string for internal processing
	resourceTypes := make([]string, len(kinds))
	for i, k := range kinds {
		resourceTypes[i] = string(k)
	}

	if len(resourceTypes) == 0 {
		resourceTypes = []string{resources.DefaultK8SResourceType}
	}

	output := make([]string, 0, len(resourceTypes))
	var (
		isApp bool // Flag indicating if app resources are present
		isHpa bool // Flag indicating if HPA resources are present
	)

	// Process each resource type and validate it
	for _, resource := range resourceTypes {
		// Check if this is an application resource (deployment, statefulset, etc.)
		if slices.Contains(utils.AppsResources, resource) {
			isApp = true
		}

		// Check if this is an HPA resource
		if slices.Contains(utils.HpaResources, resource) {
			isHpa = true
		}

		// Prevent mixing of app and HPA resources as they have different scaling behaviors
		if isHpa && isApp {
			ctx.Logger.Info().Msg(utils.ErrMixedAppsHPA.Error())
			return []string{}, utils.ErrMixedAppsHPA
		}

		// Add valid resource to the output list
		output = append(output, resource)
	}

	return output, nil
}
