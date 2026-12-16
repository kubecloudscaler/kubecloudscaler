package utils_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	computepb "cloud.google.com/go/compute/apiv1/computepb"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils/testutil"
)

const (
	testProject  = "p"
	testZone     = "europe-west1-b"
	testZonePath = "/compute/v1/projects/" + testProject + "/zones/" + testZone
)

func newFake(t *testing.T) (*testutil.FakeCompute, *utils.ClientSet) {
	t.Helper()
	fake := testutil.NewFakeCompute()
	t.Cleanup(fake.Close)
	clients, err := fake.ClientSet(t.Context())
	if err != nil {
		t.Fatalf("client set: %v", err)
	}
	t.Cleanup(func() { _ = clients.Close() })
	return fake, clients
}

func instanceCreatedBy(name, createdBy string) *computepb.Instance {
	inst := &computepb.Instance{Name: ptr.To(name)}
	if createdBy != "" {
		inst.Metadata = &computepb.Metadata{Items: []*computepb.Items{
			{Key: ptr.To("created-by"), Value: ptr.To(createdBy)},
		}}
	}
	return inst
}

func TestGetMIGNamesFromInstanceLabels(t *testing.T) {
	fake, clients := newFake(t)
	fake.Handle(http.MethodGet, testZonePath+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
		instanceCreatedBy("a-1", "projects/p/zones/"+testZone+"/instanceGroupManagers/mig-a"),
		instanceCreatedBy("a-2", "projects/p/zones/"+testZone+"/instanceGroupManagers/mig-a"),
		instanceCreatedBy("r-1", "projects/p/regions/europe-west1/instanceGroupManagers/mig-r"),
		instanceCreatedBy("s-1", ""),
		instanceCreatedBy("s-2", "projects/p/zones/"+testZone+"/instanceTemplates/tpl"),
	}})

	ls := &metaV1.LabelSelector{MatchLabels: map[string]string{"env": "dev"}}
	got, err := utils.GetMIGNamesFromInstanceLabels(t.Context(), clients, testProject, []string{testZone}, ls)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := utils.MIGDiscoveryResult{
		Refs:              []utils.MIGRef{{Name: "mig-a", Zone: testZone}},
		MatchedInstances:  5,
		SkippedRegional:   1,
		SkippedStandalone: 2,
	}
	if len(got.Refs) != 1 || got.Refs[0] != want.Refs[0] || got.MatchedInstances != want.MatchedInstances ||
		got.SkippedRegional != want.SkippedRegional || got.SkippedStandalone != want.SkippedStandalone {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	reqs := fake.Requests(http.MethodGet, testZonePath+"/instances")
	if len(reqs) != 1 {
		t.Fatalf("expected 1 instances list request, got %d", len(reqs))
	}
}

func TestGetMIGNamesFromInstanceLabels_ListError(t *testing.T) {
	fake, clients := newFake(t)
	fake.HandleError(http.MethodGet, testZonePath+"/instances", http.StatusForbidden)

	_, err := utils.GetMIGNamesFromInstanceLabels(t.Context(), clients, testProject, []string{testZone}, nil)
	if err == nil || !strings.Contains(err.Error(), "failed to list instances for MIG discovery") {
		t.Fatalf("expected wrapped list error, got %v", err)
	}
}

func TestWaitForZoneOperation(t *testing.T) {
	t.Cleanup(utils.SetOperationCheckIntervalForTest(time.Millisecond))
	opPath := testZonePath + "/operations/op-1"

	tests := []struct {
		name    string
		setup   func(*testutil.FakeCompute)
		wantErr string
	}{
		{
			name: "done",
			setup: func(f *testutil.FakeCompute) {
				f.Handle(http.MethodGet, opPath, &computepb.Operation{Name: ptr.To("op-1"), Status: computepb.Operation_DONE.Enum()})
			},
		},
		{
			name: "done with errors",
			setup: func(f *testutil.FakeCompute) {
				f.Handle(http.MethodGet, opPath, &computepb.Operation{
					Name:   ptr.To("op-1"),
					Status: computepb.Operation_DONE.Enum(),
					Error:  &computepb.Error{Errors: []*computepb.Errors{{Code: ptr.To("QUOTA_EXCEEDED")}}},
				})
			},
			wantErr: "failed",
		},
		{
			name:    "get error",
			setup:   func(f *testutil.FakeCompute) { f.HandleError(http.MethodGet, opPath, http.StatusForbidden) },
			wantErr: "failed to get status",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake, clients := newFake(t)
			tt.setup(fake)

			err := utils.WaitForZoneOperation(t.Context(), clients, testProject, "op-1", testZone)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestWaitForZoneOperation_ContextCancelled(t *testing.T) {
	_, clients := newFake(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := utils.WaitForZoneOperation(ctx, clients, testProject, "op-1", testZone)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestWaitForZoneOperation_EmptyName(t *testing.T) {
	_, clients := newFake(t)
	err := utils.WaitForZoneOperation(t.Context(), clients, testProject, "", testZone)
	if err == nil || !strings.Contains(err.Error(), "operation name cannot be empty") {
		t.Fatalf("expected empty-name error, got %v", err)
	}
}
