// Package instancegroupmanagers provides period-based start/stop of MIG-managed instances.
package instancegroupmanagers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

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

	// targetShapeEven is the default regional MIG target distribution shape.
	targetShapeEven = "EVEN"
	// redistributionNone is the instanceRedistributionType that lets a regional EVEN MIG stop or start specific instances.
	redistributionNone = "NONE"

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
//   - Names set: enumerate the zonal MIGs of every zone and the regional MIGs of the region,
//     and keep those whose name is listed. A name matching several MIGs is reported as ambiguous.
//
// Zonal and regional MIGs are both supported; regional ones only when the ClientSet carries a
// RegionInstanceGroupManagers client, otherwise they are reported as skipped.
func (c *InstanceGroupManagers) SetState(ctx context.Context) ([]common.ScalerStatusSuccess, []common.ScalerStatusFailed, error) {
	success := make([]common.ScalerStatusSuccess, 0)
	failed := make([]common.ScalerStatusFailed, 0)

	zones, err := gcpUtils.GetZonesFromRegion(ctx, c.Config.Client, c.Config.ProjectID, c.Config.Region)
	if err != nil {
		return success, failed, fmt.Errorf("failed to get zones: %w", err)
	}

	var (
		targets         []gcpUtils.MIGRef
		claims          map[gcpUtils.MIGRef][]*computepb.Instance
		selectionFailed []common.ScalerStatusFailed
	)
	if c.Config.LabelSelector != nil {
		targets, claims, selectionFailed, err = c.discoverByLabels(ctx, zones)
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
		migSuccess, migFailed, err := c.processMIG(ctx, t, claims[t], desiredState)
		if err != nil {
			return success, failed, err
		}
		success = append(success, migSuccess...)
		failed = append(failed, migFailed...)
	}

	return success, failed, nil
}

// regionalSupported reports whether the ClientSet can reach regional MIGs.
func (c *InstanceGroupManagers) regionalSupported() bool {
	return c.Config.Client.RegionInstanceGroupManagers != nil
}

// discoverByLabels resolves the zonal and regional MIGs owning the instances matched by Config.LabelSelector.
// Matched standalone instances are reported as one failed entry, since they will not be scaled, and so are
// regional MIG members when regional MIGs are not supported, and each instance whose created-by names a MIG
// outside the configured region or its zones.
// The returned claims let processMIG check that the claiming instances are really managed by each MIG.
func (c *InstanceGroupManagers) discoverByLabels(
	ctx context.Context,
	zones []string,
) ([]gcpUtils.MIGRef, map[gcpUtils.MIGRef][]*computepb.Instance, []common.ScalerStatusFailed, error) {
	region := ""
	if c.regionalSupported() {
		region = c.Config.Region
	}
	discovery, err := gcpUtils.DiscoverMIGsFromInstanceLabels(
		ctx, c.Config.Client, c.Config.ProjectID, region, zones, c.Config.LabelSelector,
	)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to discover MIGs from instance labels: %w", err)
	}

	var failed []common.ScalerStatusFailed
	for _, name := range discovery.Rejected {
		c.logger().Warn().Str("instance", name).Msg("created-by names a MIG outside the configured region or its zones")
		failed = append(failed, common.ScalerStatusFailed{
			Kind:   migKind,
			Name:   name,
			Reason: "created-by names a MIG outside the configured region or its zones; skipped",
		})
	}

	if discovery.SkippedRegional > 0 {
		c.logger().Warn().Int("skippedRegional", discovery.SkippedRegional).
			Msg("labeled instances of regional MIGs are not scaled: no RegionInstanceGroupManagers client")
		failed = append(failed, common.ScalerStatusFailed{
			Kind: migKind,
			Reason: fmt.Sprintf(
				"%d labeled instance(s) belong to a regional MIG and were not scaled: no RegionInstanceGroupManagers client",
				discovery.SkippedRegional,
			),
		})
	}

	if discovery.SkippedStandalone > 0 {
		c.logger().Warn().
			Int("matched", discovery.MatchedInstances).
			Int("skippedStandalone", discovery.SkippedStandalone).
			Msg("labeled instances outside a MIG are not scaled")
		failed = append(failed, common.ScalerStatusFailed{
			Kind: migKind,
			Reason: fmt.Sprintf(
				"%d of %d labeled instance(s) are not in a MIG and were not scaled; use the vm-instances resource type for them",
				discovery.SkippedStandalone, discovery.MatchedInstances,
			),
		})
	}
	return discovery.Refs, discovery.Claims, failed, nil
}

