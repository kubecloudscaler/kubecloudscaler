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

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/rs/zerolog"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/flow/types"
)

// maxDNS1123SubdomainLength is the upper bound on a Kubernetes resource name.
const maxDNS1123SubdomainLength = 253

const (
	flowLabel       = "flow"
	resourceLabel   = "resource"
	k8sResourceType = "k8s"
)

// ResourceCreatorService handles creation of K8s and GCP resources
type ResourceCreatorService struct {
	client client.Client
	scheme *runtime.Scheme
	logger *zerolog.Logger
}

// NewResourceCreatorService creates a new ResourceCreatorService
func NewResourceCreatorService(
	client client.Client,
	scheme *runtime.Scheme,
	logger *zerolog.Logger,
) *ResourceCreatorService {
	return &ResourceCreatorService{
		client: client,
		scheme: scheme,
		logger: logger,
	}
}

// CreateK8sResource creates a K8s resource CR with all associated periods
func (c *ResourceCreatorService) CreateK8sResource(
	ctx context.Context,
	flow *kubecloudscalerv1alpha3.Flow,
	resourceName string,
	k8sResource kubecloudscalerv1alpha3.K8sResource,
	periodsWithDelay []types.PeriodWithDelay,
) error {
	allPeriods := c.buildPeriods(periodsWithDelay)
	k8sObj := &kubecloudscalerv1alpha3.K8s{
		ObjectMeta: metav1.ObjectMeta{
			Name: childResourceName(flow.Name, resourceName),
			Labels: map[string]string{
				flowLabel:     flow.Name,
				resourceLabel: resourceName,
			},
		},
		Spec: kubecloudscalerv1alpha3.K8sSpec{
			DryRun:    false,
			Periods:   allPeriods,
			Resources: k8sResource.Resources,
			Config:    k8sResource.Config,
		},
	}
	return c.persistFlowChildResource(ctx, flow, allPeriods, k8sObj, "K8s")
}

// CreateGcpResource creates a GCP resource CR with all associated periods
func (c *ResourceCreatorService) CreateGcpResource(
	ctx context.Context,
	flow *kubecloudscalerv1alpha3.Flow,
	resourceName string,
	gcpResource kubecloudscalerv1alpha3.GcpResource,
	periodsWithDelay []types.PeriodWithDelay,
) error {
	allPeriods := c.buildPeriods(periodsWithDelay)
	gcpObj := &kubecloudscalerv1alpha3.Gcp{
		ObjectMeta: metav1.ObjectMeta{
			Name: childResourceName(flow.Name, resourceName),
			Labels: map[string]string{
				flowLabel:     flow.Name,
				resourceLabel: resourceName,
			},
		},
		Spec: kubecloudscalerv1alpha3.GcpSpec{
			DryRun:    false,
			Periods:   allPeriods,
			Resources: gcpResource.Resources,
			Config:    gcpResource.Config,
		},
	}
	return c.persistFlowChildResource(ctx, flow, allPeriods, gcpObj, "GCP")
}

func (c *ResourceCreatorService) persistFlowChildResource(
	ctx context.Context,
	flow *kubecloudscalerv1alpha3.Flow,
	allPeriods []common.ScalerPeriod,
	obj client.Object,
	kindLabel string,
) error {
	if err := controllerutil.SetControllerReference(flow, obj, c.scheme); err != nil {
		return fmt.Errorf("failed to set owner reference: %w", err)
	}
	if err := c.createOrUpdateResource(ctx, obj); err != nil {
		return fmt.Errorf("failed to create/update %s object: %w", kindLabel, err)
	}
	c.logger.Info().
		Str("name", obj.GetName()).
		Int("periods", len(allPeriods)).
		Msgf("created/updated %s resource", kindLabel)
	return nil
}

