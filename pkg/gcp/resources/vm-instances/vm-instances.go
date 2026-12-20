// Package vminstances provides VM instance scaling functionality for GCP resources.
package vminstances

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	compute "cloud.google.com/go/compute/apiv1"
	computepb "cloud.google.com/go/compute/apiv1/computepb"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	gcpUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
)

const computeInstanceKind = "ComputeInstance"

// SetState scales instances based on the current period
func (c *VMInstances) SetState(ctx context.Context) ([]common.ScalerStatusSuccess, []common.ScalerStatusFailed, error) {
	success := make([]common.ScalerStatusSuccess, 0)
	failed := make([]common.ScalerStatusFailed, 0)

	// Get all zones in the region
	zones, err := gcpUtils.GetZonesFromRegion(ctx, c.Config.Client, c.Config.ProjectID, c.Config.Region)
	if err != nil {
		return success, failed, fmt.Errorf("failed to get zones: %w", err)
	}

	// Get instances in the zones filtered by label selector (filter applied at GCP API level)
	filteredInstances, err := gcpUtils.GetInstancesInZones(ctx, c.Config.Client, c.Config.ProjectID, zones, c.Config.LabelSelector)
	if err != nil {
		return success, failed, fmt.Errorf("failed to get instances: %w", err)
	}

	if len(c.Config.Names) > 0 {
		filteredInstances = slices.DeleteFunc(filteredInstances, func(instance *computepb.Instance) bool {
			return !slices.Contains(c.Config.Names, instance.GetName())
		})
	}

	failed = c.appendMissingNames(failed, filteredInstances)

	if len(filteredInstances) == 0 {
		return c.appendEmptySelectionSuccess(success), failed, nil
	}

	desiredState := c.getDesiredState()
	for _, instance := range filteredInstances {
		instanceSuccess, instanceFailed, err := c.processInstance(ctx, instance, desiredState)
		if err != nil {
			return success, failed, err
		}
		success = append(success, instanceSuccess...)
		failed = append(failed, instanceFailed...)
	}

	return success, failed, nil
}

func (c *VMInstances) processInstance(
	ctx context.Context,
	instance *computepb.Instance,
	desiredState string,
) ([]common.ScalerStatusSuccess, []common.ScalerStatusFailed, error) {
	status := common.ScalerStatusSuccess{Kind: computeInstanceKind, Name: instance.GetName()}
	if gcpUtils.IsInstanceMIGManaged(instance) {
		if c.Logger != nil {
			c.Logger.Warn().
				Str("instance", instance.GetName()).
				Msg("skipping MIG-managed instance; use instance-group-managers resource type")
		}
		return nil, []common.ScalerStatusFailed{{
			Kind: computeInstanceKind,
			Name: instance.GetName(),
			Reason: "instance is MIG-managed and was not scaled: use the instance-group-managers resource type " +
				"(zonal MIGs only; regional MIGs are not supported)",
		}}, nil
	}
	if gcpUtils.IsInstanceTransitioning(instance) {
		return nil, []common.ScalerStatusFailed{{
			Kind:   computeInstanceKind,
			Name:   instance.GetName(),
			Reason: "instance is in transitional state",
		}}, nil
	}
	if c.isInstanceInDesiredState(instance, desiredState) {
		status.Comment = "Instance is already in the desired state"
		return []common.ScalerStatusSuccess{status}, nil, nil
	}
	if c.Config.DryRun || gcpUtils.DryRunFromContext(ctx) {
		status.Comment = "Dry run mode"
		return []common.ScalerStatusSuccess{status}, nil, nil
	}
	if err := c.applyInstanceState(ctx, instance, desiredState); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, err
		}
		return nil, []common.ScalerStatusFailed{{
			Kind:   computeInstanceKind,
			Name:   instance.GetName(),
			Reason: err.Error(),
		}}, nil
	}
	return []common.ScalerStatusSuccess{status}, nil, nil
}

func (c *VMInstances) appendEmptySelectionSuccess(
	success []common.ScalerStatusSuccess,
) []common.ScalerStatusSuccess {
	if len(c.Config.Names) > 0 {
		return success
	}
	return append(success, common.ScalerStatusSuccess{
		Kind:    computeInstanceKind,
		Name:    "",
		Comment: "No instances found with the label selector",
	})
}