// discoverByNames lists the zonal MIGs of every zone and the regional MIGs of the region,
// and keeps those named in Config.Names.
// Every location is listed before any mutation, so a list error cannot drop already-applied successes.
// A location that cannot be listed is reported as failed and the others are still processed;
// an error is returned only when every location fails. A region list failure is only logged when every
// name resolved in a zone, since it then cannot hide a missing MIG (it can still hide a same-name regional one).
func (c *InstanceGroupManagers) discoverByNames(
	ctx context.Context,
	zones []string,
) ([]gcpUtils.MIGRef, []common.ScalerStatusFailed, error) {
	locations := make([]gcpUtils.MIGRef, 0, len(zones)+1)
	for _, zone := range zones {
		locations = append(locations, gcpUtils.MIGRef{Zone: zone})
	}
	if c.regionalSupported() {
		locations = append(locations, gcpUtils.MIGRef{Region: c.Config.Region})
	}

	var (
		found       []gcpUtils.MIGRef
		listErrs    []error
		listFailed  []common.ScalerStatusFailed
		regionError error
	)
	for _, loc := range locations {
		migs, err := c.listMIGs(ctx, loc)
		if err != nil {
			listErrs = append(listErrs, err)
			if loc.IsRegional() {
				regionError = err
			} else {
				listFailed = append(listFailed, common.ScalerStatusFailed{Kind: migKind, Name: loc.Location(), Reason: err.Error()})
			}
			c.logger().Error().Err(err).Str("location", loc.Location()).Msg("failed to list instance group managers")
			continue
		}
		for _, mig := range migs {
			ref := loc
			ref.Name = mig.GetName()
			found = append(found, ref)
		}
	}
	if len(listErrs) == len(locations) {
		return nil, nil, fmt.Errorf("failed to list instance group managers in every zone and region: %w", errors.Join(listErrs...))
	}

	targets, unresolved := c.resolveNames(found, len(listErrs) > 0)
	if regionError != nil && len(unresolved) > 0 {
		listFailed = append(listFailed, common.ScalerStatusFailed{Kind: migKind, Name: c.Config.Region, Reason: regionError.Error()})
	}
	return targets, append(listFailed, unresolved...), nil
}

// resolveNames maps each configured name to exactly one listed MIG. A name with no match is reported as not
// found, and a name matching several MIGs (zonal and regional, or several zones) as ambiguous, without mutating any.
func (c *InstanceGroupManagers) resolveNames(
	found []gcpUtils.MIGRef,
	partialList bool,
) ([]gcpUtils.MIGRef, []common.ScalerStatusFailed) {
	notFoundReason := "MIG not found in region or its zones (check name/region)"
	if partialList {
		notFoundReason += "; some locations could not be listed"
	}

	var (
		targets []gcpUtils.MIGRef
		failed  []common.ScalerStatusFailed
	)
	for i, name := range c.Config.Names {
		if slices.Contains(c.Config.Names[:i], name) {
			continue
		}
		var matches []string
		for _, ref := range found {
			if ref.Name == name {
				matches = append(matches, ref.Location())
				targets = append(targets, ref)
			}
		}
		switch len(matches) {
		case 0:
			failed = append(failed, common.ScalerStatusFailed{Kind: migKind, Name: name, Reason: notFoundReason})
			c.logger().Warn().Str("mig", name).Msg("configured MIG name not found")
		case 1:
		default:
			targets = targets[:len(targets)-len(matches)]
			failed = append(failed, common.ScalerStatusFailed{
				Kind:   migKind,
				Name:   name,
				Reason: fmt.Sprintf("ambiguous MIG name: found in %s; none scaled", strings.Join(matches, ", ")),
			})
			c.logger().Warn().Str("mig", name).Strs("locations", matches).Msg("ambiguous MIG name")
		}
	}
	return targets, failed
}

