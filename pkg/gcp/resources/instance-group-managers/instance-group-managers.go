// Package instancegroupmanagers provides period-based start/stop of MIG-managed instances.
package instancegroupmanagers

import (
	"context"
	"errors"
	"fmt"
	"slices"

	compute "cloud.google.com/go/compute/apiv1"
	computepb "cloud.google.com/go/compute/apiv1/computepb"
	"github.com/rs/zerolog"
	"google.golang.org/api/iterator"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	gcpUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
)

const (
	// migKind is the ScalerStatus Kind for Managed Instance Groups.
	migKind = "InstanceGroupManager"

	// managedInstanceActionNone is the CurrentAction value when the MIG has no pending work on an instance.
	managedInstanceActionNone = "NONE"

	// migGetPermission is the IAM permission required by instanceGroupManagers.listManagedInstances.
	migGetPermission = "compute.instanceGroupManagers.get"
	// migListPermission is the IAM permission required by instanceGroupManagers.list.
	migListPermission = "compute.instanceGroupManagers.list"
	// migUpdatePermission is the IAM permission required by stopInstances and startInstances.
	migUpdatePermission = "compute.instanceGroupManagers.update"
)

// SetState stops or starts all managed instances in the selected MIGs based on the current period.
//
// Selection strategy (exactly one is required, see gcpUtils.ValidateMIGSelection):
//   - LabelSelector set: discover MIGs by reading the created-by metadata of instances that match
//     the selector (matchLabels only). Every managed instance of each discovered MIG is scaled,
//     not only the labeled ones.
//   - Names set: enumerate zonal MIGs and keep those whose name is listed.
//
// Only zonal MIGs are supported. Regional MIGs are not mutated.
func (c *InstanceGroupManagers) SetState(ctx context.Context) ([]common.ScalerStatusSuccess, []common.ScalerStatusFailed, error) {
	success := make([]common.ScalerStatusSuccess, 0)
	failed := make([]common.ScalerStatusFailed, 0)

	zones, err := gcpUtils.GetZonesFromRegion(ctx, c.Config.Client, c.Config.ProjectID, c.Config.Region)
	if err != nil {
		return success, failed, fmt.Errorf("failed to get zones: %w", err)
	}

	var (
		targets         []gcpUtils.MIGRef
		selectionFailed []common.ScalerStatusFailed
	)
	if c.Config.LabelSelector != nil {
		targets, selectionFailed, err = c.discoverByLabels(ctx, zones)
	} else {
		targets, selectionFailed, err = c.discoverByNames(ctx, zones)
	}
	if err != nil {
		return success, failed, err
	}
	failed = append(failed, selectionFailed...)

	if len(targets) == 0 {
		if len(failed) == 0 {
			success = append(success, common.ScalerStatusSuccess{
				Kind:    migKind,
				Comment: "No instance group managers found",
			})
			c.logger().Info().Msg("no instance group managers found")
		}
		return success, failed, nil
	}

	desiredState := c.getDesiredState()
	for _, t := range targets {
		migSuccess, migFailed, err := c.processMIG(ctx, t, desiredState)
		if err != nil {
			return success, failed, err
		}
		success = append(success, migSuccess...)
		failed = append(failed, migFailed...)
	}

	return success, failed, nil
}

// discoverByLabels resolves the zonal MIGs owning the instances matched by Config.LabelSelector.
// Matched instances that are standalone or in a regional MIG are reported as one failed entry,
// since they will not be scaled.
func (c *InstanceGroupManagers) discoverByLabels(
	ctx context.Context,
	zones []string,
) ([]gcpUtils.MIGRef, []common.ScalerStatusFailed, error) {
	discovery, err := gcpUtils.GetMIGNamesFromInstanceLabels(
		ctx, c.Config.Client, c.Config.ProjectID, zones, c.Config.LabelSelector,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to discover MIGs from instance labels: %w", err)
	}

	skipped := discovery.SkippedStandalone + discovery.SkippedRegional
	if skipped == 0 {
		return discovery.Refs, nil, nil
	}

	c.logger().Warn().
		Int("matched", discovery.MatchedInstances).
		Int("skippedStandalone", discovery.SkippedStandalone).
		Int("skippedRegional", discovery.SkippedRegional).
		Msg("labeled instances outside a zonal MIG are not scaled")
	return discovery.Refs, []common.ScalerStatusFailed{{
		Kind: migKind,
		Reason: fmt.Sprintf(
			"%d of %d labeled instance(s) are not in a zonal MIG and were not scaled "+
				"(standalone=%d, regional MIG=%d); only zonal MIGs are supported",
			skipped, discovery.MatchedInstances, discovery.SkippedStandalone, discovery.SkippedRegional,
		),
	}}, nil
}

