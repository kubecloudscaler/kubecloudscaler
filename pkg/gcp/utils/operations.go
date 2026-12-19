package utils

import (
	"context"
	"fmt"
	"time"

	computepb "cloud.google.com/go/compute/apiv1/computepb"
)

// operationCheckInterval is the polling interval for GCP zone operations.
const operationCheckInterval = 10 * time.Second

// WaitForZoneOperation polls ZoneOperations until the operation completes,
// the polling timeout elapses, or the context is cancelled.
// The first status check occurs after operationCheckInterval (not immediately).
func WaitForZoneOperation(ctx context.Context, clients *ClientSet, projectID, operationName, zone string) error {
	return waitForZoneOperation(ctx, clients, projectID, operationName, zone, operationCheckInterval)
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
	if operationName == "" {
		return fmt.Errorf("operation name cannot be empty")
	}

	desc := fmt.Sprintf("zone operation %q in project %q zone %q", operationName, projectID, zone)

	timer := time.NewTimer(operationTimeout)
	defer timer.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-timer.C:
			return fmt.Errorf("%s timed out after %s; it may still complete", desc, operationTimeout)
		case <-ticker.C:
			op, err := clients.ZoneOperations.Get(ctx, &computepb.GetZoneOperationRequest{
				Operation: operationName,
				Project:   projectID,
				Zone:      zone,
			})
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