// DeleteOrphanedChildren removes K8s and Gcp scalers controlled by the flow whose
// resource label is no longer declared in the corresponding per-kind flow spec.
func (c *ResourceCreatorService) DeleteOrphanedChildren(ctx context.Context, flow *kubecloudscalerv1alpha3.Flow) error {
	wantedK8s := make(map[string]struct{}, len(flow.Spec.Resources.K8s))
	for _, res := range flow.Spec.Resources.K8s {
		wantedK8s[res.Name] = struct{}{}
	}
	wantedGcp := make(map[string]struct{}, len(flow.Spec.Resources.Gcp))
	for _, res := range flow.Spec.Resources.Gcp {
		wantedGcp[res.Name] = struct{}{}
	}

	if err := c.deleteOrphanedK8s(ctx, flow, wantedK8s); err != nil {
		return err
	}
	return c.deleteOrphanedGcp(ctx, flow, wantedGcp)
}

func (c *ResourceCreatorService) deleteOrphanedK8s(
	ctx context.Context,
	flow *kubecloudscalerv1alpha3.Flow,
	wanted map[string]struct{},
) error {
	var list kubecloudscalerv1alpha3.K8sList
	if err := c.client.List(ctx, &list, client.MatchingLabels{flowLabel: flow.Name}); err != nil {
		return fmt.Errorf("list flow k8s children: %w", err)
	}
	for i := range list.Items {
		child := &list.Items[i]
		if !metav1.IsControlledBy(child, flow) {
			continue
		}
		if _, ok := wanted[child.Labels[resourceLabel]]; ok {
			continue
		}
		if err := client.IgnoreNotFound(c.client.Delete(ctx, child, client.Preconditions{
			UID: &child.UID, ResourceVersion: &child.ResourceVersion,
		})); err != nil {
			return fmt.Errorf("delete orphaned k8s child %s: %w", child.Name, err)
		}
	}
	return nil
}

func (c *ResourceCreatorService) deleteOrphanedGcp(
	ctx context.Context,
	flow *kubecloudscalerv1alpha3.Flow,
	wanted map[string]struct{},
) error {
	var list kubecloudscalerv1alpha3.GcpList
	if err := c.client.List(ctx, &list, client.MatchingLabels{flowLabel: flow.Name}); err != nil {
		return fmt.Errorf("list flow gcp children: %w", err)
	}
	for i := range list.Items {
		child := &list.Items[i]
		if !metav1.IsControlledBy(child, flow) {
			continue
		}
		if _, ok := wanted[child.Labels[resourceLabel]]; ok {
			continue
		}
		if err := client.IgnoreNotFound(c.client.Delete(ctx, child, client.Preconditions{
			UID: &child.UID, ResourceVersion: &child.ResourceVersion,
		})); err != nil {
			return fmt.Errorf("delete orphaned gcp child %s: %w", child.Name, err)
		}
	}
	return nil
}

// buildPeriods builds periods for K8s resources with adjusted times
func (c *ResourceCreatorService) buildPeriods(periodsWithDelay []types.PeriodWithDelay) []common.ScalerPeriod {
	allPeriods := make([]common.ScalerPeriod, 0, len(periodsWithDelay))
	for _, periodWithDelay := range periodsWithDelay {
		curPeriod := periodWithDelay.Period
		if curPeriod.Time.Recurring != nil {
			copied := *curPeriod.Time.Recurring
			curPeriod.Time.Recurring = &copied
			curPeriod.Time.Recurring.StartTime = periodWithDelay.StartTime.Format("15:04")
			curPeriod.Time.Recurring.EndTime = periodWithDelay.EndTime.Format("15:04")
		}
		if curPeriod.Time.Fixed != nil {
			copied := *curPeriod.Time.Fixed
			curPeriod.Time.Fixed = &copied
			curPeriod.Time.Fixed.StartTime = periodWithDelay.StartTime.Format("2006-01-02 15:04:05")
			curPeriod.Time.Fixed.EndTime = periodWithDelay.EndTime.Format("2006-01-02 15:04:05")
		}
		allPeriods = append(allPeriods, curPeriod)
	}
	return allPeriods
}

