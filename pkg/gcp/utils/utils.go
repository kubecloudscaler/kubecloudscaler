// Package utils provides utility functions for GCP resource management in the kubecloudscaler project.
package utils

import (
	"context"
	"fmt"
	"slices"
	"strings"

	computepb "cloud.google.com/go/compute/apiv1/computepb"
	"google.golang.org/api/iterator"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// GetZonesFromRegion returns a list of zones for a given region using Regions API
func GetZonesFromRegion(ctx context.Context, clients *ClientSet, projectID, region string) ([]string, error) {
	if projectID == "" {
		return nil, fmt.Errorf("projectID must not be empty")
	}
	if region == "" {
		return nil, fmt.Errorf("region must not be empty, set config.region in the Gcp CR spec (e.g. \"europe-west1\")")
	}
	if clients == nil || clients.Regions == nil {
		return nil, fmt.Errorf("regions client is nil")
	}

	req := &computepb.GetRegionRequest{
		Project: projectID,
		Region:  region,
	}

	reg, err := clients.Regions.Get(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to get region %q in project %q (check that the region exists "+
			"and the service account has compute.regions.get permission): %w", region, projectID, err)
	}

	var zones []string
	for _, z := range reg.Zones {
		// z is a full URL; extract the last segment as the zone name
		parts := strings.Split(z, "/")
		if len(parts) > 0 {
			zones = append(zones, parts[len(parts)-1])
		}
	}

	return zones, nil
}

// GetInstancesInZones returns all instances in the specified zones using apiv1
// If labelSelector is provided, it will be converted to a GCP filter and applied at the API level
func GetInstancesInZones(
	ctx context.Context,
	clients *ClientSet,
	projectID string,
	zones []string,
	labelSelector *metaV1.LabelSelector,
) ([]*computepb.Instance, error) {
	if clients == nil || clients.Instances == nil {
		return nil, fmt.Errorf("instances client is nil")
	}

	// Build filter from label selector
	filter := buildGCPFilterFromLabelSelector(labelSelector)

	var allInstances []*computepb.Instance
	for _, zone := range zones {
		req := &computepb.ListInstancesRequest{
			Project: projectID,
			Zone:    zone,
		}

		// Add filter if we have one
		if filter != "" {
			req.Filter = &filter
		}

		it := clients.Instances.List(ctx, req)
		for {
			inst, err := it.Next()
			if err == iterator.Done {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("failed to list instances in zone %q of project %q "+
					"(check that the service account has compute.instances.list permission): %w", zone, projectID, err)
			}
			allInstances = append(allInstances, inst)
		}
	}

	// The API applies the filter, but also enforce it locally so callers get the
	// same intersection semantics with any Compute-compatible client.
	if filter != "" {
		allInstances = FilterInstancesByLabels(allInstances, labelSelector)
	}
	return allInstances, nil
}

// buildGCPFilterFromLabelSelector converts a Kubernetes label selector to a GCP filter string
// GCP filter format: labels.key=value AND labels.key2=value2
func buildGCPFilterFromLabelSelector(labelSelector *metaV1.LabelSelector) string {
	if labelSelector == nil || len(labelSelector.MatchLabels) == 0 {
		return ""
	}

	filters := make([]string, 0, len(labelSelector.MatchLabels))
	for key, value := range labelSelector.MatchLabels {
		// GCP filter format for labels: labels.key=value
		filters = append(filters, fmt.Sprintf("labels.%s=%s", key, value))
	}

	// Join multiple filters with AND
	return strings.Join(filters, " AND ")
}

// FilterInstancesByLabels filters instances based on label selector (matchLabels only).
// Prefer GetInstancesInZones which applies the filter at the API level; this helper is for tests and post-filtering.
func FilterInstancesByLabels(instances []*computepb.Instance, labelSelector *metaV1.LabelSelector) []*computepb.Instance {
	if labelSelector == nil {
		return instances
	}

	var filtered []*computepb.Instance
	for _, instance := range instances {
		if matchesLabelSelector(instance, labelSelector) {
			filtered = append(filtered, instance)
		}
	}

	return filtered
}

// matchesLabelSelector checks if an instance matches the label selector
func matchesLabelSelector(instance *computepb.Instance, selector *metaV1.LabelSelector) bool {
	if instance.Labels == nil {
		return false
	}

	// Check matchLabels
	for key, value := range selector.MatchLabels {
		if instance.Labels[key] != value {
			return false
		}
	}

	// TODO: Implement matchExpressions for more complex label matching
	// For now, we only support matchLabels

	return true
}

// GetInstanceStatus returns the current status of an instance
func GetInstanceStatus(instance *computepb.Instance) string {
	if instance.Status == nil {
		return ""
	}
	return *instance.Status
}

// IsInstanceRunning checks if an instance is currently running
func IsInstanceRunning(instance *computepb.Instance) bool {
	return GetInstanceStatus(instance) == InstanceRunning
}

// IsInstanceStopped checks if an instance is currently stopped
func IsInstanceStopped(instance *computepb.Instance) bool {
	return GetInstanceStatus(instance) == InstanceStopped
}

// IsInstanceTransitioning checks if an instance is in a transitional state
func IsInstanceTransitioning(instance *computepb.Instance) bool {
	status := GetInstanceStatus(instance)
	switch status {
	case InstanceProvisioning, InstanceStaging, InstanceStopping, InstanceStarting,
		InstanceSuspending, InstanceRepairing, InstanceDeprovisioning, InstancePending, InstancePendingStop:
		return true
	default:
		return false
	}
}

// IsInstanceMIGManaged returns true if the instance is managed by any MIG (zonal or regional).
// MIG-managed instances must be scaled via the instance-group-managers resource type —
// calling instances.stop directly causes the MIG autohealer to immediately recreate them.
func IsInstanceMIGManaged(instance *computepb.Instance) bool {
	value, ok := createdByValue(instance)
	if !ok {
		return false
	}
	return isMIGResourceURL(value)
}

// GetMIGNamesFromInstanceLabels discovers the zonal and regional MIGs that own instances matching the label selector.
// It lists instances by label, reads their created-by metadata, and returns deduplicated MIGRef values.
// created-by is instance metadata, editable by anyone allowed to set metadata, so it is only a hint:
// a ref outside projectID, region or zones is rejected, and Claims keeps the claiming instances so the
// caller can check they are really managed by the MIG before mutating it.
// Standalone instances are counted in the result but not included in Refs.
// Only matchLabels are honored (matchExpressions are ignored by the underlying filter builder).
func GetMIGNamesFromInstanceLabels(
	ctx context.Context,
	clients *ClientSet,
	projectID, region string,
	zones []string,
	labelSelector *metaV1.LabelSelector,
) (MIGDiscoveryResult, error) {
	instances, err := GetInstancesInZones(ctx, clients, projectID, zones, labelSelector)
	if err != nil {
		return MIGDiscoveryResult{}, fmt.Errorf("failed to list instances for MIG discovery: %w", err)
	}

	result := MIGDiscoveryResult{MatchedInstances: len(instances), Claims: map[MIGRef][]*computepb.Instance{}}
	for _, inst := range instances {
		value, hasCreatedBy := createdByValue(inst)
		ref, isMIG := parseMIGRefFromURL(value)
		switch {
		case !hasCreatedBy || !isMIG:
			result.SkippedStandalone++
		case !migRefInScope(ref, projectFromURL(value), projectID, region, zones):
			result.Rejected = append(result.Rejected, inst.GetName())
		default:
			if _, exists := result.Claims[ref]; !exists {
				result.Refs = append(result.Refs, ref)
			}
			result.Claims[ref] = append(result.Claims[ref], inst)
		}
	}
	return result, nil
}

// migRefInScope reports whether a MIG named by created-by belongs to the configured project and region.
// A numeric project (project number) is accepted since created-by may use it instead of the project ID.
func migRefInScope(ref MIGRef, project, projectID, region string, zones []string) bool {
	if project != projectID && !isProjectNumber(project) {
		return false
	}
	if ref.IsRegional() {
		return ref.Region == region
	}
	return slices.Contains(zones, ref.Zone)
}

func isProjectNumber(project string) bool {
	if project == "" {
		return false
	}
	for _, r := range project {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// projectFromURL returns the {project} segment of a projects/{project}/... resource path, or "".
func projectFromURL(url string) string {
	parts := strings.Split(url, "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "projects" {
			return parts[i+1]
		}
	}
	return ""
}

// IsManagedBy reports whether inst appears in the managed instances of a MIG, by ID or self link.
func IsManagedBy(inst *computepb.Instance, managed []*computepb.ManagedInstance) bool {
	return slices.ContainsFunc(managed, func(m *computepb.ManagedInstance) bool {
		if inst.GetId() != 0 && m.GetId() == inst.GetId() {
			return true
		}
		return inst.GetSelfLink() != "" && m.GetInstance() == inst.GetSelfLink()
	})
}

// createdByValue reads the created-by metadata key that MIGs inject into their instances.
func createdByValue(inst *computepb.Instance) (string, bool) {
	if inst == nil || inst.Metadata == nil {
		return "", false
	}
	for _, item := range inst.Metadata.Items {
		if item.GetKey() == "created-by" {
			return item.GetValue(), true
		}
	}
	return "", false
}

// isMIGResourceURL reports whether a created-by URL refers to any Instance Group Manager
// (zonal or regional).
func isMIGResourceURL(url string) bool {
	return strings.Contains(url, "/instanceGroupManagers/")
}

// parseMIGRefFromURL extracts the location and MIG name from a GCP resource path of the form:
//
//	projects/{project}/zones/{zone}/instanceGroupManagers/{mig-name}
//	projects/{project}/regions/{region}/instanceGroupManagers/{mig-name}
//
// Returns false for an empty location/name or any unrecognised format.
func parseMIGRefFromURL(url string) (MIGRef, bool) {
	parts := strings.Split(url, "/")
	for i := 0; i+3 < len(parts); i++ {
		if parts[i+2] != "instanceGroupManagers" || (parts[i] != "zones" && parts[i] != "regions") {
			continue
		}
		location, name := parts[i+1], parts[i+3]
		if location == "" || name == "" {
			return MIGRef{}, false
		}
		if parts[i] == "regions" {
			return MIGRef{Region: location, Name: name}, true
		}
		return MIGRef{Zone: location, Name: name}, true
	}
	return MIGRef{}, false
}
