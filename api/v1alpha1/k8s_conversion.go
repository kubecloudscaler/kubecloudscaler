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

package v1alpha1

import (
	"fmt"

	"sigs.k8s.io/controller-runtime/pkg/conversion"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalercloudv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
)

// ConvertTo converts this K8s (v1alpha1) to the Hub version (v1alpha3).
func (src *K8s) ConvertTo(dstRaw conversion.Hub) error {
	dst, ok := dstRaw.(*kubecloudscalercloudv1alpha3.K8s)
	if !ok {
		return fmt.Errorf("expected *kubecloudscalercloudv1alpha3.K8s, got %T", dstRaw)
	}

	// ObjectMeta
	src = src.DeepCopy()
	dst.ObjectMeta = *src.ObjectMeta.DeepCopy()

	// Spec
	dst.Spec.DryRun = src.Spec.DryRun
	// Convert []*common.ScalerPeriod to []common.ScalerPeriod (skip nil pointers)
	dst.Spec.Periods = make([]common.ScalerPeriod, 0, len(src.Spec.Periods))
	for _, period := range src.Spec.Periods {
		if period != nil {
			dst.Spec.Periods = append(dst.Spec.Periods, *period)
		}
	}
	dst.Spec.Config.Namespaces = src.Spec.Namespaces
	dst.Spec.Config.ExcludeNamespaces = src.Spec.ExcludeNamespaces
	dst.Spec.Config.ForceExcludeSystemNamespaces = src.Spec.ForceExcludeSystemNamespaces
	dst.Spec.Config.DeploymentTimeAnnotation = src.Spec.DeploymentTimeAnnotation
	dst.Spec.Config.DisableEvents = src.Spec.DisableEvents
	dst.Spec.Config.AuthSecret = src.Spec.AuthSecret
	dst.Spec.Config.RestoreOnDelete = src.Spec.RestoreOnDelete

	// convert fields from v1alpha1 to v1alpha3
	dst.Spec.Resources.Types = stringsToResourceKinds(src.Spec.Resources)
	dst.Spec.Resources.LabelSelector = src.Spec.LabelSelector
	names, err := getResourceNamesConversionAnnotation(&dst.ObjectMeta)
	if err != nil {
		return err
	}
	dst.Spec.Resources.Names = names

	// Preserve v1alpha1-only fields in annotations for round-trip safety
	setConversionAnnotation(&dst.ObjectMeta, annotationExcludeResources,
		encodeStringSlice(src.Spec.ExcludeResources))

	// Status
	dst.Status = src.Status

	return nil
}

// ConvertFrom converts the Hub version (v1alpha3) to this K8s (v1alpha1).
//
//nolint:revive,staticcheck // receiver name dst used to match conversion pattern (dst/src naming)
func (dst *K8s) ConvertFrom(srcRaw conversion.Hub) error {
	src, ok := srcRaw.(*kubecloudscalercloudv1alpha3.K8s)
	if !ok {
		return fmt.Errorf("expected *kubecloudscalercloudv1alpha3.K8s, got %T", srcRaw)
	}
	// ObjectMeta
	src = src.DeepCopy()
	dst.ObjectMeta = *src.ObjectMeta.DeepCopy()

	// Spec
	dst.Spec.DryRun = src.Spec.DryRun
	// Convert []common.ScalerPeriod to []*common.ScalerPeriod
	dst.Spec.Periods = make([]*common.ScalerPeriod, len(src.Spec.Periods))
	for i := range src.Spec.Periods {
		dst.Spec.Periods[i] = &src.Spec.Periods[i]
	}
	dst.Spec.Namespaces = src.Spec.Config.Namespaces
	dst.Spec.ExcludeNamespaces = src.Spec.Config.ExcludeNamespaces
	dst.Spec.ForceExcludeSystemNamespaces = src.Spec.Config.ForceExcludeSystemNamespaces
	dst.Spec.DeploymentTimeAnnotation = src.Spec.Config.DeploymentTimeAnnotation
	dst.Spec.DisableEvents = src.Spec.Config.DisableEvents
	dst.Spec.AuthSecret = src.Spec.Config.AuthSecret
	dst.Spec.RestoreOnDelete = src.Spec.Config.RestoreOnDelete

	// convert fields from v1alpha3 to v1alpha1
	dst.Spec.Resources = resourceKindsToStrings(src.Spec.Resources.Types)
	dst.Spec.LabelSelector = src.Spec.Resources.LabelSelector
	if err := setResourceNamesConversionAnnotation(&dst.ObjectMeta, src.Spec.Resources.Names); err != nil {
		return err
	}

	// Restore v1alpha1-only fields from annotations (round-trip preservation)
	dst.Spec.ExcludeResources = nil
	if v := getConversionAnnotation(&dst.ObjectMeta, annotationExcludeResources); v != "" {
		dst.Spec.ExcludeResources = decodeStringSlice(v)
	}

	// Status
	dst.Status = src.Status

	return nil
}
