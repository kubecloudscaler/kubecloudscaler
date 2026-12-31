package utils

import (
	"context"
	"fmt"
	"time"

	computepb "cloud.google.com/go/compute/apiv1/computepb"
)

// operationCheckInterval is the polling interval for GCP zone and region operations.
const operationCheckInterval = 10 * time.Second

// WaitForZoneOperation polls ZoneOperations until the operation completes,
// the polling timeout elapses, or the context is cancelled.
// The first status check occurs after operationCheckInterval (not immediately).
func WaitForZoneOperation(ctx context.Context, clients *ClientSet, projectID, operationName, zone string) error {
	return waitForZoneOperation(ctx, clients, projectID, operationName, zone, operationCheckInterval)
}

// WaitForRegionOperation is WaitForZoneOperation for regional operations (regional MIGs).
func WaitForRegionOperation(ctx context.Context, clients *ClientSet, projectID, operationName, region string) error {
	return waitForRegionOperation(ctx, clients, projectID, operationName, region, operationCheckInterval)
}

func waitForZoneOperation(
	ctx context.Context,
	clients *ClientSet,
	projectID, operationName, zone string,
	interval time.Duration,
) error {
	if clients == nil {
		return fmt.Errorf("clients cannot be nil")
	}
	if clients.ZoneOperations == nil {
		return fmt.Errorf("ZoneOperations client cannot be nil")
	}
	desc := fmt.Sprintf("zone operation %q in project %q zone %q", operationName, projectID, zone)
	return pollOperation(ctx, desc, operationName, interval, func(ctx context.Context) (*computepb.Operation, error) {
		return clients.ZoneOperations.Get(ctx, &computepb.GetZoneOperationRequest{
			Operation: operationName,
			Project:   projectID,
			Zone:      zone,
		})
	})
}

func waitForRegionOperation(
	ctx context.Context,
	clients *ClientSet,
	projectID, operationName, region string,
	interval time.Duration,
) error {
	if clients == nil || clients.RegionOperations == nil {
		return fmt.Errorf("RegionOperations client cannot be nil")
	}
	req := &computepb.GetRegionOperationRequest{Operation: operationName, Project: projectID, Region: region}
	get := func(ctx context.Context) (*computepb.Operation, error) { return clients.RegionOperations.Get(ctx, req) }
	desc := fmt.Sprintf("region operation %q in project %q region %q", operationName, projectID, region)
	return pollOperation(ctx, desc, operationName, interval, get)
}

// pollOperation calls get every interval until the operation is DONE, operationTimeout elapses or ctx ends.
func pollOperation(
	ctx context.Context,
	desc, operationName string,
	interval time.Duration,
	get func(context.Context) (*computepb.Operation, error),
) error {
	if operationName == "" {
		return fmt.Errorf("operation name cannot be empty")
	}

	timer := time.NewTimer(operationTimeout)
	defer timer.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-timer.C:
			return fmt.Errorf("%s timed out after %s; it may still complete", desc, operationTimeout)
		case <-ticker.C:
			op, err := get(ctx)
			if err != nil {
				return fmt.Errorf("failed to get status of %s: %w", desc, err)
			}
			if op.GetStatus() == computepb.Operation_DONE {
				if op.Error != nil && len(op.Error.Errors) > 0 {
					return fmt.Errorf("%s failed: %v", desc, op.Error.Errors)
				}
				return nil
			}
		case <-ctx.Done():
			return fmt.Errorf("waiting for %s: %w", desc, ctx.Err())
		}
	}
}