// discoverByNames lists zonal MIGs in every zone and keeps those named in Config.Names.
// All zones are listed before any mutation, so a list error cannot drop already-applied successes.
// A zone that cannot be listed is reported as failed and the other zones are still processed;
// an error is returned only when every zone fails.
func (c *InstanceGroupManagers) discoverByNames(
	ctx context.Context,
	zones []string,
) ([]gcpUtils.MIGRef, []common.ScalerStatusFailed, error) {
	var (
		targets  []gcpUtils.MIGRef
		failed   []common.ScalerStatusFailed
		listErrs []error
	)
	for _, zone := range zones {
		migs, err := c.listMIGsInZone(ctx, zone)
		if err != nil {
			listErrs = append(listErrs, err)
			failed = append(failed, common.ScalerStatusFailed{Kind: migKind, Name: zone, Reason: err.Error()})
			c.logger().Error().Err(err).Str("zone", zone).Msg("failed to list instance group managers")
			continue
		}
		for _, mig := range migs {
			targets = append(targets, gcpUtils.MIGRef{Name: mig.GetName(), Zone: zone})
		}
	}
	if len(zones) > 0 && len(listErrs) == len(zones) {
		return nil, nil, fmt.Errorf("failed to list instance group managers in every zone: %w", errors.Join(listErrs...))
	}

	notFoundReason := "MIG not found in region (zonal MIGs only; check name/region or use a zonal MIG)"
	if len(listErrs) > 0 {
		notFoundReason += "; some zones could not be listed"
	}
	for _, name := range c.Config.Names {
		if !slices.ContainsFunc(targets, func(t gcpUtils.MIGRef) bool { return t.Name == name }) {
			failed = append(failed, common.ScalerStatusFailed{Kind: migKind, Name: name, Reason: notFoundReason})
			c.logger().Warn().Str("mig", name).Msg("configured MIG name not found")
		}
	}

	return targets, failed, nil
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
				"failed to list instance group managers in zone %q of project %q (check %s permission): %w",
				zone, c.Config.ProjectID, migListPermission, err,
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

// processMIG lists managed instances in a MIG, determines which ones need a state change,
// then calls StopInstances or StartInstances on the MIG with those instance URLs.
func (c *InstanceGroupManagers) processMIG(
	ctx context.Context,
	ref gcpUtils.MIGRef,
	desiredState string,
) ([]common.ScalerStatusSuccess, []common.ScalerStatusFailed, error) {
	statusName := ref.Zone + "/" + ref.Name
	fail := func(err error, msg string) []common.ScalerStatusFailed {
		c.logger().Error().Err(err).Str("mig", statusName).Msg(msg)
		return []common.ScalerStatusFailed{{Kind: migKind, Name: statusName, Reason: err.Error()}}
	}

	instances, err := c.listManagedInstances(ctx, ref)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, err
		}
		return nil, fail(err, "failed to list MIG managed instances"), nil
	}

	status := common.ScalerStatusSuccess{Kind: migKind, Name: statusName}
	toChange, skippedTransitioning := planMIGInstanceChanges(instances, desiredState)

	if len(toChange) == 0 {
		status.Comment = migNoChangeComment(len(instances), skippedTransitioning)
		if skippedTransitioning > 0 {
			c.logger().Info().
				Str("mig", statusName).
				Int("transitioning", skippedTransitioning).
				Msg("skipping MIG instances still transitioning")
		}
		return []common.ScalerStatusSuccess{status}, nil, nil
	}

	if c.Config.DryRun || gcpUtils.DryRunFromContext(ctx) {
		status.Comment = "Dry run mode"
		c.logger().Info().
			Str("mig", statusName).
			Int("toChange", len(toChange)).
			Msg("dry-run: would change MIG instance state")
		return []common.ScalerStatusSuccess{status}, nil, nil
	}

	status.Comment, err = c.applyMIGState(ctx, ref, desiredState, toChange)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, err
		}
		return nil, fail(err, "failed to apply MIG state"), nil
	}

	return []common.ScalerStatusSuccess{status}, nil, nil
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
		// An instance without a URL cannot be targeted by stopInstances/startInstances.
		if inst.GetInstance() == "" {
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
	ref gcpUtils.MIGRef,
) ([]*computepb.ManagedInstance, error) {
	it := c.Config.Client.InstanceGroupManagers.ListManagedInstances(
		ctx,
		&computepb.ListManagedInstancesInstanceGroupManagersRequest{
			InstanceGroupManager: ref.Name,
			Project:              c.Config.ProjectID,
			Zone:                 ref.Zone,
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
				"failed to list managed instances for MIG %q in zone %q (check %s permission): %w",
				ref.Name, ref.Zone, migGetPermission, err,
			)
		}
		instances = append(instances, inst)
	}

	return instances, nil
}

