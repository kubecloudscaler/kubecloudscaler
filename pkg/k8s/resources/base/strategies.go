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

package base

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/rs/zerolog"
	kjson "k8s.io/apimachinery/pkg/util/json"
	"k8s.io/utils/ptr"

	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

const (
	periodTypeDown = "down"

	// KedaPausedAnnotation is the KEDA annotation to pause a ScaledObject.
	KedaPausedAnnotation = "autoscaling.keda.sh/paused"
	// KedaPausedReplicasAnnotation is the KEDA annotation to set paused replicas count.
	KedaPausedReplicasAnnotation = "autoscaling.keda.sh/paused-replicas"

	// CNPGHibernationAnnotation is the CloudNativePG annotation controlling cluster hibernation.
	CNPGHibernationAnnotation = "cnpg.io/hibernation"
	// CNPGHibernationOn hibernates the cluster: pods are shut down while PVCs are preserved.
	CNPGHibernationOn = "on"
	// CNPGHibernationOff resumes a hibernated cluster.
	CNPGHibernationOff = "off"
)

// IntReplicasStrategy handles scaling for resources with integer replicas (Deployments, StatefulSets).
type IntReplicasStrategy struct {
	kind          string
	getReplicas   func(ResourceItem) *int32
	setReplicas   func(ResourceItem, *int32)
	logger        *zerolog.Logger
	annotationMgr utils.AnnotationManager
}

// NewIntReplicasStrategy creates a new IntReplicasStrategy.
func NewIntReplicasStrategy(
	kind string,
	getReplicas func(ResourceItem) *int32,
	setReplicas func(ResourceItem, *int32),
	logger *zerolog.Logger,
	annotationMgr utils.AnnotationManager,
) *IntReplicasStrategy {
	return &IntReplicasStrategy{
		kind:          kind,
		getReplicas:   getReplicas,
		setReplicas:   setReplicas,
		logger:        logger,
		annotationMgr: annotationMgr,
	}
}

// GetKind returns the resource kind.
func (s *IntReplicasStrategy) GetKind() string {
	return s.kind
}

// ApplyScaling applies scaling logic for integer replicas.
func (s *IntReplicasStrategy) ApplyScaling(
	_ context.Context,
	resource ResourceItem,
	periodType string,
	period *periodPkg.Period,
) (bool, error) {
	switch periodType {
	case periodTypeDown:
		currentReplicas := s.getReplicas(resource)
		resource.SetAnnotations(s.annotationMgr.AddIntAnnotations(resource.GetAnnotations(), period, currentReplicas))
		s.setReplicas(resource, ptr.To(period.MinReplicas))

	case "up":
		currentReplicas := s.getReplicas(resource)
		resource.SetAnnotations(s.annotationMgr.AddIntAnnotations(resource.GetAnnotations(), period, currentReplicas))
		s.setReplicas(resource, ptr.To(period.MaxReplicas))

	default:
		isAlreadyRestored, replicas, annotations, err := s.annotationMgr.RestoreIntAnnotations(resource.GetAnnotations())
		if err != nil {
			return false, err
		}

		if isAlreadyRestored {
			return true, nil
		}

		s.setReplicas(resource, replicas)
		resource.SetAnnotations(annotations)
	}

	return false, nil
}

// RequiredMaxReplicas marks resources whose max replica field is required.
type RequiredMaxReplicas interface {
	RequiresMaxReplicas() bool
}

// MinMaxReplicasGetterWithError gets bounds and reports conversion or validation failures.
type MinMaxReplicasGetterWithError func(ResourceItem) (*int32, *int32, error)

// MinMaxReplicasStrategy handles scaling for resources with min/max replicas (HPA, ARS).
type MinMaxReplicasStrategy struct {
	kind                       string
	getMinMaxReplicas          func(ResourceItem) (*int32, *int32)
	getMinMaxReplicasWithError MinMaxReplicasGetterWithError
	setMinMaxReplicas          func(ResourceItem, *int32, *int32)
	logger                     *zerolog.Logger
	annotationMgr              utils.AnnotationManager
}

