package vminstances

import (
	"context"
	"net/http"

	computepb "cloud.google.com/go/compute/apiv1/computepb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils/testutil"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

var _ = Describe("VMInstances.SetState", func() {
	const (
		project  = "p"
		region   = "europe-west1"
		zone     = "europe-west1-b"
		zonePath = "/compute/v1/projects/" + project + "/zones/" + zone
	)

	var (
		ctx  context.Context
		fake *testutil.FakeCompute
		cfg  *utils.Config
	)

	instance := func(name, createdBy string) *computepb.Instance {
		inst := &computepb.Instance{
			Name:   ptr.To(name),
			Status: ptr.To(utils.InstanceRunning),
			Zone:   ptr.To("https://www.googleapis.com/compute/v1/projects/" + project + "/zones/" + zone),
		}
		if createdBy != "" {
			inst.Metadata = testutil.CreatedByMetadata(createdBy)
		}
		return inst
	}

	BeforeEach(func() {
		ctx = context.Background()
		fake = testutil.NewFakeCompute()
		DeferCleanup(fake.Close)

		clients, err := fake.ClientSet(ctx)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(clients.Close)

		cfg = &utils.Config{
			Client:    clients,
			ProjectID: project,
			Region:    region,
			Period:    &period.Period{Type: common.PeriodTypeDown},
		}

		fake.HandleRegion(project, region, zone)
		fake.Handle(http.MethodGet, zonePath+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
			instance("mig-vm", "projects/p/zones/"+zone+"/instanceGroupManagers/my-mig"),
			instance("standalone-vm", ""),
		}})
		fake.Handle(http.MethodPost, zonePath+"/instances/standalone-vm/stop", &computepb.Operation{Name: ptr.To("op-1")})
	})

	It("skips MIG-managed instances, reports them as failed, and stops standalone ones", func() {
		vm, err := New(ctx, cfg)
		Expect(err).NotTo(HaveOccurred())

		success, failed, err := vm.SetState(ctx)
		Expect(err).NotTo(HaveOccurred())

		Expect(failed).To(HaveLen(1))
		Expect(failed[0].Name).To(Equal("mig-vm"))
		Expect(failed[0].Reason).To(ContainSubstring("use the instance-group-managers resource type"))

		Expect(success).To(HaveLen(1))
		Expect(success[0].Name).To(Equal("standalone-vm"))

		Expect(fake.Requests(http.MethodPost, zonePath+"/instances/mig-vm/stop")).To(BeEmpty())
		Expect(fake.Requests(http.MethodPost, zonePath+"/instances/standalone-vm/stop")).To(HaveLen(1))
	})

	It("scales only instances listed in Config.Names", func() {
		fake.Handle(http.MethodGet, zonePath+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
			instance("keep-vm", ""),
			instance("skip-vm", ""),
		}})
		fake.Handle(http.MethodPost, zonePath+"/instances/keep-vm/stop", &computepb.Operation{Name: ptr.To("op-keep")})
		fake.Handle(http.MethodPost, zonePath+"/instances/skip-vm/stop", &computepb.Operation{Name: ptr.To("op-skip")})
		cfg.Names = []string{"keep-vm"}

		vm, err := New(ctx, cfg)
		Expect(err).NotTo(HaveOccurred())

		success, failed, err := vm.SetState(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(failed).To(BeEmpty())
		Expect(success).To(HaveLen(1))
		Expect(success[0].Name).To(Equal("keep-vm"))
		Expect(fake.Requests(http.MethodPost, zonePath+"/instances/keep-vm/stop")).To(HaveLen(1))
		Expect(fake.Requests(http.MethodPost, zonePath+"/instances/skip-vm/stop")).To(BeEmpty())
	})

	It("reports configured names that are not found", func() {
		fake.Handle(http.MethodGet, zonePath+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
			instance("standalone-vm", ""),
		}})
		cfg.Names = []string{"missing-vm"}

		vm, err := New(ctx, cfg)
		Expect(err).NotTo(HaveOccurred())
		success, failed, err := vm.SetState(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(success).To(BeEmpty())
		Expect(failed).To(HaveLen(1))
		Expect(failed[0].Name).To(Equal("missing-vm"))
		Expect(failed[0].Reason).To(ContainSubstring("not found"))
	})

	It("applies names and label selectors together", func() {
		matching := instance("matching-vm", "")
		matching.Labels = map[string]string{"env": "dev"}
		excluded := instance("excluded-vm", "")
		excluded.Labels = map[string]string{"env": "prod"}
		fake.Handle(http.MethodGet, zonePath+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{matching, excluded}})
		fake.Handle(http.MethodPost, zonePath+"/instances/matching-vm/stop", &computepb.Operation{Name: ptr.To("op-match")})
		fake.Handle(http.MethodPost, zonePath+"/instances/excluded-vm/stop", &computepb.Operation{Name: ptr.To("op-excluded")})
		cfg.Names = []string{"matching-vm", "excluded-vm", "missing-vm"}
		cfg.LabelSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"env": "dev"}}

		vm, err := New(ctx, cfg)
		Expect(err).NotTo(HaveOccurred())
		success, failed, err := vm.SetState(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(success).To(HaveLen(1))
		Expect(success[0].Name).To(Equal("matching-vm"))
		Expect(failed).To(HaveLen(2))
		Expect(failed).To(ContainElement(HaveField("Name", "excluded-vm")))
		Expect(failed).To(ContainElement(HaveField("Name", "missing-vm")))
		Expect(fake.Requests(http.MethodPost, zonePath+"/instances/matching-vm/stop")).To(HaveLen(1))
		Expect(fake.Requests(http.MethodPost, zonePath+"/instances/excluded-vm/stop")).To(BeEmpty())
	})

	It("honors dry-run from context", func() {
		fake.Handle(http.MethodGet, zonePath+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{
			instance("dry-vm", ""),
		}})
		fake.Handle(http.MethodPost, zonePath+"/instances/dry-vm/stop", &computepb.Operation{Name: ptr.To("op-dry")})
		cfg.DryRun = false

		vm, err := New(ctx, cfg)
		Expect(err).NotTo(HaveOccurred())
		_, _, err = vm.SetState(utils.WithDryRun(ctx, true))
		Expect(err).NotTo(HaveOccurred())
		Expect(fake.Requests(http.MethodPost, zonePath+"/instances/dry-vm/stop")).To(BeEmpty())
	})

	DescribeTable("records transitional instances without mutation",
		func(status string) {
			transitioning := instance("transition-"+status, "")
			transitioning.Status = ptr.To(status)
			fake.Handle(http.MethodGet, zonePath+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{transitioning}})

			vm, err := New(ctx, cfg)
			Expect(err).NotTo(HaveOccurred())
			success, failed, err := vm.SetState(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(success).To(BeEmpty())
			Expect(failed).To(HaveLen(1))
			Expect(failed[0].Reason).ToNot(BeEmpty())
			Expect(fake.Requests(http.MethodPost, zonePath+"/instances/transition-"+status+"/stop")).To(BeEmpty())
		},
		Entry("provisioning", "PROVISIONING"),
		Entry("staging", "STAGING"),
		Entry("stopping", "STOPPING"),
		Entry("starting", "STARTING"),
		Entry("suspending", "SUSPENDING"),
		Entry("repairing", "REPAIRING"),
		Entry("deprovisioning", "DEPROVISIONING"),
		Entry("pending", "PENDING"),
		Entry("pending stop", "PENDING_STOP"),
	)

	DescribeTable("records transitional instances without start mutation",
		func(status string) {
			transitioning := instance("transition-"+status, "")
			transitioning.Status = ptr.To(status)
			fake.Handle(http.MethodGet, zonePath+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{transitioning}})
			cfg.Period.Type = common.PeriodTypeUp

			vm, err := New(ctx, cfg)
			Expect(err).NotTo(HaveOccurred())
			success, failed, err := vm.SetState(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(success).To(BeEmpty())
			Expect(failed).To(HaveLen(1))
			Expect(failed[0].Reason).ToNot(BeEmpty())
			Expect(fake.Requests(http.MethodPost, zonePath+"/instances/transition-"+status+"/start")).To(BeEmpty())
		},
		Entry("provisioning", "PROVISIONING"),
		Entry("staging", "STAGING"),
		Entry("stopping", "STOPPING"),
		Entry("starting", "STARTING"),
		Entry("suspending", "SUSPENDING"),
		Entry("repairing", "REPAIRING"),
		Entry("deprovisioning", "DEPROVISIONING"),
		Entry("pending", "PENDING"),
		Entry("pending stop", "PENDING_STOP"),
	)

	It("records transitioning instances as failed so restore is retried", func() {
		stopping := instance("stopping-vm", "")
		stopping.Status = ptr.To(utils.InstanceStopping)
		fake.Handle(http.MethodGet, zonePath+"/instances", &computepb.InstanceList{Items: []*computepb.Instance{stopping}})

		vm, err := New(ctx, cfg)
		Expect(err).NotTo(HaveOccurred())

		success, failed, err := vm.SetState(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(success).To(BeEmpty())
		Expect(failed).To(HaveLen(1))
		Expect(failed[0].Name).To(Equal("stopping-vm"))
	})
})
