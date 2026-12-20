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

// Package base defines shared resource processing abstractions for Kubernetes workload scalers.
package base

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/rs/zerolog"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

// ResourceLister defines the interface for listing resources.
type ResourceLister interface {
	List(ctx context.Context, namespace string, opts metaV1.ListOptions) ([]ResourceItem, error)
}

// ResourceGetter defines the interface for getting individual resources.
type ResourceGetter interface {
	Get(ctx context.Context, namespace, name string, opts metaV1.GetOptions) (ResourceItem, error)
}

// ResourceUpdater defines the interface for updating resources.
type ResourceUpdater interface {
	Update(ctx context.Context, namespace string, resource ResourceItem, opts metaV1.UpdateOptions) (ResourceItem, error)
}

// ResourceItem represents a Kubernetes resource item.
type ResourceItem interface {
	GetName() string
	GetNamespace() string
	GetAnnotations() map[string]string
	SetAnnotations(map[string]string)
}

// StopFieldItem is a ResourceItem whose spec.stop field can be read and written.
type StopFieldItem interface {
	ResourceItem
	Stop() (value any, found bool)
	SetStop(value any)
	RemoveStop()
}

// ScalingStrategy defines the interface for resource-specific scaling logic.
type ScalingStrategy interface {
	// ApplyScaling applies scaling logic based on period type.
	// Returns true when no write is needed.
	ApplyScaling(ctx context.Context, resource ResourceItem, periodType string, period *periodPkg.Period) (bool, error)
	// GetKind returns the resource kind for status reporting.
	GetKind() string
}

// Processor handles the common resource scaling workflow.
type Processor struct {
	lister   ResourceLister
	getter   ResourceGetter
	updater  ResourceUpdater
	strategy ScalingStrategy
	resource *utils.K8sResource
	logger   *zerolog.Logger
}

// NewProcessor creates a new base processor.
func NewProcessor(
	lister ResourceLister,
	getter ResourceGetter,
	updater ResourceUpdater,
	strategy ScalingStrategy,
	resource *utils.K8sResource,
	logger *zerolog.Logger,
) *Processor {
	return &Processor{
		lister:   lister,
		getter:   getter,
		updater:  updater,
		strategy: strategy,
		resource: resource,
		logger:   logger,
	}
}

// ProcessResources processes all resources and returns success/failure results.
func (p *Processor) ProcessResources(ctx context.Context) ([]common.ScalerStatusSuccess, []common.ScalerStatusFailed, error) {
	scalerStatusSuccess := []common.ScalerStatusSuccess{}
	scalerStatusFailed := []common.ScalerStatusFailed{}
	var errs []error

	list, itemFailures, listErr := p.listResources(ctx)
	if listErr != nil && (errors.Is(listErr, context.Canceled) || errors.Is(listErr, context.DeadlineExceeded)) {
		return scalerStatusSuccess, scalerStatusFailed, listErr
	}
	if listErr != nil {
		errs = append(errs, listErr)
	}
	for _, failure := range itemFailures {
		p.appendFailure(&scalerStatusFailed, failure.Namespace, failure.Name, failure.Err.Error())
		p.logger.Error().Err(failure.Err).
			Str("kind", p.strategy.GetKind()).
			Str("namespace", failure.Namespace).
			Str("name", failure.Name).
			Msg("failed to convert resource item")
		errs = append(errs, failure.Err)
	}

	for _, item := range list {
		if err := p.processResource(ctx, item, &scalerStatusSuccess, &scalerStatusFailed); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return scalerStatusSuccess, scalerStatusFailed, err
			}
			errs = append(errs, err)
			p.logger.Error().Err(err).
				Str("kind", p.strategy.GetKind()).
				Str("namespace", item.GetNamespace()).
				Str("name", item.GetName()).
				Msg("failed to process resource")
		}
	}

	p.logger.Debug().
		Str("kind", p.strategy.GetKind()).
		Int("total", len(list)).
		Int("success", len(scalerStatusSuccess)).
		Int("failed", len(scalerStatusFailed)).
		Msg("resources processed")

	if len(errs) > 0 {
		return scalerStatusSuccess, scalerStatusFailed, errors.Join(errs...)
	}
	return scalerStatusSuccess, scalerStatusFailed, nil
}

