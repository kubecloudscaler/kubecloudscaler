package utils

import (
	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

// GetDesiredState returns the target instance status string for the given period.
// stoppedState is InstanceStopped for vm-instances or InstanceMIGStopped for instance-group-managers:
// Instance.Status and ManagedInstance.InstanceStatus use distinct enums for their stopped state.
// When p is nil or its type is neither up nor down, defaultPeriodType selects the fallback
// (InstanceRunning for "up", otherwise stoppedState).
func GetDesiredState(p *periodPkg.Period, defaultPeriodType, stoppedState string) string {
	defaultState := stoppedState
	if defaultPeriodType == string(common.PeriodTypeUp) {
		defaultState = InstanceRunning
	}

	if p == nil {
		return defaultState
	}

	switch p.Type {
	case common.PeriodTypeUp:
		return InstanceRunning
	case common.PeriodTypeDown:
		return stoppedState
	default:
		return defaultState
	}
}
