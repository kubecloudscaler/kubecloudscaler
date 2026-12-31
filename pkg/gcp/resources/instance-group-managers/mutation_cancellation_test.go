package instancegroupmanagers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils/testutil"
)

func TestProcessMIGPropagatesMutationCancellation(t *testing.T) {
	fake := testutil.NewFakeCompute()
	defer fake.Close()
	clients, err := fake.ClientSet(context.Background())
	require.NoError(t, err)
	defer clients.Close()
	manager := &InstanceGroupManagers{Config: &utils.Config{
		Client: clients, ProjectID: fakeProject, Region: fakeRegion,
	}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, _, err = manager.processMIG(ctx, utils.MIGRef{Name: "mig-a", Zone: zoneB}, nil, utils.InstanceMIGStopped)
	require.ErrorIs(t, err, context.Canceled)
}