// listResources lists all resources across configured namespaces.
func (p *Processor) listResources(ctx context.Context) ([]ResourceItem, []ItemFailure, error) {
	var allItems []ResourceItem
	var allFailures []ItemFailure
	var errs []error

	for _, ns := range p.resource.NsList {
		var items []ResourceItem
		var failures []ItemFailure
		var err error
		if lister, ok := p.lister.(ResourceListerWithFailures); ok {
			items, failures, err = lister.ListWithFailures(ctx, ns, p.resource.ListOptions)
		} else {
			items, err = p.lister.List(ctx, ns, p.resource.ListOptions)
		}
		allItems = append(allItems, items...)
		allFailures = append(allFailures, failures...)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return allItems, allFailures, err
			}
			kindPlural := p.strategy.GetKind() + "s"
			errs = append(errs, fmt.Errorf("error listing %s in namespace %s: %w", kindPlural, ns, err))
		}
	}

	if len(p.resource.Names) > 0 {
		allItems = slices.DeleteFunc(allItems, func(item ResourceItem) bool {
			return !slices.Contains(p.resource.Names, item.GetName())
		})
		allFailures = slices.DeleteFunc(allFailures, func(failure ItemFailure) bool {
			return !slices.Contains(p.resource.Names, failure.Name)
		})
	}

	return allItems, allFailures, errors.Join(errs...)
}

// processResource processes a single resource.
func (p *Processor) processResource(
	ctx context.Context,
	item ResourceItem,
	successList *[]common.ScalerStatusSuccess,
	failedList *[]common.ScalerStatusFailed,
) error {
	// Get the full resource
	resource, err := p.getter.Get(ctx, item.GetNamespace(), item.GetName(), metaV1.GetOptions{})
	if err != nil {
		p.appendFailure(failedList, item.GetNamespace(), item.GetName(), err.Error())
		return err
	}

	// Apply scaling strategy
	alreadyRestored, err := p.strategy.ApplyScaling(ctx, resource, string(p.resource.Period.Type), p.resource.Period)
	if err != nil {
		p.appendFailure(failedList, resource.GetNamespace(), item.GetName(), err.Error())
		return err
	}

	if alreadyRestored {
		return nil
	}

	if utils.DryRunFromContext(ctx) {
		p.appendSuccess(successList, resource.GetNamespace(), item.GetName())
		return nil
	}

	_, err = p.updater.Update(ctx, resource.GetNamespace(), resource, metaV1.UpdateOptions{
		FieldManager: utils.FieldManager,
	})
	if err != nil {
		p.appendFailure(failedList, resource.GetNamespace(), item.GetName(), err.Error())
		return err
	}

	// Record success
	p.appendSuccess(successList, resource.GetNamespace(), item.GetName())
	return nil
}

// appendFailure appends a failure to the list. namespace is empty for cluster-scoped objects.
func (p *Processor) appendFailure(failedList *[]common.ScalerStatusFailed, namespace, name, reason string) {
	*failedList = append(*failedList, common.ScalerStatusFailed{
		Kind:      p.strategy.GetKind(),
		Name:      name,
		Namespace: namespace,
		Reason:    reason,
	})
}

// appendSuccess appends a success to the list. namespace is empty for cluster-scoped objects.
func (p *Processor) appendSuccess(successList *[]common.ScalerStatusSuccess, namespace, name string) {
	*successList = append(*successList, common.ScalerStatusSuccess{
		Kind:      p.strategy.GetKind(),
		Name:      name,
		Namespace: namespace,
	})
}
