// Package instancegroupmanagers provides period-based start/stop of MIG-managed instances.
package instancegroupmanagers

import (
	"context"
	"errors"
	"fmt"
	"slices"

	compute "cloud.google.com/go/compute/apiv1"
	computepb "cloud.google.com/go/compute/apiv1/computepb"
	"google.golang.org/api/iterator"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	gcpUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
)

const (
	// migKind is the ScalerStatus Kind for Managed Instance Groups.
	migKind = "InstanceGroupManager"

	// managedInstanceActionNone is the CurrentAction value when the MIG has no pending work on an instance.
	managedInstanceActionNone = "NONE"

	// migInstanceStopped is the ManagedInstance.InstanceStatus value after instanceGroupManagers.stopInstances.
	// This is distinct from gcpUtils.InstanceStopped ("TERMINATED") which is the Instance.Status value
	// produced by plain instances.stop. The ManagedInstance proto uses a separate enum where
	// stopInstances yields "STOPPED", not "TERMINATED".
	migInstanceStopped = gcpUtils.InstanceMIGStopped
)

type migTarget struct {
	name string
	zone string
}

// SetState stops or starts all managed instances in the selected MIGs based on the current period.
//
// Selection strategy (mutually exclusive):
//   - LabelSelector set: discover MIG names by reading the created-by metadata of instances
//     that match the selector (matchLabels only); the MIG-aware stop/start API is still used.
//   - Names set (or neither): enumerate zone-level MIGs, filtered by name when Names is non-empty.
//
// Only zonal MIGs are supported. Regional MIGs are not mutated.
func (c *InstanceGroupManagers) SetState(ctx context.Context) ([]common.ScalerStatusSuccess, []common.ScalerStatusFailed, error) {
	success := make([]common.ScalerStatusSuccess, 0)
	failed := make([]common.ScalerStatusFailed, 0)

	zones, err := gcpUtils.GetZonesFromRegion(ctx, c.Config.Client, c.Config.ProjectID, c.Config.Region)
	if err != nil {
		return success, failed, fmt.Errorf("failed to get zones: %w", err)
	}

	desiredState := c.getDesiredState()

	var targets []migTarget
	if c.Config.LabelSelector != nil {
		discovery, err := gcpUtils.GetMIGNamesFromInstanceLabels(
			ctx, c.Config.Client, c.Config.ProjectID, zones, c.Config.LabelSelector,
		)
		if err != nil {
			return success, failed, fmt.Errorf("failed to discover MIGs from instance labels: %w", err)
		}
		if discovery.MatchedInstances > 0 && len(discovery.Refs) == 0 {
			comment := fmt.Sprintf(
				"%d labeled instance(s) matched but none belong to a zonal MIG"+
					" (skipped standalone=%d, regional=%d); only zonal MIGs are supported",
				discovery.MatchedInstances, discovery.SkippedStandalone, discovery.SkippedRegional,
			)
			if c.Logger != nil {
				c.Logger.Warn().
					Int("matched", discovery.MatchedInstances).
					Int("skippedStandalone", discovery.SkippedStandalone).
					Int("skippedRegional", discovery.SkippedRegional).
					Msg("label discovery found no zonal MIGs")
			}
			failed = append(failed, common.ScalerStatusFailed{
				Kind:   migKind,
				Name:   "",
				Reason: comment,
			})
			return success, failed, nil
		}
		for _, ref := range discovery.Refs {
			targets = append(targets, migTarget{name: ref.Name, zone: ref.Zone})
		}
	} else {
		// List MIGs in every zone before mutating any, so a mid-loop list error
		// cannot drop already-applied successes from the status.
		for _, zone := range zones {
			migs, err := c.listMIGsInZone(ctx, zone)
			if err != nil {
				return success, failed, fmt.Errorf("failed to list instance group managers in zone %q: %w", zone, err)
			}
			for _, mig := range migs {
				targets = append(targets, migTarget{name: mig.GetName(), zone: zone})
			}
		}
		if len(c.Config.Names) > 0 {
			foundNames := make(map[string]struct{}, len(targets))
			for _, t := range targets {
				foundNames[t.name] = struct{}{}
			}
			for _, name := range c.Config.Names {
				if _, ok := foundNames[name]; !ok {
					failed = append(failed, common.ScalerStatusFailed{
						Kind:   migKind,
						Name:   name,
						Reason: "MIG not found in region (zonal MIGs only; check name/region or use a zonal MIG)",
					})
					if c.Logger != nil {
						c.Logger.Warn().Str("mig", name).Msg("configured MIG name not found")
					}
				}
			}
		}
	}

	if len(targets) == 0 && len(failed) == 0 {
		success = append(success, common.ScalerStatusSuccess{
			Kind:    migKind,
			Name:    "",
			Comment: "No instance group managers found",
		})
		if c.Logger != nil {
			c.Logger.Info().Msg("no instance group managers found")
		}
		return success, failed, nil
	}

	for _, t := range targets {
		migSuccess, migFailed := c.processMIGByName(ctx, t.name, t.zone, desiredState)
		success = append(success, migSuccess...)
		failed = append(failed, migFailed...)
	}

	return success, failed, nil
}

