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

// ConvertTo converts this Gcp (v1alpha1) to the Hub version (v1alpha3).
func (src *Gcp) ConvertTo(dstRaw conversion.Hub) error {
	dst, ok := dstRaw.(*kubecloudscalercloudv1alpha3.Gcp)
	if !ok {
		return fmt.Errorf("expected *kubecloudscalercloudv1alpha3.Gcp, got %T", dstRaw)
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
	dst.Spec.Config.ProjectID = src.Spec.ProjectID
	dst.Spec.Config.Region = src.Spec.Region
	dst.Spec.Config.AuthSecret = src.Spec.AuthSecret
	dst.Spec.Config.RestoreOnDelete = src.Spec.RestoreOnDelete
	dst.Spec.Config.WaitForOperation = src.Spec.WaitForOperation
	if v := getConversionAnnotation(&dst.ObjectMeta, annotationGCPDefaultPeriodType); v != "" {
		dst.Spec.Config.DefaultPeriodType = v
	} else {
		dst.Spec.Config.DefaultPeriodType = "down"
	}

	// convert fields from v1alpha1 to v1alpha2
	dst.Spec.Resources.Types = stringsToResourceKinds(src.Spec.Resources)
	dst.Spec.Resources.LabelSelector = src.Spec.LabelSelector
	names, err := getResourceNamesConversionAnnotation(&dst.ObjectMeta)
	if err != nil {
		return err
	}
	dst.Spec.Resources.Names = names

	setConversionAnnotation(&dst.ObjectMeta, annotationExcludeResources,
		encodeStringSlice(src.Spec.ExcludeResources))
	setConversionAnnotation(&dst.ObjectMeta, annotationGCPDeploymentTimeAnnotation,
		src.Spec.DeploymentTimeAnnotation)

	// Status
	dst.Status = src.Status

	return nil
}

// ConvertFrom converts the Hub version (v1alpha3) to this Gcp (v1alpha1).
//
//nolint:revive,staticcheck // receiver name dst used to match conversion pattern (dst/src naming)
func (dst *Gcp) ConvertFrom(srcRaw conversion.Hub) error {
	src, ok := srcRaw.(*kubecloudscalercloudv1alpha3.Gcp)
	if !ok {
		return fmt.Errorf("expected *kubecloudscalercloudv1alpha3.Gcp, got %T", srcRaw)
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
	dst.Spec.ProjectID = src.Spec.Config.ProjectID
	dst.Spec.Region = src.Spec.Config.Region
	dst.Spec.AuthSecret = src.Spec.Config.AuthSecret
	dst.Spec.RestoreOnDelete = src.Spec.Config.RestoreOnDelete
	dst.Spec.WaitForOperation = src.Spec.Config.WaitForOperation

	// convert fields from v1alpha2 to v1alpha1
	dst.Spec.Resources = resourceKindsToStrings(src.Spec.Resources.Types)
	dst.Spec.LabelSelector = src.Spec.Resources.LabelSelector
	if err := setResourceNamesConversionAnnotation(&dst.ObjectMeta, src.Spec.Resources.Names); err != nil {
		return err
	}

	dst.Spec.ExcludeResources = nil
	dst.Spec.DeploymentTimeAnnotation = ""
	if v := getConversionAnnotation(&dst.ObjectMeta, annotationExcludeResources); v != "" {
		dst.Spec.ExcludeResources = decodeStringSlice(v)
	}
	if v := getConversionAnnotation(&dst.ObjectMeta, annotationGCPDeploymentTimeAnnotation); v != "" {
		dst.Spec.DeploymentTimeAnnotation = v
	}

	setConversionAnnotation(&dst.ObjectMeta, annotationGCPDefaultPeriodType,
		src.Spec.Config.DefaultPeriodType)

	// Status
	dst.Status = src.Status

	return nil
}
