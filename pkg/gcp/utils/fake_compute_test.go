package utils_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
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
	inst := &computepb.Instance{Name: ptr.To(name), Labels: map[string]string{"env": "dev"}}
	if createdBy != "" {
		inst.Metadata = testutil.CreatedByMetadata(createdBy)
	}
	return inst
}

func discoveryFixture(fake *testutil.FakeCompute) {
	fake.Handle(http.MethodGet, testZonePath+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
		instanceCreatedBy("a-1", "projects/p/zones/"+testZone+"/instanceGroupManagers/mig-a"),
		instanceCreatedBy("a-2", "projects/p/zones/"+testZone+"/instanceGroupManagers/mig-a"),
		instanceCreatedBy("r-1", "projects/p/regions/europe-west1/instanceGroupManagers/mig-r"),
		instanceCreatedBy("s-1", ""),
		instanceCreatedBy("s-2", "projects/p/zones/"+testZone+"/instanceTemplates/tpl"),
		instanceCreatedBy("n-1", "projects/123456/zones/"+testZone+"/instanceGroupManagers/mig-n"),
		instanceCreatedBy("o-1", "projects/other/zones/"+testZone+"/instanceGroupManagers/mig-o"),
		instanceCreatedBy("x-region", "projects/p/regions/us-central1/instanceGroupManagers/mig-x"),
		instanceCreatedBy("x-zone", "projects/p/zones/us-central1-a/instanceGroupManagers/mig-x"),
		{Name: ptr.To("not-matching"), Labels: map[string]string{"env": "prod"}},
	}})
}

var devSelector = &metaV1.LabelSelector{MatchLabels: map[string]string{"env": "dev"}}

func TestDiscoverMIGsFromInstanceLabels(t *testing.T) {
	fake, clients := newFake(t)
	discoveryFixture(fake)

	got, err := utils.DiscoverMIGsFromInstanceLabels(t.Context(), clients, testProject, "europe-west1", []string{testZone}, devSelector)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// The project segment of created-by is ignored: mig-n and mig-o are looked up in the configured project.
	want := utils.MIGDiscoveryResult{
		Refs: []utils.MIGRef{
			{Name: "mig-a", Zone: testZone}, {Name: "mig-r", Region: "europe-west1"},
			{Name: "mig-n", Zone: testZone}, {Name: "mig-o", Zone: testZone},
		},
		MatchedInstances:  9,
		SkippedStandalone: 2,
		Rejected:          []string{"x-region", "x-zone"},
	}
	if !slices.Equal(got.Refs, want.Refs) || got.MatchedInstances != want.MatchedInstances ||
		got.SkippedStandalone != want.SkippedStandalone || got.SkippedRegional != 0 ||
		!slices.Equal(got.Rejected, want.Rejected) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if claims := got.Claims[want.Refs[0]]; len(claims) != 2 || claims[0].GetName() != "a-1" || claims[1].GetName() != "a-2" {
		t.Fatalf("unexpected claims for mig-a: %+v", claims)
	}

	reqs := fake.Requests(http.MethodGet, testZonePath+"/instances")
	if len(reqs) != 1 {
		t.Fatalf("expected 1 instances list request, got %d", len(reqs))
	}
}

func TestGetMIGNamesFromInstanceLabels_ZonalOnly(t *testing.T) {
	fake, clients := newFake(t)
	discoveryFixture(fake)

	got, err := utils.GetMIGNamesFromInstanceLabels(t.Context(), clients, testProject, []string{testZone}, devSelector)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantRefs := []utils.MIGRef{{Name: "mig-a", Zone: testZone}, {Name: "mig-n", Zone: testZone}, {Name: "mig-o", Zone: testZone}}
	if !slices.Equal(got.Refs, wantRefs) || got.SkippedRegional != 2 || got.SkippedStandalone != 2 {
		t.Fatalf("got %+v, want zonal refs %v, 2 regional and 2 standalone skipped", got, wantRefs)
	}
}

func TestDiscoverMIGsFromInstanceLabels_ListError(t *testing.T) {
	fake, clients := newFake(t)
	fake.HandleError(http.MethodGet, testZonePath+"/instances", http.StatusForbidden)

	_, err := utils.DiscoverMIGsFromInstanceLabels(t.Context(), clients, testProject, "europe-west1", []string{testZone}, nil)
	if err == nil || !strings.Contains(err.Error(), "failed to list instances for MIG discovery") {
		t.Fatalf("expected wrapped list error, got %v", err)
	}
}

func TestWaitForZoneOperation(t *testing.T) {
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

			err := utils.WaitForZoneOperationEvery(t.Context(), clients, testProject, "op-1", testZone, time.Millisecond)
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

func TestWaitForRegionOperation(t *testing.T) {
	opPath := "/compute/v1/projects/" + testProject + "/regions/europe-west1/operations/op-1"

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
			name: "done with error",
			setup: func(f *testutil.FakeCompute) {
				f.Handle(http.MethodGet, opPath, &computepb.Operation{
					Name:   ptr.To("op-1"),
					Status: computepb.Operation_DONE.Enum(),
					Error:  &computepb.Error{Errors: []*computepb.Errors{{Code: ptr.To("QUOTA")}}},
				})
			},
			wantErr: "failed",
		},
		{
			name:    "get error",
			setup:   func(f *testutil.FakeCompute) { f.HandleError(http.MethodGet, opPath, http.StatusForbidden) },
			wantErr: "failed to get status of region operation",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake, clients := newFake(t)
			tt.setup(fake)

			err := utils.WaitForRegionOperationEvery(t.Context(), clients, testProject, "op-1", "europe-west1", time.Millisecond)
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

func TestWaitForRegionOperation_NilClient(t *testing.T) {
	err := utils.WaitForRegionOperation(t.Context(), &utils.ClientSet{}, testProject, "op-1", "europe-west1")
	if err == nil || !strings.Contains(err.Error(), "RegionOperations client cannot be nil") {
		t.Fatalf("expected nil-client error, got %v", err)
	}
}
