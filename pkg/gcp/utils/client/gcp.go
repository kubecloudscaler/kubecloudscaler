// Package client provides GCP client functionality for the kubecloudscaler project.
package client

import (
	"context"
	"errors"
	"fmt"
	"os"

	compute "cloud.google.com/go/compute/apiv1"
	"google.golang.org/api/option"
	corev1 "k8s.io/api/core/v1"

	gcpUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
)

// GetClient creates a GCP Compute Engine client
// It supports authentication via service account key from Kubernetes secret or default credentials
func GetClient(ctx context.Context, secret *corev1.Secret) (*gcpUtils.ClientSet, error) {
	cs := &gcpUtils.ClientSet{}
	// cleanup closes any clients already opened if a later one fails, joining close errors.
	cleanup := func(createErr error) error {
		return errors.Join(createErr, cs.Close())
	}

	var err error
	if secret != nil {
		// Use service account key from Kubernetes secret
		serviceAccountKey, exists := secret.Data["service-account-key.json"]
		if !exists {
			return nil, fmt.Errorf("service-account-key.json not found in secret")
		}

		//nolint:staticcheck // SA1019: deprecated; JSON-from-Secret auth until migration
		cs.Instances, err = compute.NewInstancesRESTClient(ctx, option.WithCredentialsJSON(serviceAccountKey))
		if err != nil {
			return nil, fmt.Errorf("failed to create Instances client: %w", err)
		}

		//nolint:staticcheck // SA1019: deprecated; JSON-from-Secret auth until migration
		cs.Regions, err = compute.NewRegionsRESTClient(ctx, option.WithCredentialsJSON(serviceAccountKey))
		if err != nil {
			return nil, cleanup(fmt.Errorf("failed to create Regions client: %w", err))
		}

		//nolint:staticcheck // SA1019: deprecated; JSON-from-Secret auth until migration
		cs.ZoneOperations, err = compute.NewZoneOperationsRESTClient(ctx, option.WithCredentialsJSON(serviceAccountKey))
		if err != nil {
			return nil, cleanup(fmt.Errorf("failed to create ZoneOperations client: %w", err))
		}

		//nolint:staticcheck // SA1019: deprecated; JSON-from-Secret auth until migration
		cs.InstanceGroupManagers, err = compute.NewInstanceGroupManagersRESTClient(ctx, option.WithCredentialsJSON(serviceAccountKey))
		if err != nil {
			return nil, cleanup(fmt.Errorf("failed to create InstanceGroupManagers client: %w", err))
		}
	} else {
		// Use default credentials (Application Default Credentials)
		cs.Instances, err = compute.NewInstancesRESTClient(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to create Instances client with default credentials: %w", err)
		}

		cs.Regions, err = compute.NewRegionsRESTClient(ctx)
		if err != nil {
			return nil, cleanup(fmt.Errorf("failed to create Regions client with default credentials: %w", err))
		}

		cs.ZoneOperations, err = compute.NewZoneOperationsRESTClient(ctx)
		if err != nil {
			return nil, cleanup(fmt.Errorf("failed to create ZoneOperations client with default credentials: %w", err))
		}

		cs.InstanceGroupManagers, err = compute.NewInstanceGroupManagersRESTClient(ctx)
		if err != nil {
			return nil, cleanup(fmt.Errorf("failed to create InstanceGroupManagers client with default credentials: %w", err))
		}
	}

	return cs, nil
}

// GetProjectFromEnv returns the project ID from environment variable
func GetProjectFromEnv() string {
	return os.Getenv("GOOGLE_CLOUD_PROJECT")
}

// GetRegionFromEnv returns the region from environment variable
func GetRegionFromEnv() string {
	return os.Getenv("GOOGLE_CLOUD_REGION")
}
