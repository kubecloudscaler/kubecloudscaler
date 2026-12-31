// Package utils provides type definitions for GCP resource management.
package utils

import (
	"errors"

	compute "cloud.google.com/go/compute/apiv1"
	computepb "cloud.google.com/go/compute/apiv1/computepb"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// GcpResource represents a GCP resource configuration.
type GcpResource struct {
	ProjectID string
	Region    string
	Zone      string
	Period    *periodPkg.Period `json:"period,omitempty"`
}

// ClientSet groups all GCP compute clients used by the scaler.
// Callers must call Close() when the ClientSet is no longer needed.
type ClientSet struct {
	Instances             *compute.InstancesClient
	ZoneOperations        *compute.ZoneOperationsClient
	Regions               *compute.RegionsClient
	InstanceGroupManagers *compute.InstanceGroupManagersClient
	// RegionInstanceGroupManagers and RegionOperations serve regional MIGs.
	RegionInstanceGroupManagers *compute.RegionInstanceGroupManagersClient
	RegionOperations            *compute.RegionOperationsClient
}

// Close releases all underlying GCP client connections.
func (cs *ClientSet) Close() error {
	return errors.Join(
		closeClient(cs.Instances),
		closeClient(cs.ZoneOperations),
		closeClient(cs.Regions),
		closeClient(cs.InstanceGroupManagers),
		closeClient(cs.RegionInstanceGroupManagers),
		closeClient(cs.RegionOperations),
	)
}

// closeClient closes c, treating a nil client as already closed.
func closeClient[T any, P interface {
	*T
	Close() error
}](c P) error {
	if c == nil {
		return nil
	}
	return c.Close()
}

// MIGRef identifies a Managed Instance Group by name and location.
// Exactly one of Zone (zonal MIG) or Region (regional MIG) is set.
type MIGRef struct {
	Name   string
	Zone   string
	Region string
}

// IsRegional reports whether the MIG is regional.
func (r MIGRef) IsRegional() bool {
	return r.Region != ""
}

// Location returns the zone of a zonal MIG or the region of a regional MIG.
func (r MIGRef) Location() string {
	if r.IsRegional() {
		return r.Region
	}
	return r.Zone
}

// MIGDiscoveryResult is the outcome of discovering MIGs from labeled instances.
type MIGDiscoveryResult struct {
	Refs []MIGRef
	// Claims holds, per discovered MIG, the labeled instances whose created-by names it.
	Claims           map[MIGRef][]*computepb.Instance
	MatchedInstances int
	// SkippedRegional counts instances of regional MIGs left out of Refs because discovery ran without a region.
	SkippedRegional   int
	SkippedStandalone int
	// Rejected holds the labeled instances whose created-by names a MIG outside the configured region or its zones.
	Rejected []string
}

// Config defines the configuration for GCP resource management.
type Config struct {
	ProjectID         string                `json:"projectId,omitempty"`
	Region            string                `json:"region,omitempty"`
	Client            *ClientSet            `json:"client"`
	Names             []string              `json:"names,omitempty"`
	LabelSelector     *metaV1.LabelSelector `json:"labelSelector,omitempty"`
	Period            *periodPkg.Period     `json:"period,omitempty"`
	WaitForOperation  bool                  `json:"waitForOperation,omitempty"`
	DryRun            bool                  `json:"dryRun,omitempty"`
	DefaultPeriodType string                `json:"defaultPeriodType,omitempty"`
}
