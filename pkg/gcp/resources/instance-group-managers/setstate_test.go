package instancegroupmanagers

import (
	"context"
	"net/http"

	computepb "cloud.google.com/go/compute/apiv1/computepb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils/testutil"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

const (
	fakeProject = "p"
	fakeRegion  = "europe-west1"
	zoneB       = "europe-west1-b"
	zoneC       = "europe-west1-c"
	basePath    = "/compute/v1/projects/" + fakeProject
)

func zonePath(zone string) string { return basePath + "/zones/" + zone }

func migPath(zone, mig string) string { return zonePath(zone) + "/instanceGroupManagers/" + mig }

func managedInstance(name, status, action string) *computepb.ManagedInstance {
	return &computepb.ManagedInstance{
		Instance:       ptr.To("https://www.googleapis.com/compute/v1/projects/p/zones/europe-west1-b/instances/" + name),
		InstanceStatus: ptr.To(status),
		CurrentAction:  ptr.To(action),
	}
}

var _ = Describe("InstanceGroupManagers.SetState", func() {
	var (
		ctx  context.Context
		fake *testutil.FakeCompute
		cfg  *utils.Config
	)

	BeforeEach(func() {
		ctx = context.Background()
		fake = testutil.NewFakeCompute()
		DeferCleanup(fake.Close)

		clients, err := fake.ClientSet(ctx)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(clients.Close)

		cfg = &utils.Config{
			Client:    clients,
			ProjectID: fakeProject,
			Region:    fakeRegion,
			Names:     []string{"mig-a"},
			Period:    &period.Period{Type: common.PeriodTypeDown},
		}

		fake.Handle(http.MethodGet, basePath+"/regions/"+fakeRegion, &computepb.Region{
			Zones: []string{
				"https://www.googleapis.com/compute/v1/projects/p/zones/" + zoneB,
				"https://www.googleapis.com/compute/v1/projects/p/zones/" + zoneC,
			},
		})
		fake.Handle(http.MethodGet, zonePath(zoneB)+"/instanceGroupManagers", &computepb.InstanceGroupManagerList{
			Items: []*computepb.InstanceGroupManager{{Name: ptr.To("mig-a")}, {Name: ptr.To("mig-other")}},
		})
		fake.Handle(http.MethodGet, zonePath(zoneC)+"/instanceGroupManagers", &computepb.InstanceGroupManagerList{})
		fake.Handle(http.MethodPost, migPath(zoneB, "mig-a")+"/listManagedInstances",
			&computepb.InstanceGroupManagersListManagedInstancesResponse{
				ManagedInstances: []*computepb.ManagedInstance{
					managedInstance("vm-1", "RUNNING", "NONE"),
					managedInstance("vm-2", "STOPPED", "NONE"),
				},
			})
		fake.Handle(http.MethodPost, migPath(zoneB, "mig-a")+"/stopInstances", &computepb.Operation{Name: ptr.To("op-stop")})
		fake.Handle(http.MethodPost, migPath(zoneB, "mig-a")+"/startInstances", &computepb.Operation{Name: ptr.To("op-start")})
	})

	run := func() ([]common.ScalerStatusSuccess, []common.ScalerStatusFailed, error) {
		igm, err := New(ctx, cfg)
		Expect(err).NotTo(HaveOccurred())
		return igm.SetState(ctx)
	}

	It("stops only the running instances of the named MIG", func() {
		success, failed, err := run()
		Expect(err).NotTo(HaveOccurred())
		Expect(failed).To(BeEmpty())
		Expect(success).To(HaveLen(1))
		Expect(success[0].Name).To(Equal(zoneB + "/mig-a"))
		Expect(success[0].Comment).To(Equal("stop requested for 1 instance(s); operation op-stop not awaited"))

		reqs := fake.Requests(http.MethodPost, migPath(zoneB, "mig-a")+"/stopInstances")
		Expect(reqs).To(HaveLen(1))
		Expect(reqs[0].Body).To(ContainSubstring("instances/vm-1"))
		Expect(reqs[0].Body).NotTo(ContainSubstring("instances/vm-2"))
		Expect(fake.Requests(http.MethodPost, migPath(zoneB, "mig-a")+"/startInstances")).To(BeEmpty())
		Expect(fake.Requests(http.MethodPost, migPath(zoneB, "mig-other")+"/listManagedInstances")).To(BeEmpty())
	})

	It("starts stopped instances during an up period", func() {
		cfg.Period = &period.Period{Type: common.PeriodTypeUp}

		success, failed, err := run()
		Expect(err).NotTo(HaveOccurred())
		Expect(failed).To(BeEmpty())
		Expect(success[0].Comment).To(Equal("start requested for 1 instance(s); operation op-start not awaited"))

		reqs := fake.Requests(http.MethodPost, migPath(zoneB, "mig-a")+"/startInstances")
		Expect(reqs).To(HaveLen(1))
		Expect(reqs[0].Body).To(ContainSubstring("instances/vm-2"))
		Expect(fake.Requests(http.MethodPost, migPath(zoneB, "mig-a")+"/stopInstances")).To(BeEmpty())
	})

	It("does not mutate in dry-run mode", func() {
		cfg.DryRun = true

		success, failed, err := run()
		Expect(err).NotTo(HaveOccurred())
		Expect(failed).To(BeEmpty())
		Expect(success[0].Comment).To(Equal("Dry run mode"))
		Expect(fake.RequestsByMethod(http.MethodPost)).To(HaveLen(1)) // listManagedInstances only
	})

	It("reports configured names that are not found", func() {
		cfg.Names = []string{"mig-a", "missing"}

		_, failed, err := run()
		Expect(err).NotTo(HaveOccurred())
		Expect(failed).To(HaveLen(1))
		Expect(failed[0].Name).To(Equal("missing"))
		Expect(failed[0].Reason).To(ContainSubstring("MIG not found in region"))
	})

	It("reports a failed zone list and still processes the other zones", func() {
		fake.HandleError(http.MethodGet, zonePath(zoneC)+"/instanceGroupManagers", http.StatusForbidden)

		success, failed, err := run()
		Expect(err).NotTo(HaveOccurred())
		Expect(success).To(HaveLen(1))
		Expect(failed).To(HaveLen(1))
		Expect(failed[0].Name).To(Equal(zoneC))
		Expect(failed[0].Reason).To(ContainSubstring(migListPermission))
	})

	It("returns an error without mutating when every zone list fails", func() {
		fake.HandleError(http.MethodGet, zonePath(zoneB)+"/instanceGroupManagers", http.StatusForbidden)
		fake.HandleError(http.MethodGet, zonePath(zoneC)+"/instanceGroupManagers", http.StatusForbidden)

		_, _, err := run()
		Expect(err).To(MatchError(ContainSubstring("every zone")))
		Expect(fake.RequestsByMethod(http.MethodPost)).To(BeEmpty())
	})

	It("reports a MIG whose managed instances cannot be listed", func() {
		fake.HandleError(http.MethodPost, migPath(zoneB, "mig-a")+"/listManagedInstances", http.StatusForbidden)

		success, failed, err := run()
		Expect(err).NotTo(HaveOccurred())
		Expect(success).To(BeEmpty())
		Expect(failed).To(HaveLen(1))
		Expect(failed[0].Reason).To(ContainSubstring(migGetPermission))
	})

	It("reports a failed mutation with the update permission hint", func() {
		fake.HandleError(http.MethodPost, migPath(zoneB, "mig-a")+"/stopInstances", http.StatusForbidden)

		success, failed, err := run()
		Expect(err).NotTo(HaveOccurred())
		Expect(success).To(BeEmpty())
		Expect(failed).To(HaveLen(1))
		Expect(failed[0].Reason).To(ContainSubstring(migUpdatePermission))
	})

	It("rejects an operation without a name", func() {
		fake.Handle(http.MethodPost, migPath(zoneB, "mig-a")+"/stopInstances", &computepb.Operation{})

		_, failed, err := run()
		Expect(err).NotTo(HaveOccurred())
		Expect(failed).To(HaveLen(1))
		Expect(failed[0].Reason).To(ContainSubstring("no operation returned"))
	})

	Context("with label discovery", func() {
		createdBy := func(url string) *computepb.Metadata {
			return &computepb.Metadata{Items: []*computepb.Items{{Key: ptr.To("created-by"), Value: ptr.To(url)}}}
		}

		BeforeEach(func() {
			cfg.Names = nil
			cfg.LabelSelector = &metaV1.LabelSelector{MatchLabels: map[string]string{"env": "dev"}}
			fake.Handle(http.MethodGet, zonePath(zoneC)+"/instances", &computepb.InstanceList{})
		})

		It("scales the owning zonal MIG and reports skipped instances", func() {
			fake.Handle(http.MethodGet, zonePath(zoneB)+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
				{Name: ptr.To("vm-1"), Metadata: createdBy("projects/p/zones/" + zoneB + "/instanceGroupManagers/mig-a")},
				{Name: ptr.To("vm-2"), Metadata: createdBy("projects/p/zones/" + zoneB + "/instanceGroupManagers/mig-a")},
				{Name: ptr.To("vm-r"), Metadata: createdBy("projects/p/regions/" + fakeRegion + "/instanceGroupManagers/mig-r")},
				{Name: ptr.To("vm-s")},
			}})

			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(success).To(HaveLen(1))
			Expect(success[0].Name).To(Equal(zoneB + "/mig-a"))
			Expect(failed).To(HaveLen(1))
			Expect(failed[0].Reason).To(ContainSubstring("2 of 4 labeled instance(s) are not in a zonal MIG"))
			Expect(fake.Requests(http.MethodPost, migPath(zoneB, "mig-a")+"/stopInstances")).To(HaveLen(1))

			listReq := fake.Requests(http.MethodGet, zonePath(zoneB)+"/instances")
			Expect(listReq).To(HaveLen(1))
		})

		It("reports when no labeled instance belongs to a zonal MIG", func() {
			fake.Handle(http.MethodGet, zonePath(zoneB)+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
				{Name: ptr.To("vm-s")},
			}})

			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(success).To(BeEmpty())
			Expect(failed).To(HaveLen(1))
			Expect(failed[0].Reason).To(ContainSubstring("1 of 1 labeled instance(s)"))
			Expect(fake.RequestsByMethod(http.MethodPost)).To(BeEmpty())
		})

		It("reports success when nothing matches the selector", func() {
			fake.Handle(http.MethodGet, zonePath(zoneB)+"/instances", &computepb.InstanceList{})

			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(failed).To(BeEmpty())
			Expect(success).To(HaveLen(1))
			Expect(success[0].Comment).To(Equal("No instance group managers found"))
		})
	})

	It("returns a wrapped error when zones cannot be resolved", func() {
		fake.HandleError(http.MethodGet, basePath+"/regions/"+fakeRegion, http.StatusNotFound)

		_, _, err := run()
		Expect(err).To(MatchError(ContainSubstring("failed to get zones")))
	})
})
