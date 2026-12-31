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
	// InstanceProvisioning is the GCP instance provisioning state.
	InstanceProvisioning = "PROVISIONING"
	// InstanceStaging is the GCP instance staging state.
	InstanceStaging = "STAGING"
	// InstanceSuspending is the GCP instance suspending state.
	InstanceSuspending = "SUSPENDING"
	// InstanceRepairing is the GCP instance repairing state.
	InstanceRepairing = "REPAIRING"
	// InstanceDeprovisioning is the GCP instance deprovisioning state.
	InstanceDeprovisioning = "DEPROVISIONING"
	// InstancePending is the GCP instance pending state.
	InstancePending = "PENDING"
	// InstancePendingStop is the GCP instance pending-stop state.
	InstancePendingStop = "PENDING_STOP"

	// operationTimeout is the timeout for GCP zone and region operation polling.
	operationTimeout = 5 * time.Minute
)
