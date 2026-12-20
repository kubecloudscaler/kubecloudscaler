package vminstances

import (
	"context"
	"testing"

	computepb "cloud.google.com/go/compute/apiv1/computepb"
	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"

	"github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils/testutil"
)

func TestProcessInstancePropagatesMutationCancellation(t *testing.T) {
	fake := testutil.NewFakeCompute()
	defer fake.Close()
	clients, err := fake.ClientSet(context.Background())
	require.NoError(t, err)
	defer clients.Close()
	vm := &VMInstances{Config: &utils.Config{Client: clients, ProjectID: "p", Region: "europe-west1"}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, _, err = vm.processInstance(ctx, &computepb.Instance{
		Name:   ptr.To("cancel-vm"),
		Status: ptr.To(utils.InstanceRunning),
		Zone:   ptr.To("https://www.googleapis.com/compute/v1/projects/p/zones/europe-west1-b"),
	}, utils.InstanceStopped)
	require.ErrorIs(t, err, context.Canceled)
}
