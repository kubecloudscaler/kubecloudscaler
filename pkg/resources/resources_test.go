package resources

import (
	"context"
	"errors"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	autoscaleV2 "k8s.io/api/autoscaling/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	gcpUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
	k8sUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

func TestNewResource_UnknownResource(t *testing.T) {
	t.Parallel()

	logger := zerolog.Nop()
	ctx := context.Background()

	tests := []struct {
		name         string
		resourceName string
	}{
		{name: "empty string", resourceName: ""},
		{name: "nonexistent resource", resourceName: "nonexistent"},
		{name: "typo in resource name", resourceName: "deployment"},
		{name: "uppercase variant", resourceName: "Deployments"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			resource, err := NewResource(ctx, tt.resourceName, Config{}, &logger)
			require.Error(t, err)
			assert.Nil(t, resource)
			assert.True(t, errors.Is(err, ErrResourceNotFound), "expected ErrResourceNotFound, got: %v", err)
			assert.Contains(t, err.Error(), tt.resourceName)
		})
	}
}

func TestNewResource_K8sResourcesWithNilK8sConfig(t *testing.T) {
	t.Parallel()

	logger := zerolog.Nop()
	ctx := context.Background()

	k8sResources := []string{
		"deployments",
		"statefulsets",
		"cronjobs",
		"github-ars",
		"scaledobjects",
		"cnpg-clusters",
		"altinity-clickhouse-installations",
		"altinity-clickhouse-keeper-installations",
		"hpa",
	}

	for _, resourceName := range k8sResources {
		t.Run(resourceName, func(t *testing.T) {
			t.Parallel()

			config := Config{K8s: nil}
			resource, err := NewResource(ctx, resourceName, config, &logger)
			require.Error(t, err)
			assert.Nil(t, resource)
			assert.Contains(t, err.Error(), "K8s config is required")
		})
	}
}

func TestNewResource_GCPResourcesWithNilGCPConfig(t *testing.T) {
	t.Parallel()

	logger := zerolog.Nop()
	ctx := context.Background()

	gcpResources := []string{
		"vm-instances",
		"instance-group-managers",
	}

	for _, resourceName := range gcpResources {
		t.Run(resourceName, func(t *testing.T) {
			t.Parallel()

			config := Config{GCP: nil}
			resource, err := NewResource(ctx, resourceName, config, &logger)
			require.Error(t, err)
			assert.Nil(t, resource)
			assert.Contains(t, err.Error(), "GCP config is required")
		})
	}
}

func TestNewResource_InstanceGroupManagersWithoutClient(t *testing.T) {
	t.Parallel()

	logger := zerolog.Nop()
	config := Config{GCP: &gcpUtils.Config{ProjectID: "p", Names: []string{"mig"}, Client: &gcpUtils.ClientSet{}}}
	resource, err := NewResource(context.Background(), "instance-group-managers", config, &logger)
	require.Error(t, err)
	assert.Nil(t, resource)
	assert.Contains(t, err.Error(), "error creating instance-group-managers resource")
	assert.Contains(t, err.Error(), "InstanceGroupManagers client cannot be nil")
}

func TestGetAvailableResources(t *testing.T) {
	t.Parallel()

	resources := GetAvailableResources()

	expected := []string{
		"deployments",
		"statefulsets",
		"cronjobs",
		"github-ars",
		"scaledobjects",
		"cnpg-clusters",
		"altinity-clickhouse-installations",
		"altinity-clickhouse-keeper-installations",
		"hpa",
	}

	assert.ElementsMatch(t, expected, resources)
}

func TestGetAvailableResources_ReturnsDefensiveCopy(t *testing.T) {
	t.Parallel()

	first := GetAvailableResources()
	// Mutate the returned slice
	first[0] = "mutated"

	second := GetAvailableResources()
	assert.Equal(t, "deployments", second[0], "mutation of returned slice should not affect the original")
}

func validK8sConfig() Config {
	return Config{K8s: &k8sUtils.Config{
		Client:     k8sfake.NewSimpleClientset(),
		Namespaces: []string{"default"},
		Period:     &periodPkg.Period{Type: common.PeriodTypeDown},
	}}
}