// listMIGs lists all MIGs of the zone or region of loc and filters by Config.Names when set.
func (c *InstanceGroupManagers) listMIGs(ctx context.Context, loc gcpUtils.MIGRef) ([]*computepb.InstanceGroupManager, error) {
	var it *compute.InstanceGroupManagerIterator
	scope := "zone"
	if loc.IsRegional() {
		scope = "region"
		it = c.Config.Client.RegionInstanceGroupManagers.List(ctx, &computepb.ListRegionInstanceGroupManagersRequest{
			Project: c.Config.ProjectID,
			Region:  loc.Region,
		})
	} else {
		it = c.Config.Client.InstanceGroupManagers.List(ctx, &computepb.ListInstanceGroupManagersRequest{
			Project: c.Config.ProjectID,
			Zone:    loc.Zone,
		})
	}

	var migs []*computepb.InstanceGroupManager
	for {
		mig, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf(
				"failed to list instance group managers in %s %q of project %q (check %s permission): %w",
				scope, loc.Location(), c.Config.ProjectID, migListPermission, err,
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
// With label discovery, claims are the labeled instances whose created-by names the MIG: the MIG is only
// mutated if at least one of them is among its managed instances, and the others are reported as skipped.
func (c *InstanceGroupManagers) processMIG(
	ctx context.Context,
	ref gcpUtils.MIGRef,
	claims []*computepb.Instance,
	desiredState string,
) ([]common.ScalerStatusSuccess, []common.ScalerStatusFailed, error) {
	statusName := ref.Location() + "/" + ref.Name
	fail := func(err error, msg string) []common.ScalerStatusFailed {
		c.logger().Error().Err(err).Str("mig", statusName).Msg(msg)
		return []common.ScalerStatusFailed{{Kind: migKind, Name: statusName, Reason: err.Error()}}
	}

	instances, err := c.listManagedInstances(ctx, ref)
	if err != nil {
		if isCancellation(err) {
			return nil, nil, err
		}
		return nil, fail(err, "failed to list MIG managed instances"), nil
	}

	unverified, verified := c.verifyClaims(statusName, claims, instances)
	if !verified {
		return nil, unverified, nil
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
		return []common.ScalerStatusSuccess{status}, unverified, nil
	}

	if err := c.checkRedistribution(ctx, ref); err != nil {
		if isCancellation(err) {
			return nil, nil, err
		}
		return nil, append(unverified, fail(err, "regional MIG does not allow stopping or starting specific instances")...), nil
	}

	if c.Config.DryRun || gcpUtils.DryRunFromContext(ctx) {
		status.Comment = "Dry run mode"
		c.logger().Info().
			Str("mig", statusName).
			Int("toChange", len(toChange)).
			Msg("dry-run: would change MIG instance state")
		return []common.ScalerStatusSuccess{status}, unverified, nil
	}

	status.Comment, err = c.applyMIGState(ctx, ref, desiredState, toChange)
	if err != nil {
		if isCancellation(err) {
			return nil, nil, err
		}
		return nil, append(unverified, fail(err, "failed to apply MIG state")...), nil
	}

	return []common.ScalerStatusSuccess{status}, unverified, nil
}

// verifyClaims checks, with label discovery, that the labeled instances whose created-by names the MIG are among
// its managed instances. It returns a skipped entry per claimant that is not, and whether the MIG may be mutated
// (always true with name selection).
func (c *InstanceGroupManagers) verifyClaims(
	statusName string,
	claims []*computepb.Instance,
	managed []*computepb.ManagedInstance,
) ([]common.ScalerStatusFailed, bool) {
	if c.Config.LabelSelector == nil {
		return nil, true
	}
	var (
		unverified []common.ScalerStatusFailed
		verified   bool
	)
	for _, inst := range claims {
		if gcpUtils.IsManagedBy(inst, managed) {
			verified = true
			continue
		}
		c.logger().Warn().Str("instance", inst.GetName()).Str("mig", statusName).
			Msg("created-by names a MIG that does not manage the instance")
		unverified = append(unverified, common.ScalerStatusFailed{
			Kind:   migKind,
			Name:   inst.GetName(),
			Reason: fmt.Sprintf("created-by names MIG %s, which does not manage this instance; skipped", statusName),
		})
	}
	return unverified, verified
}

// checkRedistribution fails for a regional MIG that GCP will not let stop or start specific instances:
// an EVEN target shape (the default) with proactive instance redistribution (the regional default).
func (c *InstanceGroupManagers) checkRedistribution(ctx context.Context, ref gcpUtils.MIGRef) error {
	if !ref.IsRegional() {
		return nil
	}
	mig, err := c.Config.Client.RegionInstanceGroupManagers.Get(ctx, &computepb.GetRegionInstanceGroupManagerRequest{
		InstanceGroupManager: ref.Name,
		Project:              c.Config.ProjectID,
		Region:               ref.Region,
	})
	if err != nil {
		return fmt.Errorf("failed to read MIG %q in %q (check %s permission): %w", ref.Name, ref.Location(), migGetPermission, err)
	}
	shape := mig.GetDistributionPolicy().GetTargetShape()
	redistribution := mig.GetUpdatePolicy().GetInstanceRedistributionType()
	if (shape == "" || shape == targetShapeEven) && redistribution != redistributionNone {
		return fmt.Errorf(
			"regional MIG needs instanceRedistributionType %s to stop or start specific instances (target shape %s, redistribution %s)",
			redistributionNone, cmp.Or(shape, targetShapeEven), cmp.Or(redistribution, "PROACTIVE"),
		)
	}
	return nil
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
	var it *compute.ManagedInstanceIterator
	if ref.IsRegional() {
		it = c.Config.Client.RegionInstanceGroupManagers.ListManagedInstances(
			ctx,
			&computepb.ListManagedInstancesRegionInstanceGroupManagersRequest{
				InstanceGroupManager: ref.Name,
				Project:              c.Config.ProjectID,
				Region:               ref.Region,
			},
		)
	} else {
		it = c.Config.Client.InstanceGroupManagers.ListManagedInstances(
			ctx,
			&computepb.ListManagedInstancesInstanceGroupManagersRequest{
				InstanceGroupManager: ref.Name,
				Project:              c.Config.ProjectID,
				Zone:                 ref.Zone,
			},
		)
	}

	var instances []*computepb.ManagedInstance
	for {
		inst, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf(
				"failed to list managed instances for MIG %q in %q (check %s permission): %w",
				ref.Name, ref.Location(), migGetPermission, err,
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
		op, err = c.mutate(ctx, ref, true, instances)
	case gcpUtils.InstanceMIGStopped:
		action = "stop"
		op, err = c.mutate(ctx, ref, false, instances)
	default:
		return "", fmt.Errorf("unknown desired state: %s", desiredState)
	}
	return c.finalizeIGMMutation(ctx, op, ref, action, len(instances), err)
}

// mutate calls startInstances (start=true) or stopInstances on the zonal or regional MIG of ref.
func (c *InstanceGroupManagers) mutate(
	ctx context.Context, ref gcpUtils.MIGRef, start bool, instances []string,
) (*compute.Operation, error) {
	cs, project := c.Config.Client, c.Config.ProjectID
	switch {
	case ref.IsRegional() && start:
		return cs.RegionInstanceGroupManagers.StartInstances(ctx, &computepb.StartInstancesRegionInstanceGroupManagerRequest{
			InstanceGroupManager: ref.Name, Project: project, Region: ref.Region,
			RegionInstanceGroupManagersStartInstancesRequestResource: &computepb.RegionInstanceGroupManagersStartInstancesRequest{
				Instances: instances,
			},
		})
	case ref.IsRegional():
		return cs.RegionInstanceGroupManagers.StopInstances(ctx, &computepb.StopInstancesRegionInstanceGroupManagerRequest{
			InstanceGroupManager: ref.Name, Project: project, Region: ref.Region,
			RegionInstanceGroupManagersStopInstancesRequestResource: &computepb.RegionInstanceGroupManagersStopInstancesRequest{
				Instances: instances,
			},
		})
	case start:
		return cs.InstanceGroupManagers.StartInstances(ctx, &computepb.StartInstancesInstanceGroupManagerRequest{
			InstanceGroupManager: ref.Name, Project: project, Zone: ref.Zone,
			InstanceGroupManagersStartInstancesRequestResource: &computepb.InstanceGroupManagersStartInstancesRequest{
				Instances: instances,
			},
		})
	default:
		return cs.InstanceGroupManagers.StopInstances(ctx, &computepb.StopInstancesInstanceGroupManagerRequest{
			InstanceGroupManager: ref.Name, Project: project, Zone: ref.Zone,
			InstanceGroupManagersStopInstancesRequestResource: &computepb.InstanceGroupManagersStopInstancesRequest{
				Instances: instances,
			},
		})
	}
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
		return "", fmt.Errorf("failed to %s %d instance(s) in MIG %q in %q (check %s permission): %w",
			action, count, ref.Name, ref.Location(), migUpdatePermission, err)
	}
	if op == nil || op.Name() == "" {
		return "", fmt.Errorf("failed to %s instances in MIG %q in %q: no operation returned",
			action, ref.Name, ref.Location())
	}
	if !c.Config.WaitForOperation {
		c.logger().Info().
			Str("mig", ref.Location()+"/"+ref.Name).
			Str("action", action).
			Str("operation", op.Name()).
			Msg("MIG mutation accepted; not waiting for operation completion (waitForOperation=false)")
		return fmt.Sprintf("%s requested for %d instance(s); operation %s not awaited", action, count, op.Name()), nil
	}
	if err := c.waitForOperation(ctx, ref, op.Name()); err != nil {
		return "", fmt.Errorf("%s requested for %d instance(s) in MIG %q (operation %q) but did not complete successfully: %w",
			action, count, ref.Name, op.Name(), err)
	}
	return fmt.Sprintf("%s completed for %d instance(s)", action, count), nil
}

func (c *InstanceGroupManagers) waitForOperation(ctx context.Context, ref gcpUtils.MIGRef, operation string) error {
	if ref.IsRegional() {
		return gcpUtils.WaitForRegionOperation(ctx, c.Config.Client, c.Config.ProjectID, operation, ref.Region)
	}
	return gcpUtils.WaitForZoneOperation(ctx, c.Config.Client, c.Config.ProjectID, operation, ref.Zone)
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

// isCancellation reports whether err comes from a canceled or expired context, which aborts the reconcile.
func isCancellation(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
