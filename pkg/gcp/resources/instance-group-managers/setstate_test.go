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

func migPath(mig string) string { return zonePath(zoneB) + "/instanceGroupManagers/" + mig }

func regionPath() string { return basePath + "/regions/" + fakeRegion }

func regionalMIGPath() string { return regionPath() + "/instanceGroupManagers/mig-r" }

func instanceURL(name string) string {
	return "https://www.googleapis.com/compute/v1/projects/" + fakeProject + "/zones/" + zoneB + "/instances/" + name
}

// labeled returns an env=dev instance of zoneB whose created-by metadata names createdBy.
func labeled(name, createdBy string) *computepb.Instance {
	return &computepb.Instance{
		Name:     ptr.To(name),
		SelfLink: ptr.To(instanceURL(name)),
		Labels:   map[string]string{"env": "dev"},
		Metadata: testutil.CreatedByMetadata(createdBy),
	}
}

func handleRegionalMIG(fake *testutil.FakeCompute, shape, redistribution string) {
	mig := &computepb.InstanceGroupManager{Name: ptr.To("mig-r")}
	if shape != "" {
		mig.DistributionPolicy = &computepb.DistributionPolicy{TargetShape: ptr.To(shape)}
	}
	if redistribution != "" {
		mig.UpdatePolicy = &computepb.InstanceGroupManagerUpdatePolicy{InstanceRedistributionType: ptr.To(redistribution)}
	}
	fake.Handle(http.MethodGet, regionalMIGPath(), mig)
}