// NewMinMaxReplicasStrategy creates a new MinMaxReplicasStrategy.
func NewMinMaxReplicasStrategy(
	kind string,
	getMinMaxReplicas func(ResourceItem) (*int32, *int32),
	setMinMaxReplicas func(ResourceItem, *int32, *int32),
	logger *zerolog.Logger,
	annotationMgr utils.AnnotationManager,
) *MinMaxReplicasStrategy {
	return &MinMaxReplicasStrategy{
		kind:              kind,
		getMinMaxReplicas: getMinMaxReplicas,
		setMinMaxReplicas: setMinMaxReplicas,
		logger:            logger,
		annotationMgr:     annotationMgr,
	}
}

// NewMinMaxReplicasStrategyWithErrorGetter creates a strategy with checked bound conversion.
func NewMinMaxReplicasStrategyWithErrorGetter(
	kind string,
	get MinMaxReplicasGetterWithError,
	set func(ResourceItem, *int32, *int32),
	logger *zerolog.Logger,
	annotationMgr utils.AnnotationManager,
) *MinMaxReplicasStrategy {
	return &MinMaxReplicasStrategy{
		kind:                       kind,
		getMinMaxReplicasWithError: get,
		setMinMaxReplicas:          set,
		logger:                     logger,
		annotationMgr:              annotationMgr,
	}
}

// GetKind returns the resource kind.
func (s *MinMaxReplicasStrategy) GetKind() string {
	return s.kind
}

func (s *MinMaxReplicasStrategy) getBounds(resource ResourceItem) (*int32, *int32, error) {
	if s.getMinMaxReplicasWithError != nil {
		return s.getMinMaxReplicasWithError(resource)
	}
	minReplicas, maxReplicas := s.getMinMaxReplicas(resource)
	return minReplicas, maxReplicas, nil
}

func addMinMaxAnnotations(
	annotationMgr utils.AnnotationManager,
	annot map[string]string,
	period *periodPkg.Period,
	minReplicas, maxReplicas *int32,
) map[string]string {
	if optional, ok := annotationMgr.(utils.OptionalBoundsAnnotationManager); ok {
		return optional.AddMinMaxBounds(annot, period, minReplicas, maxReplicas)
	}
	return annotationMgr.AddMinMaxAnnotations(annot, period, minReplicas, ptr.Deref(maxReplicas, 0))
}

func restoreMinMaxAnnotations(
	annotationMgr utils.AnnotationManager,
	annot map[string]string,
) (utils.BoundsRestore, map[string]string, error) {
	if optional, ok := annotationMgr.(utils.OptionalBoundsAnnotationManager); ok {
		return optional.RestoreMinMaxBounds(annot)
	}
	restored, minReplicas, maxReplicas, cleaned, err := annotationMgr.RestoreMinMaxAnnotations(annot)
	if err != nil {
		return utils.BoundsRestore{}, annot, err
	}
	if restored {
		return utils.BoundsRestore{Restored: true}, cleaned, nil
	}
	return utils.BoundsRestore{Min: minReplicas, Max: &maxReplicas, MinPresent: true, MaxPresent: true}, cleaned, nil
}

// ApplyScaling applies scaling logic for min/max replicas.
func (s *MinMaxReplicasStrategy) ApplyScaling(
	_ context.Context,
	resource ResourceItem,
	periodType string,
	period *periodPkg.Period,
) (bool, error) {
	switch periodType {
	case periodTypeDown, "up":
		minReplicas, maxReplicas, err := s.getBounds(resource)
		if err != nil {
			return false, err
		}
		resource.SetAnnotations(addMinMaxAnnotations(
			s.annotationMgr,
			resource.GetAnnotations(),
			period,
			minReplicas,
			maxReplicas,
		))
		s.setMinMaxReplicas(resource, ptr.To(period.MinReplicas), ptr.To(period.MaxReplicas))

	default:
		restored, annotations, err := restoreMinMaxAnnotations(s.annotationMgr, resource.GetAnnotations())
		if err != nil {
			return false, err
		}
		if restored.Restored {
			return true, nil
		}
		if required, ok := resource.(RequiredMaxReplicas); ok && required.RequiresMaxReplicas() && !restored.MaxPresent {
			return false, fmt.Errorf(
				"%s %s/%s: original max replicas is required but absent",
				s.kind, resource.GetNamespace(), resource.GetName(),
			)
		}

		s.setMinMaxReplicas(resource, restored.Min, restored.Max)
		resource.SetAnnotations(annotations)
	}

	return false, nil
}

