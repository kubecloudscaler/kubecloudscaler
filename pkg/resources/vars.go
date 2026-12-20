// Package resources provides variables and constants for resource management.
package resources

import (
	"errors"
	"slices"
)

var (
	// ErrResourceNotFound is returned when a requested resource is not found.
	ErrResourceNotFound = errors.New("resource not found")
)

// availableResources is the backing list of resource types. Use GetAvailableResources() for immutable access.
var availableResources = []string{
	"deployments",
	"statefulsets",
	"cronjobs",
	"github-ars",
	"scaledobjects",
	"cnpg-clusters",
	"altinity-clickhouse-installations",
	"altinity-clickhouse-keeper-installations",
	"hpa",
}

// GetAvailableResources returns a defensive copy of the available resource types for scaling.
// Mutations to the returned slice do not affect the backing list.
func GetAvailableResources() []string {
	return slices.Clone(availableResources)
}