// listMIGsInZone lists all MIGs in a zone and filters by Config.Names when set.
func (c *InstanceGroupManagers) listMIGsInZone(ctx context.Context, zone string) ([]*computepb.InstanceGroupManager, error) {
	it := c.Config.Client.InstanceGroupManagers.List(ctx, &computepb.ListInstanceGroupManagersRequest{
		Project: c.Config.ProjectID,
		Zone:    zone,
	})

	var migs []*computepb.InstanceGroupManager
	for {
		mig, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf(
				"failed to list instance group managers in zone %q of project %q "+
					"(check that the service account has compute.instanceGroupManagers.list permission): %w",
				zone, c.Config.ProjectID, err,
			)
		}
		if c.isMIGSelected(mig) {
			migs = append(migs, mig)
		}
	}

	return migs, nil
}

// isMIGSelected returns true if the MIG should be managed. When no names are configured, all MIGs are selected.
func (c *InstanceGroupManagers) isMIGSelected(mig *computepb.InstanceGroupManager) bool {
	if len(c.Config.Names) == 0 {
		return true
	}
	return slices.Contains(c.Config.Names, mig.GetName())
}

// processMIGByName lists managed instances in a MIG, determines which ones need a state change,
// then calls StopInstances or StartInstances on the MIG with those instance URLs.
func (c *InstanceGroupManagers) processMIGByName(
	ctx context.Context,
	migName, zone, desiredState string,
) ([]common.ScalerStatusSuccess, []common.ScalerStatusFailed) {
	statusName := zone + "/" + migName
	status := common.ScalerStatusSuccess{
		Kind: migKind,
		Name: statusName,
	}

	instances, err := c.listManagedInstances(ctx, migName, zone)
	if err != nil {
		return nil, []common.ScalerStatusFailed{{
			Kind:   migKind,
			Name:   statusName,
			Reason: err.Error(),
		}}
	}

	toChange, skippedTransitioning := planMIGInstanceChanges(instances, desiredState)

	if len(toChange) == 0 {
		status.Comment = migNoChangeComment(len(instances), skippedTransitioning)
		if skippedTransitioning > 0 && c.Logger != nil {
			c.Logger.Info().
				Str("mig", statusName).
				Int("transitioning", skippedTransitioning).
				Msg("skipping MIG instances still transitioning")
		}
		return []common.ScalerStatusSuccess{status}, nil
	}

	if c.Config.DryRun {
		status.Comment = "Dry run mode"
		if c.Logger != nil {
			c.Logger.Info().
				Str("mig", statusName).
				Int("toChange", len(toChange)).
				Msg("dry-run: would change MIG instance state")
		}
		return []common.ScalerStatusSuccess{status}, nil
	}

	if err := c.applyMIGState(ctx, migName, zone, desiredState, toChange); err != nil {
		if c.Logger != nil {
			c.Logger.Error().Err(err).Str("mig", statusName).Msg("failed to apply MIG state")
		}
		return nil, []common.ScalerStatusFailed{{
			Kind:   migKind,
			Name:   statusName,
			Reason: err.Error(),
		}}
	}

	return []common.ScalerStatusSuccess{status}, nil
}

// planMIGInstanceChanges returns instance URLs that need a state change and how many were skipped
// because the MIG still has a pending CurrentAction on them.
func planMIGInstanceChanges(instances []*computepb.ManagedInstance, desiredState string) (toChange []string, skippedTransitioning int) {
	toChange = make([]string, 0, len(instances))
	for _, inst := range instances {
		if isManagedInstanceTransitioning(inst) {
			skippedTransitioning++
			continue
		}
		if !isManagedInstanceInDesiredState(inst, desiredState) {
			toChange = append(toChange, inst.GetInstance())
		}
	}
	return toChange, skippedTransitioning
}

// migNoChangeComment builds an accurate status comment when no instances are ready to change.
func migNoChangeComment(instanceCount, skippedTransitioning int) string {
	if instanceCount == 0 {
		return "MIG has no managed instances"
	}
	if skippedTransitioning > 0 {
		return fmt.Sprintf("%d instance(s) still transitioning; none ready to change", skippedTransitioning)
	}
	return "All instances are already in the desired state"
}

// listManagedInstances returns all managed instances in a MIG.
func (c *InstanceGroupManagers) listManagedInstances(
	ctx context.Context,
	migName, zone string,
) ([]*computepb.ManagedInstance, error) {
	it := c.Config.Client.InstanceGroupManagers.ListManagedInstances(
		ctx,
		&computepb.ListManagedInstancesInstanceGroupManagersRequest{
			InstanceGroupManager: migName,
			Project:              c.Config.ProjectID,
			Zone:                 zone,
		},
	)

	var instances []*computepb.ManagedInstance
	for {
		inst, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf(
				"failed to list managed instances for MIG %q in zone %q "+
					"(check compute.instanceGroupManagers.list permission): %w",
				migName, zone, err,
			)
		}
		instances = append(instances, inst)
	}

	return instances, nil
}