// BoolSuspendStrategy handles scaling for resources with boolean suspend (CronJobs).
type BoolSuspendStrategy struct {
	kind          string
	getSuspend    func(ResourceItem) *bool
	setSuspend    func(ResourceItem, *bool)
	suspended     bool
	logger        *zerolog.Logger
	onUpError     func(ResourceItem) error // Called when trying to scale up (not supported)
	annotationMgr utils.AnnotationManager
}

// NewBoolSuspendStrategy creates a new BoolSuspendStrategy.
func NewBoolSuspendStrategy(
	kind string,
	getSuspend func(ResourceItem) *bool,
	setSuspend func(ResourceItem, *bool),
	suspended bool,
	logger *zerolog.Logger,
	onUpError func(ResourceItem) error,
	annotationMgr utils.AnnotationManager,
) *BoolSuspendStrategy {
	return &BoolSuspendStrategy{
		kind:          kind,
		getSuspend:    getSuspend,
		setSuspend:    setSuspend,
		suspended:     suspended,
		logger:        logger,
		onUpError:     onUpError,
		annotationMgr: annotationMgr,
	}
}

// GetKind returns the resource kind.
func (s *BoolSuspendStrategy) GetKind() string {
	return s.kind
}

// ApplyScaling applies scaling logic for boolean suspend.
func (s *BoolSuspendStrategy) ApplyScaling(
	_ context.Context,
	resource ResourceItem,
	periodType string,
	period *periodPkg.Period,
) (bool, error) {
	switch periodType {
	case periodTypeDown:
		currentSuspend := s.getSuspend(resource)
		resource.SetAnnotations(s.annotationMgr.AddBoolAnnotations(
			resource.GetAnnotations(),
			period,
			ptr.Deref(currentSuspend, false),
		))
		s.setSuspend(resource, ptr.To(s.suspended))

	case "up":
		if s.onUpError != nil {
			return false, s.onUpError(resource)
		}
		currentSuspend := s.getSuspend(resource)
		resource.SetAnnotations(s.annotationMgr.AddBoolAnnotations(
			resource.GetAnnotations(),
			period,
			ptr.Deref(currentSuspend, false),
		))
		s.setSuspend(resource, ptr.To(!s.suspended))

	default:
		isAlreadyRestored, suspend, annotations, err := s.annotationMgr.RestoreBoolAnnotations(resource.GetAnnotations())
		if err != nil {
			return false, err
		}

		if isAlreadyRestored {
			return true, nil
		}

		s.setSuspend(resource, suspend)
		resource.SetAnnotations(annotations)
	}

	return false, nil
}

// KedaPauseStrategy handles scaling for KEDA ScaledObjects.
// When period is "down" and minReplicas == 0, it pauses the ScaledObject
// via KEDA annotations instead of setting replicas.
type KedaPauseStrategy struct {
	kind              string
	getMinMaxReplicas func(ResourceItem) (*int32, *int32)
	setMinMaxReplicas func(ResourceItem, *int32, *int32)
	logger            *zerolog.Logger
	annotationMgr     utils.AnnotationManager
}

// NewKedaPauseStrategy creates a new KedaPauseStrategy.
func NewKedaPauseStrategy(
	kind string,
	getMinMaxReplicas func(ResourceItem) (*int32, *int32),
	setMinMaxReplicas func(ResourceItem, *int32, *int32),
	logger *zerolog.Logger,
	annotationMgr utils.AnnotationManager,
) *KedaPauseStrategy {
	return &KedaPauseStrategy{
		kind:              kind,
		getMinMaxReplicas: getMinMaxReplicas,
		setMinMaxReplicas: setMinMaxReplicas,
		logger:            logger,
		annotationMgr:     annotationMgr,
	}
}

// GetKind returns the resource kind.
func (s *KedaPauseStrategy) GetKind() string {
	return s.kind
}

// ApplyScaling applies scaling logic for KEDA ScaledObjects.
// On "down" with minReplicas == 0, it adds KEDA pause annotations.
// On "up", it sets min/max replicas normally.
// On restore, it removes KEDA pause annotations and restores original values.
func (s *KedaPauseStrategy) ApplyScaling(
	_ context.Context,
	resource ResourceItem,
	periodType string,
	period *periodPkg.Period,
) (bool, error) {
	switch periodType {
	case periodTypeDown:
		if period.MinReplicas == 0 {
			return s.applyKedaPause(resource, period)
		}
		return s.applyMinMaxScaling(resource, period)

	case "up":
		return s.applyMinMaxScaling(resource, period)

	default:
		return s.restore(resource)
	}
}

