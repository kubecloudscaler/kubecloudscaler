// Package utils provides constants for GCP resource management in the kubecloudscaler project.
package utils

import "time"

// GCP-specific constants.
const (
	// DefaultResource is the default GCP resource type for scaling.
	DefaultResource = "vm-instances"
	// InstanceRunning is the GCP instance running state.
	InstanceRunning = "RUNNING"
	// InstanceStopped is the GCP Instance.Status value after instances.stop.
	InstanceStopped = "TERMINATED"
	// InstanceMIGStopped is the ManagedInstance.InstanceStatus value after
	// instanceGroupManagers.stopInstances. Distinct from InstanceStopped.
	InstanceMIGStopped = "STOPPED"
	// InstanceStopping is the GCP instance stopping state.
	InstanceStopping = "STOPPING"
	// InstanceStarting is the GCP instance starting state.
	InstanceStarting = "STARTING"

	// operationTimeout is the timeout for GCP zone operation polling.
	operationTimeout = 5 * time.Minute
	// operationCheckInterval is the polling interval for GCP zone operations.
	operationCheckInterval = 10 * time.Second
)