func managedInstance(name, status, action string) *computepb.ManagedInstance {
	return &computepb.ManagedInstance{
		Instance:       ptr.To(instanceURL(name)),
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

		fake.HandleRegion(fakeProject, fakeRegion, zoneB, zoneC)
		fake.Handle(http.MethodGet, zonePath(zoneB)+"/instanceGroupManagers", &computepb.InstanceGroupManagerList{
			Items: []*computepb.InstanceGroupManager{{Name: ptr.To("mig-a")}, {Name: ptr.To("mig-other")}},
		})
		fake.Handle(http.MethodGet, zonePath(zoneC)+"/instanceGroupManagers", &computepb.InstanceGroupManagerList{})
		fake.Handle(http.MethodGet, regionPath()+"/instanceGroupManagers", &computepb.InstanceGroupManagerList{})
		fake.Handle(http.MethodPost, migPath("mig-a")+"/listManagedInstances",
			&computepb.InstanceGroupManagersListManagedInstancesResponse{
				ManagedInstances: []*computepb.ManagedInstance{
					managedInstance("vm-1", "RUNNING", "NONE"),
					managedInstance("vm-2", "STOPPED", "NONE"),
				},
			})
		fake.Handle(http.MethodPost, migPath("mig-a")+"/stopInstances", &computepb.Operation{Name: ptr.To("op-stop")})
		fake.Handle(http.MethodPost, migPath("mig-a")+"/startInstances", &computepb.Operation{Name: ptr.To("op-start")})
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

		reqs := fake.Requests(http.MethodPost, migPath("mig-a")+"/stopInstances")
		Expect(reqs).To(HaveLen(1))
		Expect(reqs[0].Body).To(ContainSubstring("instances/vm-1"))
		Expect(reqs[0].Body).NotTo(ContainSubstring("instances/vm-2"))
		Expect(fake.Requests(http.MethodPost, migPath("mig-a")+"/startInstances")).To(BeEmpty())
		Expect(fake.Requests(http.MethodPost, migPath("mig-other")+"/listManagedInstances")).To(BeEmpty())
	})

	It("starts stopped instances during an up period", func() {
		cfg.Period = &period.Period{Type: common.PeriodTypeUp}

		success, failed, err := run()
		Expect(err).NotTo(HaveOccurred())
		Expect(failed).To(BeEmpty())
		Expect(success[0].Comment).To(Equal("start requested for 1 instance(s); operation op-start not awaited"))

		reqs := fake.Requests(http.MethodPost, migPath("mig-a")+"/startInstances")
		Expect(reqs).To(HaveLen(1))
		Expect(reqs[0].Body).To(ContainSubstring("instances/vm-2"))
		Expect(fake.Requests(http.MethodPost, migPath("mig-a")+"/stopInstances")).To(BeEmpty())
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

	It("lists zones only without a RegionInstanceGroupManagers client", func() {
		Expect(cfg.Client.RegionInstanceGroupManagers.Close()).To(Succeed())
		cfg.Client.RegionInstanceGroupManagers = nil

		success, failed, err := run()
		Expect(err).NotTo(HaveOccurred())
		Expect(failed).To(BeEmpty())
		Expect(success).To(HaveLen(1))
		Expect(fake.Requests(http.MethodGet, regionPath()+"/instanceGroupManagers")).To(BeEmpty())
	})

	It("returns an error without mutating when every zone and region list fails", func() {
		fake.HandleError(http.MethodGet, zonePath(zoneB)+"/instanceGroupManagers", http.StatusForbidden)
		fake.HandleError(http.MethodGet, zonePath(zoneC)+"/instanceGroupManagers", http.StatusForbidden)
		fake.HandleError(http.MethodGet, regionPath()+"/instanceGroupManagers", http.StatusForbidden)

		_, _, err := run()
		Expect(err).To(MatchError(ContainSubstring("every zone and region")))
		Expect(fake.RequestsByMethod(http.MethodPost)).To(BeEmpty())
	})

	Context("with a regional MIG", func() {
		BeforeEach(func() {
			cfg.Names = []string{"mig-r"}
			fake.Handle(http.MethodGet, regionPath()+"/instanceGroupManagers", &computepb.InstanceGroupManagerList{
				Items: []*computepb.InstanceGroupManager{{Name: ptr.To("mig-r")}},
			})
			fake.Handle(http.MethodPost, regionalMIGPath()+"/listManagedInstances",
				&computepb.RegionInstanceGroupManagersListInstancesResponse{
					ManagedInstances: []*computepb.ManagedInstance{
						managedInstance("vm-r1", "RUNNING", "NONE"),
						managedInstance("vm-r2", "STOPPED", "NONE"),
						managedInstance("vm-r3", "RUNNING", "RECREATING"),
					},
				})
			fake.Handle(http.MethodPost, regionalMIGPath()+"/stopInstances", &computepb.Operation{Name: ptr.To("op-rstop")})
			fake.Handle(http.MethodPost, regionalMIGPath()+"/startInstances", &computepb.Operation{Name: ptr.To("op-rstart")})
			handleRegionalMIG(fake, "EVEN", "NONE")
		})

		DescribeTable("refuses to stop a regional MIG GCP would reject",
			func(shape, redistribution string) {
				handleRegionalMIG(fake, shape, redistribution)

				success, failed, err := run()
				Expect(err).NotTo(HaveOccurred())
				Expect(success).To(BeEmpty())
				Expect(failed).To(HaveLen(1))
				Expect(failed[0].Name).To(Equal(fakeRegion + "/mig-r"))
				Expect(failed[0].Reason).To(ContainSubstring("regional MIG needs instanceRedistributionType NONE"))
				Expect(fake.Requests(http.MethodPost, regionalMIGPath()+"/stopInstances")).To(BeEmpty())
			},
			Entry("proactive redistribution", "EVEN", "PROACTIVE"),
			Entry("GCP defaults left unset", "", ""),
		)

		It("stops a regional MIG whose target shape has no redistribution", func() {
			handleRegionalMIG(fake, "BALANCED", "")

			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(failed).To(BeEmpty())
			Expect(success).To(HaveLen(1))
			Expect(fake.Requests(http.MethodPost, regionalMIGPath()+"/stopInstances")).To(HaveLen(1))
		})

		It("reports a name matching both a zonal and a regional MIG as ambiguous without mutating", func() {
			cfg.Names = []string{"mig-a"}
			fake.Handle(http.MethodGet, regionPath()+"/instanceGroupManagers", &computepb.InstanceGroupManagerList{
				Items: []*computepb.InstanceGroupManager{{Name: ptr.To("mig-a")}},
			})

			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(success).To(BeEmpty())
			Expect(failed).To(HaveLen(1))
			Expect(failed[0].Name).To(Equal("mig-a"))
			Expect(failed[0].Reason).To(Equal("ambiguous MIG name: found in " + zoneB + ", " + fakeRegion + "; none scaled"))
			Expect(fake.RequestsByMethod(http.MethodPost)).To(BeEmpty())
		})

		It("stops the running instances through the regional API", func() {
			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(failed).To(BeEmpty())
			Expect(success).To(HaveLen(1))
			Expect(success[0].Name).To(Equal(fakeRegion + "/mig-r"))
			Expect(success[0].Comment).To(Equal("stop requested for 1 instance(s); operation op-rstop not awaited"))

			reqs := fake.Requests(http.MethodPost, regionalMIGPath()+"/stopInstances")
			Expect(reqs).To(HaveLen(1))
			Expect(reqs[0].Body).To(ContainSubstring("instances/vm-r1"))
			Expect(reqs[0].Body).NotTo(ContainSubstring("instances/vm-r2"))
			Expect(reqs[0].Body).NotTo(ContainSubstring("instances/vm-r3"))
			Expect(fake.Requests(http.MethodPost, migPath("mig-r")+"/stopInstances")).To(BeEmpty())
		})

		It("starts the stopped instances and waits on the region operation", func() {
			cfg.Period = &period.Period{Type: common.PeriodTypeUp}
			cfg.WaitForOperation = true
			fake.Handle(http.MethodGet, regionPath()+"/operations/op-rstart",
				&computepb.Operation{Name: ptr.To("op-rstart"), Status: computepb.Operation_DONE.Enum()})

			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(failed).To(BeEmpty())
			Expect(success[0].Comment).To(Equal("start completed for 1 instance(s)"))

			reqs := fake.Requests(http.MethodPost, regionalMIGPath()+"/startInstances")
			Expect(reqs).To(HaveLen(1))
			Expect(reqs[0].Body).To(ContainSubstring("instances/vm-r2"))
			Expect(fake.Requests(http.MethodGet, regionPath()+"/operations/op-rstart")).NotTo(BeEmpty())
		})

		It("reports a failed regional mutation with the update permission hint", func() {
			fake.HandleError(http.MethodPost, regionalMIGPath()+"/stopInstances", http.StatusForbidden)

			_, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(failed).To(HaveLen(1))
			Expect(failed[0].Name).To(Equal(fakeRegion + "/mig-r"))
			Expect(failed[0].Reason).To(ContainSubstring(migUpdatePermission))
		})

		It("ignores a failed region list when every name resolved in a zone", func() {
			cfg.Names = []string{"mig-a"}
			fake.HandleError(http.MethodGet, regionPath()+"/instanceGroupManagers", http.StatusForbidden)

			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(success).To(HaveLen(1))
			Expect(failed).To(BeEmpty())
		})

		It("reports a failed region list when a name is not found", func() {
			cfg.Names = []string{"mig-a", "mig-r"}
			fake.HandleError(http.MethodGet, regionPath()+"/instanceGroupManagers", http.StatusForbidden)

			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(success).To(HaveLen(1))
			Expect(failed).To(HaveLen(2))
			Expect(failed[0].Name).To(Equal(fakeRegion))
			Expect(failed[0].Reason).To(ContainSubstring(migListPermission))
			Expect(failed[1].Name).To(Equal("mig-r"))
			Expect(failed[1].Reason).To(ContainSubstring("some locations could not be listed"))
		})
	})

	It("reports a MIG whose managed instances cannot be listed", func() {
		fake.HandleError(http.MethodPost, migPath("mig-a")+"/listManagedInstances", http.StatusForbidden)

		success, failed, err := run()
		Expect(err).NotTo(HaveOccurred())
		Expect(success).To(BeEmpty())
		Expect(failed).To(HaveLen(1))
		Expect(failed[0].Reason).To(ContainSubstring(migGetPermission))
	})

	It("reports a failed mutation with the update permission hint", func() {
		fake.HandleError(http.MethodPost, migPath("mig-a")+"/stopInstances", http.StatusForbidden)

		success, failed, err := run()
		Expect(err).NotTo(HaveOccurred())
		Expect(success).To(BeEmpty())
		Expect(failed).To(HaveLen(1))
		Expect(failed[0].Reason).To(ContainSubstring(migUpdatePermission))
	})

	It("rejects an operation without a name", func() {
		fake.Handle(http.MethodPost, migPath("mig-a")+"/stopInstances", &computepb.Operation{})

		_, failed, err := run()
		Expect(err).NotTo(HaveOccurred())
		Expect(failed).To(HaveLen(1))
		Expect(failed[0].Reason).To(ContainSubstring("no operation returned"))
	})

	Context("with label discovery", func() {
		BeforeEach(func() {
			cfg.Names = nil
			cfg.LabelSelector = &metaV1.LabelSelector{MatchLabels: map[string]string{"env": "dev"}}
			fake.Handle(http.MethodGet, zonePath(zoneC)+"/instances", &computepb.InstanceList{})
		})

		It("scales the owning zonal and regional MIGs and reports standalone instances", func() {
			fake.Handle(http.MethodPost, regionalMIGPath()+"/listManagedInstances",
				&computepb.RegionInstanceGroupManagersListInstancesResponse{
					ManagedInstances: []*computepb.ManagedInstance{managedInstance("vm-r", "RUNNING", "NONE")},
				})
			fake.Handle(http.MethodPost, regionalMIGPath()+"/stopInstances", &computepb.Operation{Name: ptr.To("op-rstop")})
			handleRegionalMIG(fake, "EVEN", "NONE")
			zonalMIG := "projects/p/zones/" + zoneB + "/instanceGroupManagers/mig-a"
			regionalMIG := "projects/p/regions/" + fakeRegion + "/instanceGroupManagers/mig-r"
			fake.Handle(http.MethodGet, zonePath(zoneB)+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
				labeled("vm-1", zonalMIG),
				labeled("vm-2", zonalMIG),
				labeled("vm-r", regionalMIG),
				{Name: ptr.To("vm-s"), Labels: map[string]string{"env": "dev"}},
				{Name: ptr.To("vm-excluded"), Labels: map[string]string{"env": "prod"}},
			}})

			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(success).To(HaveLen(2))
			Expect(success[0].Name).To(Equal(zoneB + "/mig-a"))
			Expect(success[1].Name).To(Equal(fakeRegion + "/mig-r"))
			Expect(failed).To(HaveLen(1))
			Expect(failed[0].Reason).To(ContainSubstring("1 of 4 labeled instance(s) are not in a MIG"))
			Expect(fake.Requests(http.MethodPost, migPath("mig-a")+"/stopInstances")).To(HaveLen(1))
			Expect(fake.Requests(http.MethodPost, regionalMIGPath()+"/stopInstances")).To(HaveLen(1))

			listReq := fake.Requests(http.MethodGet, zonePath(zoneB)+"/instances")
			Expect(listReq).To(HaveLen(1))
		})

		It("does not mutate a MIG named by a forged created-by", func() {
			forged := "projects/p/zones/" + zoneB + "/instanceGroupManagers/mig-a"
			fake.Handle(http.MethodGet, zonePath(zoneB)+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
				labeled("vm-forged", forged),
			}})

			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(success).To(BeEmpty())
			Expect(failed).To(HaveLen(1))
			Expect(failed[0].Name).To(Equal("vm-forged"))
			Expect(failed[0].Reason).To(ContainSubstring("does not manage this instance"))
			Expect(fake.Requests(http.MethodPost, migPath("mig-a")+"/listManagedInstances")).To(HaveLen(1))
			Expect(fake.Requests(http.MethodPost, migPath("mig-a")+"/stopInstances")).To(BeEmpty())
		})

		It("scales a MIG with one genuine member and reports the forged claimant", func() {
			zonalMIG := "projects/p/zones/" + zoneB + "/instanceGroupManagers/mig-a"
			fake.Handle(http.MethodGet, zonePath(zoneB)+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
				labeled("vm-1", zonalMIG),
				labeled("vm-forged", zonalMIG),
			}})

			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(success).To(HaveLen(1))
			Expect(failed).To(HaveLen(1))
			Expect(failed[0].Name).To(Equal("vm-forged"))
			reqs := fake.Requests(http.MethodPost, migPath("mig-a")+"/stopInstances")
			Expect(reqs).To(HaveLen(1))
			Expect(reqs[0].Body).NotTo(ContainSubstring("vm-forged"))
		})

		It("rejects a created-by outside the configured region or its zones without any MIG call", func() {
			fake.Handle(http.MethodGet, zonePath(zoneB)+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
				labeled("vm-other-region", "projects/p/regions/us-central1/instanceGroupManagers/mig-r"),
				labeled("vm-other-zone", "projects/p/zones/us-central1-a/instanceGroupManagers/mig-a"),
			}})

			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(success).To(BeEmpty())
			Expect(failed).To(HaveLen(2))
			Expect(failed[0].Reason).To(ContainSubstring("outside the configured region or its zones"))
			Expect(fake.RequestsByMethod(http.MethodPost)).To(BeEmpty())
		})

		It("looks a created-by naming another project up in the configured project only", func() {
			fake.Handle(http.MethodGet, zonePath(zoneB)+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
				labeled("vm-other-project", "projects/987654/zones/"+zoneB+"/instanceGroupManagers/mig-a"),
			}})

			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(success).To(BeEmpty())
			Expect(failed).To(HaveLen(1))
			Expect(failed[0].Reason).To(ContainSubstring("does not manage this instance"))
			posts := fake.RequestsByMethod(http.MethodPost)
			Expect(posts).To(HaveLen(1))
			Expect(posts[0].Path).To(Equal(migPath("mig-a") + "/listManagedInstances"))
		})

		It("reports regional MIG members as skipped without a RegionInstanceGroupManagers client", func() {
			Expect(cfg.Client.RegionInstanceGroupManagers.Close()).To(Succeed())
			cfg.Client.RegionInstanceGroupManagers = nil
			fake.Handle(http.MethodGet, zonePath(zoneB)+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
				labeled("vm-1", "projects/p/zones/"+zoneB+"/instanceGroupManagers/mig-a"),
				labeled("vm-r", "projects/p/regions/"+fakeRegion+"/instanceGroupManagers/mig-r"),
			}})

			success, failed, err := run()
			Expect(err).NotTo(HaveOccurred())
			Expect(success).To(HaveLen(1))
			Expect(success[0].Name).To(Equal(zoneB + "/mig-a"))
			Expect(failed).To(HaveLen(1))
			Expect(failed[0].Reason).To(ContainSubstring("1 labeled instance(s) belong to a regional MIG"))
			Expect(fake.Requests(http.MethodPost, regionalMIGPath()+"/listManagedInstances")).To(BeEmpty())
		})

		It("reports when no labeled instance belongs to a MIG", func() {
			fake.Handle(http.MethodGet, zonePath(zoneB)+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
				{Name: ptr.To("vm-s"), Labels: map[string]string{"env": "dev"}},
				{Name: ptr.To("vm-excluded"), Labels: map[string]string{"env": "prod"}},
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