// applyMIGState calls StopInstances or StartInstances on the MIG for the given instance URLs and
// returns the status comment. stopInstances keeps the MIG autohealer from recreating the instances
// and preserves boot disks (unlike a plain instances.stop which triggers RECREATING).
func (c *InstanceGroupManagers) applyMIGState(
	ctx context.Context,
	ref gcpUtils.MIGRef,
	desiredState string,
	instances []string,
) (string, error) {
	var (
		op     *compute.Operation
		err    error
		action string
	)
	switch desiredState {
	case gcpUtils.InstanceRunning:
		action = "start"
		op, err = c.Config.Client.InstanceGroupManagers.StartInstances(ctx, &computepb.StartInstancesInstanceGroupManagerRequest{
			InstanceGroupManager: ref.Name,
			Project:              c.Config.ProjectID,
			Zone:                 ref.Zone,
			InstanceGroupManagersStartInstancesRequestResource: &computepb.InstanceGroupManagersStartInstancesRequest{
				Instances: instances,
			},
		})
	case gcpUtils.InstanceMIGStopped:
		action = "stop"
		op, err = c.Config.Client.InstanceGroupManagers.StopInstances(ctx, &computepb.StopInstancesInstanceGroupManagerRequest{
			InstanceGroupManager: ref.Name,
			Project:              c.Config.ProjectID,
			Zone:                 ref.Zone,
			InstanceGroupManagersStopInstancesRequestResource: &computepb.InstanceGroupManagersStopInstancesRequest{
				Instances: instances,
			},
		})
	default:
		return "", fmt.Errorf("unknown desired state: %s", desiredState)
	}
	return c.finalizeIGMMutation(ctx, op, ref, action, len(instances), err)
}

// finalizeIGMMutation turns the mutation result into a status comment, waiting for the operation
// when WaitForOperation is set. Success means the MIG accepted (or completed) the request;
// per-instance outcomes are re-evaluated on the next reconcile.
func (c *InstanceGroupManagers) finalizeIGMMutation(
	ctx context.Context,
	op *compute.Operation,
	ref gcpUtils.MIGRef,
	action string,
	count int,
	err error,
) (string, error) {
	if err != nil {
		return "", fmt.Errorf("failed to %s %d instance(s) in MIG %q in zone %q (check %s permission): %w",
			action, count, ref.Name, ref.Zone, migUpdatePermission, err)
	}
	if op == nil || op.Name() == "" {
		return "", fmt.Errorf("failed to %s instances in MIG %q in zone %q: no operation returned",
			action, ref.Name, ref.Zone)
	}
	if !c.Config.WaitForOperation {
		c.logger().Info().
			Str("mig", ref.Zone+"/"+ref.Name).
			Str("action", action).
			Str("operation", op.Name()).
			Msg("MIG mutation accepted; not waiting for operation completion (waitForOperation=false)")
		return fmt.Sprintf("%s requested for %d instance(s); operation %s not awaited", action, count, op.Name()), nil
	}
	if err := gcpUtils.WaitForZoneOperation(ctx, c.Config.Client, c.Config.ProjectID, op.Name(), ref.Zone); err != nil {
		return "", fmt.Errorf("%s requested for %d instance(s) in MIG %q (operation %q) but did not complete successfully: %w",
			action, count, ref.Name, op.Name(), err)
	}
	return fmt.Sprintf("%s completed for %d instance(s)", action, count), nil
}

// getDesiredState determines the desired state based on the current period.
// Uses gcpUtils.InstanceMIGStopped ("STOPPED"), not gcpUtils.InstanceStopped ("TERMINATED"), because
// ManagedInstance.InstanceStatus uses a distinct enum from Instance.Status.
func (c *InstanceGroupManagers) getDesiredState() string {
	return gcpUtils.GetDesiredState(c.Period, c.Config.DefaultPeriodType, gcpUtils.InstanceMIGStopped)
}

// logger returns the configured logger, or a no-op logger when none is set.
func (c *InstanceGroupManagers) logger() *zerolog.Logger {
	if c.Logger != nil {
		return c.Logger
	}
	nop := zerolog.Nop()
	return &nop
}

// isManagedInstanceTransitioning returns true when the MIG has a pending action on the instance.
func isManagedInstanceTransitioning(inst *computepb.ManagedInstance) bool {
	action := inst.GetCurrentAction()
	return action != "" && action != managedInstanceActionNone
}

// isManagedInstanceInDesiredState returns true when the instance already matches desiredState.
// When the desired state is STOPPED, TERMINATED also counts as stopped: an instance stopped outside
// the MIG API reports TERMINATED, and re-issuing stopInstances for it every reconcile is pointless.
func isManagedInstanceInDesiredState(inst *computepb.ManagedInstance, desiredState string) bool {
	status := inst.GetInstanceStatus()
	if desiredState == gcpUtils.InstanceMIGStopped {
		return status == gcpUtils.InstanceMIGStopped || status == gcpUtils.InstanceStopped
	}
	return status == desiredState
}