func TestNewResourceHPAWithValidConfig(t *testing.T) {
	hpa := &autoscaleV2.HorizontalPodAutoscaler{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default"},
		Spec: autoscaleV2.HorizontalPodAutoscalerSpec{
			MinReplicas: ptr.To(int32(3)),
			MaxReplicas: 10,
		},
	}
	client := k8sfake.NewSimpleClientset(hpa)
	config := validK8sConfig()
	config.K8s.Client = client
	config.K8s.Period.MinReplicas = 1
	config.K8s.Period.MaxReplicas = 3
	resource, err := NewResource(context.Background(), "hpa", config, new(zerolog.Logger))
	require.NoError(t, err)
	require.NotNil(t, resource)
	success, failed, err := resource.SetState(context.Background())
	require.NoError(t, err)
	assert.Len(t, success, 1)
	assert.Empty(t, failed)

	updated, err := client.AutoscalingV2().HorizontalPodAutoscalers("default").Get(context.Background(), "web", metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, int32(1), *updated.Spec.MinReplicas)
	assert.Equal(t, int32(3), updated.Spec.MaxReplicas)
	var updates int
	for _, action := range client.Actions() {
		if action.GetVerb() == "update" {
			updates++
		}
	}
	assert.Equal(t, 1, updates)
}

func TestNewResourceHorizontalPodAutoscalersAlias(t *testing.T) {
	resource, err := NewResource(context.Background(), "horizontalpodautoscalers", validK8sConfig(), new(zerolog.Logger))
	require.NoError(t, err)
	require.NotNil(t, resource)
}

func TestResourceRegistryCanonicalNames(t *testing.T) {
	for _, name := range GetAvailableResources() {
		_, err := NewResource(context.Background(), name, Config{}, new(zerolog.Logger))
		assert.NotErrorIs(t, err, ErrResourceNotFound, name)
	}
}

func TestResourceKinds_AC18_ClickHouseConstants(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "altinity-clickhouse-installations", string(common.ResourceAltinityClickHouseInstallations))
	assert.Equal(t, "altinity-clickhouse-keeper-installations", string(common.ResourceAltinityClickHouseKeeperInstallations))
}

func TestNewResource_AC18_ClickHouseTypesTargetTheirGVR(t *testing.T) {
	t.Parallel()

	chiGVR := schema.GroupVersionResource{Group: "clickhouse.altinity.com", Version: "v1", Resource: "clickhouseinstallations"}
	chkGVR := schema.GroupVersionResource{
		Group:    "clickhouse-keeper.altinity.com",
		Version:  "v1",
		Resource: "clickhousekeeperinstallations",
	}

	tests := []struct {
		resourceName string
		gvr          schema.GroupVersionResource
	}{
		{resourceName: "altinity-clickhouse-installations", gvr: chiGVR},
		{resourceName: "altinity-clickhouse-keeper-installations", gvr: chkGVR},
	}

	for _, tt := range tests {
		t.Run(tt.resourceName, func(t *testing.T) {
			t.Parallel()

			logger := zerolog.Nop()
			dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
				runtime.NewScheme(),
				map[schema.GroupVersionResource]string{
					chiGVR: "ClickHouseInstallationList",
					chkGVR: "ClickHouseKeeperInstallationList",
				},
			)
			config := Config{K8s: &k8sUtils.Config{
				Client:        k8sfake.NewSimpleClientset(),
				DynamicClient: dyn,
				Namespaces:    []string{"test-ns"},
			}}

			resource, err := NewResource(context.Background(), tt.resourceName, config, &logger)
			require.NoError(t, err)
			require.NotNil(t, resource)

			success, failed, err := resource.SetState(context.Background())
			require.NoError(t, err)
			assert.Empty(t, success)
			assert.Empty(t, failed)

			actions := dyn.Actions()
			require.NotEmpty(t, actions)
			for _, a := range actions {
				assert.Equal(t, "list", a.GetVerb())
				assert.Equal(t, tt.gvr, a.GetResource())
				assert.Equal(t, "test-ns", a.GetNamespace())
			}
		})
	}
}