// childResourceName builds the name of a child K8s/Gcp CR created for a given flow+resource.
// Under the CRD validation both inputs are DNS-1123 labels ≤ 63 chars, so the naive
// "flow-<flow>-<resource>" is well-formed and ≤ 132 chars. As a defensive guard against
// future relaxation or conversion from older API versions (where no MaxLength existed), if
// the combined name exceeds maxDNS1123SubdomainLength it is truncated and disambiguated
// with a short SHA-256 suffix of the raw inputs so the child name stays both valid and
// deterministically tied to its origin.
func childResourceName(flowName, resourceName string) string {
	name := fmt.Sprintf("flow-%s-%s", flowName, resourceName)
	if len(name) <= maxDNS1123SubdomainLength {
		return name
	}
	sum := sha256.Sum256([]byte(flowName + "\x00" + resourceName))
	suffix := "-" + hex.EncodeToString(sum[:5]) // 10 hex chars
	keep := maxDNS1123SubdomainLength - len(suffix)
	return name[:keep] + suffix
}

func verifyDesiredOwnership(desired, current client.Object) error {
	desiredController := metav1.GetControllerOf(desired)
	if desiredController == nil {
		return nil
	}
	currentController := metav1.GetControllerOf(current)
	if currentController == nil || currentController.UID != desiredController.UID {
		groupResource := schema.GroupResource{Group: kubecloudscalerv1alpha3.GroupVersion.Group, Resource: k8sResourceType}
		if _, ok := current.(*kubecloudscalerv1alpha3.Gcp); ok {
			groupResource.Resource = "gcps"
		}
		groupResource.Group = kubecloudscalerv1alpha3.GroupVersion.Group
		return apierrors.NewConflict(
			groupResource,
			current.GetName(),
			fmt.Errorf("object %s is not controlled by flow %s", current.GetName(), desiredController.UID),
		)
	}
	current.SetOwnerReferences(desired.GetOwnerReferences())
	return nil
}

// createOrUpdateResource creates or updates a resource using controllerutil.CreateOrUpdate
// to avoid TOCTOU races between Get and Update.
func (c *ResourceCreatorService) createOrUpdateResource(ctx context.Context, obj client.Object) error {
	desiredObj := obj.DeepCopyObject()
	desired, ok := desiredObj.(client.Object)
	if !ok {
		return fmt.Errorf("DeepCopy returned unexpected type %T", desiredObj)
	}
	_, err := controllerutil.CreateOrUpdate(ctx, c.client, obj, func() error {
		if err := verifyDesiredOwnership(desired, obj); err != nil {
			return err
		}

		// After Get, obj may have been overwritten with cluster state.
		// Merge desired labels and annotations with existing ones (preserve existing, overlay desired).
		mergedLabels := obj.GetLabels()
		if mergedLabels == nil {
			mergedLabels = make(map[string]string)
		}
		for k, v := range desired.GetLabels() {
			mergedLabels[k] = v
		}
		obj.SetLabels(mergedLabels)

		mergedAnnotations := obj.GetAnnotations()
		if mergedAnnotations == nil {
			mergedAnnotations = make(map[string]string)
		}
		for k, v := range desired.GetAnnotations() {
			mergedAnnotations[k] = v
		}
		obj.SetAnnotations(mergedAnnotations)
		switch o := obj.(type) {
		case *kubecloudscalerv1alpha3.K8s:
			k8sDesired, ok := desired.(*kubecloudscalerv1alpha3.K8s)
			if !ok {
				return fmt.Errorf("desired object: expected *K8s, got %T", desired)
			}
			o.Spec = k8sDesired.Spec
		case *kubecloudscalerv1alpha3.Gcp:
			gcpDesired, ok := desired.(*kubecloudscalerv1alpha3.Gcp)
			if !ok {
				return fmt.Errorf("desired object: expected *Gcp, got %T", desired)
			}
			o.Spec = gcpDesired.Spec
		default:
			return fmt.Errorf("unsupported object type %T", obj)
		}
		return nil
	})
	return err
}
