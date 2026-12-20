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
	"encoding/json"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
)

// Annotation keys for preserving fields during conversion round-trips.
// Conversion writes annotations to the destination object; v1alpha1-only fields and
// resource names are preserved without mutating the source object.
const (
	annotationPrefix                      = "kubecloudscaler.cloud/conversion-v1alpha1-"
	annotationExcludeResources            = annotationPrefix + "excludeResources"
	annotationResourceNames               = annotationPrefix + "resourceNames"
	annotationResourceNamesV2             = annotationPrefix + "resourceNamesV2"
	resourceNamesPayloadVersion           = 2
	annotationGCPDeploymentTimeAnnotation = annotationPrefix + "gcp-deploymentTimeAnnotation"
	annotationGCPDefaultPeriodType        = annotationPrefix + "gcp-defaultPeriodType"
)

// setConversionAnnotation sets or clears a conversion annotation on the ObjectMeta.
func setConversionAnnotation(meta *metav1.ObjectMeta, key, value string) {
	if meta.Annotations == nil {
		if value == "" {
			return
		}
		meta.Annotations = make(map[string]string)
	}
	if value == "" {
		delete(meta.Annotations, key)
		if len(meta.Annotations) == 0 {
			meta.Annotations = nil
		}
		return
	}
	meta.Annotations[key] = value
}

// getConversionAnnotation reads and removes a conversion annotation from the ObjectMeta.
func getConversionAnnotation(meta *metav1.ObjectMeta, key string) string {
	if meta.Annotations == nil {
		return ""
	}
	v := meta.Annotations[key]
	delete(meta.Annotations, key)
	if len(meta.Annotations) == 0 {
		meta.Annotations = nil
	}
	return v
}

// encodeStringSlice encodes a string slice as JSON; the decoder also accepts legacy comma-separated input.
func encodeStringSlice(s []string) string {
	if len(s) == 0 {
		return ""
	}
	data, err := json.Marshal(s)
	if err != nil {
		return strings.Join(s, ",")
	}
	return string(data)
}

// decodeStringSlice decodes a string slice from an annotation value.
func decodeStringSlice(s string) []string {
	if s == "" {
		return nil
	}
	var result []string
	if err := json.Unmarshal([]byte(s), &result); err != nil {
		return strings.Split(s, ",")
	}
	return result
}

type resourceNamesPayload struct {
	Version int      `json:"version"`
	Present bool     `json:"present"`
	Names   []string `json:"names"`
}

// setResourceNamesConversionAnnotation writes a versioned names payload and clears stale keys.
func setResourceNamesConversionAnnotation(meta *metav1.ObjectMeta, names []string) error {
	delete(meta.Annotations, annotationResourceNames)
	delete(meta.Annotations, annotationResourceNamesV2)
	if names == nil {
		if len(meta.Annotations) == 0 {
			meta.Annotations = nil
		}
		return nil
	}
	if meta.Annotations == nil {
		meta.Annotations = make(map[string]string)
	}

	payload := resourceNamesPayload{Version: resourceNamesPayloadVersion, Present: true, Names: cloneStrings(names)}
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode resource names: %w", err)
	}
	meta.Annotations[annotationResourceNamesV2] = string(data)
	if len(names) > 0 {
		meta.Annotations[annotationResourceNames] = encodeStringSlice(names)
	}
	return nil
}

// getResourceNamesConversionAnnotation reads and removes a versioned or legacy names payload.
func getResourceNamesConversionAnnotation(meta *metav1.ObjectMeta) ([]string, error) {
	if meta.Annotations == nil {
		return nil, nil
	}
	if raw, exists := meta.Annotations[annotationResourceNamesV2]; exists {
		delete(meta.Annotations, annotationResourceNamesV2)
		delete(meta.Annotations, annotationResourceNames)
		if len(meta.Annotations) == 0 {
			meta.Annotations = nil
		}
		var payload resourceNamesPayload
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			return nil, fmt.Errorf("decode resource names: %w", err)
		}
		if payload.Version != resourceNamesPayloadVersion {
			return nil, fmt.Errorf("unsupported resource names payload version %d", payload.Version)
		}
		if !payload.Present {
			return nil, nil
		}
		return cloneStrings(payload.Names), nil
	}

	raw, exists := meta.Annotations[annotationResourceNames]
	if !exists {
		return nil, nil
	}
	delete(meta.Annotations, annotationResourceNames)
	if len(meta.Annotations) == 0 {
		meta.Annotations = nil
	}
	if raw == "" {
		return nil, nil
	}
	return decodeStringSlice(raw), nil
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

// stringsToResourceKinds converts []string to []common.ResourceKind for v1alpha1→v1alpha3 conversion.
func stringsToResourceKinds(ss []string) []common.ResourceKind {
	if ss == nil {
		return nil
	}
	kinds := make([]common.ResourceKind, len(ss))
	for i, s := range ss {
		kinds[i] = common.ResourceKind(s)
	}
	return kinds
}

// resourceKindsToStrings converts []common.ResourceKind to []string for v1alpha3→v1alpha1 conversion.
func resourceKindsToStrings(kinds []common.ResourceKind) []string {
	if kinds == nil {
		return nil
	}
	ss := make([]string, len(kinds))
	for i, k := range kinds {
		ss[i] = string(k)
	}
	return ss
}
