package utils

import (
	"errors"

	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var (
	// ErrMatchExpressionsUnsupported is returned when a label selector uses matchExpressions.
	// GCP filters are built from matchLabels only; ignoring matchExpressions would silently widen the selection.
	ErrMatchExpressionsUnsupported = errors.New(
		"labelSelector.matchExpressions is not supported for GCP resources: use matchLabels")

	// ErrNamesAndLabelSelector is returned when both names and labelSelector are set for instance-group-managers.
	ErrNamesAndLabelSelector = errors.New(
		"names and labelSelector are mutually exclusive: use names for explicit selection " +
			"or labelSelector for instance-label-based MIG discovery, not both")

	// ErrMIGSelectionRequired is returned when instance-group-managers has neither names nor matchLabels.
	// An empty selection would target every zonal MIG in the region, including GKE node pools.
	ErrMIGSelectionRequired = errors.New(
		"names or labelSelector.matchLabels is required: an empty selection would target every zonal MIG " +
			"in the region, including GKE node pools")

	// ErrNamesSharedAcrossTypes is returned when names are set for instance-group-managers alongside other types.
	// Each resource type reads resources.names as its own resource names.
	ErrNamesSharedAcrossTypes = errors.New(
		"resources.names cannot be shared between instance-group-managers and other resource types: " +
			"use a separate Gcp resource per type")
)

// ValidateLabelSelector rejects label selectors that GCP filtering cannot honor.
// A nil selector is valid.
func ValidateLabelSelector(labelSelector *metaV1.LabelSelector) error {
	if labelSelector != nil && len(labelSelector.MatchExpressions) > 0 {
		return ErrMatchExpressionsUnsupported
	}
	return nil
}

// ValidateMIGSelection enforces the instance-group-managers selection rules:
// exactly one of names or labelSelector, and a labelSelector must carry at least one matchLabels entry.
func ValidateMIGSelection(names []string, labelSelector *metaV1.LabelSelector) error {
	if err := ValidateLabelSelector(labelSelector); err != nil {
		return err
	}
	if len(names) > 0 && labelSelector != nil {
		return ErrNamesAndLabelSelector
	}
	if len(names) == 0 && (labelSelector == nil || len(labelSelector.MatchLabels) == 0) {
		return ErrMIGSelectionRequired
	}
	return nil
}