// applyKedaPause adds KEDA pause annotations to the ScaledObject.
func (s *KedaPauseStrategy) applyKedaPause(resource ResourceItem, period *periodPkg.Period) (bool, error) {
	minReplicas, maxReplicas := s.getMinMaxReplicas(resource)
	resource.SetAnnotations(addMinMaxAnnotations(
		s.annotationMgr,
		resource.GetAnnotations(),
		period,
		minReplicas,
		maxReplicas,
	))

	annotations := resource.GetAnnotations()
	annotations[KedaPausedAnnotation] = "true"
	annotations[KedaPausedReplicasAnnotation] = "0"
	resource.SetAnnotations(annotations)

	return false, nil
}

// applyMinMaxScaling applies standard min/max replica scaling.
// It also removes any KEDA pause annotations, so a direct down→up transition
// or a change from pause to min/max scaling correctly unpauses the ScaledObject.
func (s *KedaPauseStrategy) applyMinMaxScaling(resource ResourceItem, period *periodPkg.Period) (bool, error) {
	minReplicas, maxReplicas := s.getMinMaxReplicas(resource)
	annotations := addMinMaxAnnotations(
		s.annotationMgr,
		resource.GetAnnotations(),
		period,
		minReplicas,
		maxReplicas,
	)
	delete(annotations, KedaPausedAnnotation)
	delete(annotations, KedaPausedReplicasAnnotation)
	resource.SetAnnotations(annotations)
	s.setMinMaxReplicas(resource, ptr.To(period.MinReplicas), ptr.To(period.MaxReplicas))

	return false, nil
}

// restore removes KEDA pause annotations and restores original min/max values.
func (s *KedaPauseStrategy) restore(resource ResourceItem) (bool, error) {
	restored, annotations, err := restoreMinMaxAnnotations(s.annotationMgr, resource.GetAnnotations())
	if err != nil {
		return false, err
	}

	if restored.Restored {
		return true, nil
	}

	// Remove KEDA pause annotations
	delete(annotations, KedaPausedAnnotation)
	delete(annotations, KedaPausedReplicasAnnotation)

	s.setMinMaxReplicas(resource, restored.Min, restored.Max)
	resource.SetAnnotations(annotations)

	return false, nil
}

// CNPGHibernateStrategy handles scaling for CloudNativePG Clusters.
// Scaling is not replica-based: setting the cnpg.io/hibernation annotation to
// "on" shuts down all cluster pods while preserving PVCs, and "off" resumes them.
type CNPGHibernateStrategy struct {
	kind          string
	logger        *zerolog.Logger
	annotationMgr utils.AnnotationManager
}

// NewCNPGHibernateStrategy creates a new CNPGHibernateStrategy.
func NewCNPGHibernateStrategy(
	kind string,
	logger *zerolog.Logger,
	annotationMgr utils.AnnotationManager,
) *CNPGHibernateStrategy {
	return &CNPGHibernateStrategy{
		kind:          kind,
		logger:        logger,
		annotationMgr: annotationMgr,
	}
}

// GetKind returns the resource kind.
func (s *CNPGHibernateStrategy) GetKind() string {
	return s.kind
}

// ApplyScaling toggles CloudNativePG hibernation based on the period type.
// On "down" it hibernates the cluster; on "up" it resumes it. Both record the
// original hibernation state so that restoring (going out of period) can return
// the cluster to whatever state it was in before the scaler acted.
func (s *CNPGHibernateStrategy) ApplyScaling(
	_ context.Context,
	resource ResourceItem,
	periodType string,
	period *periodPkg.Period,
) (bool, error) {
	switch periodType {
	case periodTypeDown:
		s.setHibernation(resource, period, CNPGHibernationOn)
	case "up":
		s.setHibernation(resource, period, CNPGHibernationOff)
	default:
		return s.restore(resource)
	}

	return false, nil
}

// setHibernation records the original hibernation state and sets the annotation
// to the requested value.
func (s *CNPGHibernateStrategy) setHibernation(resource ResourceItem, period *periodPkg.Period, value string) {
	wasHibernating := isHibernating(resource.GetAnnotations())
	annotations := s.annotationMgr.AddBoolAnnotations(resource.GetAnnotations(), period, wasHibernating)
	annotations[CNPGHibernationAnnotation] = value
	resource.SetAnnotations(annotations)
}