func (c *VMInstances) appendMissingNames(
	failed []common.ScalerStatusFailed,
	instances []*computepb.Instance,
) []common.ScalerStatusFailed {
	foundNames := make(map[string]bool, len(instances))
	for _, instance := range instances {
		foundNames[instance.GetName()] = true
	}
	for _, name := range c.Config.Names {
		if !foundNames[name] {
			failed = append(failed, common.ScalerStatusFailed{
				Kind:   computeInstanceKind,
				Name:   name,
				Reason: fmt.Sprintf("instance %q not found or excluded by label selector", name),
			})
		}
	}
	return failed
}

// getDesiredState determines the desired state based on the current period.
// When the period type is "noaction" (e.g. during CR deletion with RestoreOnDelete=true),
// defaultPeriodType is applied — not the pre-CR VM state. This means RestoreOnDelete
// stops VMs by default ("down") unless defaultPeriodType is explicitly set to "up".
func (c *VMInstances) getDesiredState() string {
	return gcpUtils.GetDesiredState(c.Period, c.Config.DefaultPeriodType, gcpUtils.InstanceStopped)
}

// isInstanceInDesiredState checks if the instance is already in the desired state
func (c *VMInstances) isInstanceInDesiredState(instance *computepb.Instance, desiredState string) bool {
	currentState := gcpUtils.GetInstanceStatus(instance)
	return currentState == desiredState
}

// applyInstanceState applies the desired state to the instance
func (c *VMInstances) applyInstanceState(ctx context.Context, instance *computepb.Instance, desiredState string) error {
	zone := c.extractZoneFromInstance(instance)
	if zone == "" {
		return fmt.Errorf("cannot extract zone from instance %s", instance.GetName())
	}

	switch desiredState {
	case gcpUtils.InstanceRunning:
		return c.startInstance(ctx, instance, zone)
	case gcpUtils.InstanceStopped:
		return c.stopInstance(ctx, instance, zone)
	default:
		return fmt.Errorf("unknown desired state: %s", desiredState)
	}
}

// startInstance starts a stopped instance.
func (c *VMInstances) startInstance(ctx context.Context, instance *computepb.Instance, zone string) error {
	if gcpUtils.IsInstanceRunning(instance) {
		return nil
	}
	op, err := c.Config.Client.Instances.Start(ctx, &computepb.StartInstanceRequest{
		Project:  c.Config.ProjectID,
		Zone:     zone,
		Instance: instance.GetName(),
	})
	return c.finalizeInstanceMutation(ctx, op, zone, instance.GetName(), "start", "compute.instances.start", err)
}

// stopInstance stops a running instance.
func (c *VMInstances) stopInstance(ctx context.Context, instance *computepb.Instance, zone string) error {
	if gcpUtils.IsInstanceStopped(instance) {
		return nil
	}
	op, err := c.Config.Client.Instances.Stop(ctx, &computepb.StopInstanceRequest{
		Project:  c.Config.ProjectID,
		Zone:     zone,
		Instance: instance.GetName(),
	})
	return c.finalizeInstanceMutation(ctx, op, zone, instance.GetName(), "stop", "compute.instances.stop", err)
}

func (c *VMInstances) finalizeInstanceMutation(
	ctx context.Context,
	op *compute.Operation,
	zone, instanceName, actionVerb, permissionHint string,
	err error,
) error {
	if err != nil {
		return fmt.Errorf("failed to %s instance %q in zone %q (check %s permission): %w",
			actionVerb, instanceName, zone, permissionHint, err)
	}
	if op == nil || op.Name() == "" {
		return fmt.Errorf("failed to %s instance %q in zone %q: no operation returned",
			actionVerb, instanceName, zone)
	}
	if c.Config.WaitForOperation {
		return gcpUtils.WaitForZoneOperation(ctx, c.Config.Client, c.Config.ProjectID, op.Name(), zone)
	}
	return nil
}

// extractZoneFromInstance extracts the zone from the instance's self link
func (c *VMInstances) extractZoneFromInstance(instance *computepb.Instance) string {
	if instance.GetZone() == "" {
		return ""
	}

	// Extract zone from the zone URL
	// Format: https://www.googleapis.com/compute/v1/projects/PROJECT_ID/zones/ZONE_NAME
	zoneURL := strings.TrimSuffix(instance.GetZone(), "/")

	parts := strings.Split(zoneURL, "/")
	if len(parts) > 0 {
		return parts[len(parts)-1]
	}

	return ""
}