// applyMIGState calls StopInstances or StartInstances on the MIG for the given instance URLs.
func (c *InstanceGroupManagers) applyMIGState(
	ctx context.Context,
	migName, zone, desiredState string,
	instances []string,
) error {
	switch desiredState {
	case gcpUtils.InstanceRunning:
		return c.startMIGInstances(ctx, migName, zone, instances)
	case migInstanceStopped:
		return c.stopMIGInstances(ctx, migName, zone, instances)
	default:
		return fmt.Errorf("unknown desired state: %s", desiredState)
	}
}

// stopMIGInstances calls instanceGroupManagers.stopInstances. The MIG autohealer stands down
// and boot disks are preserved (unlike a plain instances.stop which triggers RECREATING).
func (c *InstanceGroupManagers) stopMIGInstances(
	ctx context.Context,
	migName, zone string,
	instances []string,
) error {
	op, err := c.Config.Client.InstanceGroupManagers.StopInstances(
		ctx,
		&computepb.StopInstancesInstanceGroupManagerRequest{
			InstanceGroupManager: migName,
			Project:              c.Config.ProjectID,
			Zone:                 zone,
			InstanceGroupManagersStopInstancesRequestResource: &computepb.InstanceGroupManagersStopInstancesRequest{
				Instances: instances,
			},
		},
	)
	return c.finalizeIGMMutation(ctx, op, zone, migName, "stop", "compute.instanceGroupManagers.stopInstances", err)
}

// startMIGInstances calls instanceGroupManagers.startInstances.
func (c *InstanceGroupManagers) startMIGInstances(
	ctx context.Context,
	migName, zone string,
	instances []string,
) error {
	op, err := c.Config.Client.InstanceGroupManagers.StartInstances(
		ctx,
		&computepb.StartInstancesInstanceGroupManagerRequest{
			InstanceGroupManager: migName,
			Project:              c.Config.ProjectID,
			Zone:                 zone,
			InstanceGroupManagersStartInstancesRequestResource: &computepb.InstanceGroupManagersStartInstancesRequest{
				Instances: instances,
			},
		},
	)
	return c.finalizeIGMMutation(ctx, op, zone, migName, "start", "compute.instanceGroupManagers.startInstances", err)
}

func (c *InstanceGroupManagers) finalizeIGMMutation(
	ctx context.Context,
	op *compute.Operation,
	zone, migName, actionVerb, permissionHint string,
	err error,
) error {
	if err != nil {
		return fmt.Errorf("failed to %s instances in MIG %q in zone %q (check %s permission): %w",
			actionVerb, migName, zone, permissionHint, err)
	}
	if op == nil {
		return fmt.Errorf("failed to %s instances in MIG %q in zone %q: nil operation returned",
			actionVerb, migName, zone)
	}
	if c.Config.WaitForOperation {
		return gcpUtils.WaitForZoneOperation(ctx, c.Config.Client, c.Config.ProjectID, op.Name(), zone)
	}
	if c.Logger != nil {
		c.Logger.Info().
			Str("mig", zone+"/"+migName).
			Str("action", actionVerb).
			Str("operation", op.Name()).
			Msg("MIG mutation accepted; not waiting for operation completion (waitForOperation=false)")
	}
	return nil
}

// getDesiredState determines the desired state based on the current period.
// Uses migInstanceStopped ("STOPPED") — not gcpUtils.InstanceStopped ("TERMINATED") — because
// ManagedInstance.InstanceStatus uses a distinct proto enum from Instance.Status.
// When Period is nil, DefaultPeriodType (and restoreOnDelete / no-action flows) drives the fallback
// via GetDesiredState, same as vm-instances.
func (c *InstanceGroupManagers) getDesiredState() string {
	return gcpUtils.GetDesiredState(c.Period, c.Config.DefaultPeriodType, migInstanceStopped)
}

// isManagedInstanceTransitioning returns true when the MIG has a pending action on the instance.
// Instances in transition should be skipped to avoid conflicting operations.
func isManagedInstanceTransitioning(inst *computepb.ManagedInstance) bool {
	action := inst.GetCurrentAction()
	return action != "" && action != managedInstanceActionNone
}

// isManagedInstanceInDesiredState returns true when the instance already matches desiredState.
// When the desired state is STOPPED, TERMINATED is also accepted so a one-off status variance
// does not re-issue stopInstances every reconcile.
func isManagedInstanceInDesiredState(inst *computepb.ManagedInstance, desiredState string) bool {
	status := inst.GetInstanceStatus()
	if desiredState == migInstanceStopped {
		return status == migInstanceStopped || status == gcpUtils.InstanceStopped
	}
	return status == desiredState
}