// restore returns the cluster to its original hibernation state and clears the
// scaler bookkeeping annotations.
func (s *CNPGHibernateStrategy) restore(resource ResourceItem) (bool, error) {
	isAlreadyRestored, wasHibernating, annotations, err := s.annotationMgr.RestoreBoolAnnotations(resource.GetAnnotations())
	if err != nil {
		return false, err
	}

	if isAlreadyRestored {
		return true, nil
	}

	if ptr.Deref(wasHibernating, false) {
		annotations[CNPGHibernationAnnotation] = CNPGHibernationOn
	} else {
		delete(annotations, CNPGHibernationAnnotation)
	}
	resource.SetAnnotations(annotations)

	return false, nil
}

// isHibernating reports whether the cluster is currently hibernated.
func isHibernating(annotations map[string]string) bool {
	return annotations[CNPGHibernationAnnotation] == CNPGHibernationOn
}

const (
	altinityStopOn  = "1"
	altinityStopOff = "0"
)

// AltinityStopStrategy stops and starts Altinity ClickHouse and ClickHouse Keeper installations through spec.stop.
type AltinityStopStrategy struct {
	kind          string
	logger        *zerolog.Logger
	annotationMgr utils.AnnotationManager
}

// NewAltinityStopStrategy creates a new AltinityStopStrategy.
func NewAltinityStopStrategy(
	kind string,
	logger *zerolog.Logger,
	annotationMgr utils.AnnotationManager,
) *AltinityStopStrategy {
	return &AltinityStopStrategy{
		kind:          kind,
		logger:        logger,
		annotationMgr: annotationMgr,
	}
}

// GetKind returns the resource kind.
func (s *AltinityStopStrategy) GetKind() string {
	return s.kind
}

// ApplyScaling restores, holds or sets spec.stop depending on the period target and the original value.
func (s *AltinityStopStrategy) ApplyScaling(
	_ context.Context,
	resource ResourceItem,
	periodType string,
	period *periodPkg.Period,
) (bool, error) {
	item, ok := resource.(StopFieldItem)
	if !ok {
		return false, fmt.Errorf("%s %s/%s does not expose spec.stop", s.kind, resource.GetNamespace(), resource.GetName())
	}

	origKey := utils.AnnotationsPrefix + "/" + utils.AnnotationsOrigValue
	origRaw, hasOrig := item.GetAnnotations()[origKey]
	live, _ := item.Stop()

	var original any
	if hasOrig {
		if err := kjson.Unmarshal([]byte(origRaw), &original); err != nil {
			return false, fmt.Errorf("error parsing %s annotation: %w", origKey, err)
		}
	} else {
		original = live
	}

	var target string
	switch periodType {
	case periodTypeDown:
		target = altinityStopOn
	case "up":
		target = altinityStopOff
	default:
		return s.restore(item, hasOrig, original), nil
	}

	if isAltinityStopped(original) == (target == altinityStopOn) {
		return s.restore(item, hasOrig, original), nil
	}

	if hasOrig && live == target {
		return true, nil
	}

	annotations := s.annotationMgr.AddAnnotations(item.GetAnnotations(), period)
	if !hasOrig {
		encoded, err := json.Marshal(original)
		if err != nil {
			return false, fmt.Errorf("error encoding spec.stop: %w", err)
		}
		annotations[origKey] = string(encoded)
	}
	item.SetAnnotations(annotations)
	item.SetStop(target)

	return false, nil
}

func (s *AltinityStopStrategy) restore(item StopFieldItem, hasOrig bool, original any) bool {
	if !hasOrig {
		return true
	}

	item.SetAnnotations(s.annotationMgr.RemoveAnnotations(item.GetAnnotations()))
	if original == nil {
		item.RemoveStop()
	} else {
		item.SetStop(original)
	}

	return false
}

// isAltinityStopped mirrors the operator's StringBool decoding of spec.stop.
func isAltinityStopped(value any) bool {
	switch v := value.(type) {
	case string:
		return slices.Contains([]string{"1", "true", "yes", "on", "enable", "enabled"}, strings.ToLower(v))
	case bool:
		return v
	case int64:
		return v != 0
	default:
		return false
	}
}
