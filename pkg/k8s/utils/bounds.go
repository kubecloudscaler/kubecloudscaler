package utils

import (
	"encoding/json"
	"fmt"

	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

const (
	originalBoundsV2Annotation = AnnotationsPrefix + "/original-bounds-v2"
	originalBoundsVersion      = 2
)

// BoundsRestore describes original replica bounds and whether restoration is complete.
type BoundsRestore struct {
	Min, Max               *int32
	MinPresent, MaxPresent bool
	Restored               bool
}

// OptionalBoundsAnnotationManager provides presence-aware min/max operations
// without changing the legacy AnnotationManager interface.
type OptionalBoundsAnnotationManager interface {
	AddMinMaxBounds(annot map[string]string, curPeriod *periodPkg.Period, minReplicas, maxReplicas *int32) map[string]string
	RestoreMinMaxBounds(annot map[string]string) (BoundsRestore, map[string]string, error)
}

type originalBoundsPayload struct {
	Version    int    `json:"version"`
	MinPresent bool   `json:"minPresent"`
	Min        *int32 `json:"min,omitempty"`
	MaxPresent bool   `json:"maxPresent"`
	Max        *int32 `json:"max,omitempty"`
}

// AddMinMaxBounds records original bounds once and preserves their presence.
func (am *annotationManager) AddMinMaxBounds(
	annot map[string]string,
	curPeriod *periodPkg.Period,
	minReplicas, maxReplicas *int32,
) map[string]string {
	annotations := am.AddAnnotations(annot, curPeriod)
	if annotations == nil {
		annotations = make(map[string]string)
	}
	if _, exists := annotations[originalBoundsV2Annotation]; exists || hasLegacyOriginalBounds(annotations) {
		return annotations
	}

	payload := originalBoundsPayload{
		Version:    originalBoundsVersion,
		MinPresent: minReplicas != nil,
		Min:        cloneInt32(minReplicas),
		MaxPresent: maxReplicas != nil,
		Max:        cloneInt32(maxReplicas),
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return annotations
	}
	annotations[originalBoundsV2Annotation] = string(data)

	if minReplicas != nil {
		key := AnnotationsPrefix + "/" + AnnotationsMinOrigValue
		if _, exists := annotations[key]; !exists {
			annotations[key] = fmt.Sprintf("%d", *minReplicas)
		}
	}
	if maxReplicas != nil {
		key := AnnotationsPrefix + "/" + AnnotationsMaxOrigValue
		if _, exists := annotations[key]; !exists {
			annotations[key] = fmt.Sprintf("%d", *maxReplicas)
		}
	}
	return annotations
}

// RestoreMinMaxBounds restores presence-aware bounds or falls back to legacy annotations.
// Restored reports whether no restore action is needed. MinPresent and MaxPresent
// distinguish absent fields from explicit zero values; nil values mean absent fields.
func (am *annotationManager) RestoreMinMaxBounds(annot map[string]string) (BoundsRestore, map[string]string, error) {
	raw, exists := annot[originalBoundsV2Annotation]
	if !exists {
		return am.restoreLegacyBounds(annot)
	}

	var payload originalBoundsPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return BoundsRestore{}, annot, fmt.Errorf("decode original bounds: %w", err)
	}
	if err := validateOriginalBoundsPayload(payload); err != nil {
		return BoundsRestore{}, annot, err
	}

	return BoundsRestore{
		Min:        cloneInt32(payload.Min),
		Max:        cloneInt32(payload.Max),
		MinPresent: payload.MinPresent,
		MaxPresent: payload.MaxPresent,
	}, am.RemoveAnnotations(cloneStringMap(annot)), nil
}

func (am *annotationManager) restoreLegacyBounds(annot map[string]string) (BoundsRestore, map[string]string, error) {
	restored, minReplicas, maxReplicas, cleaned, err := am.RestoreMinMaxAnnotations(cloneStringMap(annot))
	if err != nil {
		return BoundsRestore{}, annot, err
	}
	if restored {
		return BoundsRestore{Restored: true}, cleaned, nil
	}
	return BoundsRestore{Min: minReplicas, Max: &maxReplicas, MinPresent: true, MaxPresent: true}, cleaned, nil
}

func validateOriginalBoundsPayload(payload originalBoundsPayload) error {
	if payload.Version != originalBoundsVersion {
		return fmt.Errorf("unsupported original bounds version %d", payload.Version)
	}
	if (payload.MinPresent && payload.Min == nil) || (!payload.MinPresent && payload.Min != nil) ||
		(payload.MaxPresent && payload.Max == nil) || (!payload.MaxPresent && payload.Max != nil) {
		return fmt.Errorf("invalid original bounds presence and values")
	}
	return nil
}

func hasLegacyOriginalBounds(annotations map[string]string) bool {
	_, minExists := annotations[AnnotationsPrefix+"/"+AnnotationsMinOrigValue]
	_, maxExists := annotations[AnnotationsPrefix+"/"+AnnotationsMaxOrigValue]
	return minExists || maxExists
}

func cloneStringMap(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	cloned := make(map[string]string, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}

func cloneInt32(value *int32) *int32 {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}
