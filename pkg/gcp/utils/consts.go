// Package utils provides constants for GCP resource management in the kubecloudscaler project.
package utils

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

	// OperationTimeoutMinutes is the timeout for GCP zone operation polling.
	OperationTimeoutMinutes = 5
	// OperationCheckIntervalSeconds is the polling interval for GCP zone operations.
	OperationCheckIntervalSeconds = 10
)
