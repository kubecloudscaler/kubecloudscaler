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
	// Without a secret, no options are passed and Application Default Credentials are used.
	var opts []option.ClientOption
	authDesc := "default credentials"
	if secret != nil {
		// Use service account key from Kubernetes secret
		serviceAccountKey, exists := secret.Data["service-account-key.json"]
		if !exists {
			return nil, fmt.Errorf("service-account-key.json not found in secret")
		}
		//nolint:staticcheck // SA1019: deprecated; JSON-from-Secret auth until migration
		opts = append(opts, option.WithCredentialsJSON(serviceAccountKey))
		authDesc = "secret credentials"
	}

	cs, err := NewClientSet(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("with %s: %w", authDesc, err)
	}
	return cs, nil
}

// NewClientSet creates every Compute REST client in a ClientSet with the given options.
// If a client fails to be created, the clients already opened are closed.
func NewClientSet(ctx context.Context, opts ...option.ClientOption) (*gcpUtils.ClientSet, error) {
	cs := &gcpUtils.ClientSet{}
	// cleanup closes any clients already opened if a later one fails, joining close errors.
	cleanup := func(createErr error) error {
		return errors.Join(createErr, cs.Close())
	}

	var err error
	cs.Instances, err = compute.NewInstancesRESTClient(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create Instances client: %w", err)
	}

	cs.Regions, err = compute.NewRegionsRESTClient(ctx, opts...)
	if err != nil {
		return nil, cleanup(fmt.Errorf("failed to create Regions client: %w", err))
	}

	cs.ZoneOperations, err = compute.NewZoneOperationsRESTClient(ctx, opts...)
	if err != nil {
		return nil, cleanup(fmt.Errorf("failed to create ZoneOperations client: %w", err))
	}

	cs.InstanceGroupManagers, err = compute.NewInstanceGroupManagersRESTClient(ctx, opts...)
	if err != nil {
		return nil, cleanup(fmt.Errorf("failed to create InstanceGroupManagers client: %w", err))
	}

	cs.RegionInstanceGroupManagers, err = compute.NewRegionInstanceGroupManagersRESTClient(ctx, opts...)
	if err != nil {
		return nil, cleanup(fmt.Errorf("failed to create RegionInstanceGroupManagers client: %w", err))
	}

	cs.RegionOperations, err = compute.NewRegionOperationsRESTClient(ctx, opts...)
	if err != nil {
		return nil, cleanup(fmt.Errorf("failed to create RegionOperations client: %w", err))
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
