package clickhouse

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rs/zerolog/log"
	corev1 "k8s.io/api/core/v1"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	internalUtils "github.com/kubecloudscaler/kubecloudscaler/internal/utils"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/resources/base"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

const (
	envOrigKey         = "kubecloudscaler.cloud/original-value"
	envScalerKeyPrefix = "kubecloudscaler.cloud/"
)

var (
	envCHIGVR = schema.GroupVersionResource{Group: "clickhouse.altinity.com", Version: "v1", Resource: "clickhouseinstallations"}
	envCHKGVR = schema.GroupVersionResource{
		Group:    "clickhouse-keeper.altinity.com",
		Version:  "v1",
		Resource: "clickhousekeeperinstallations",
	}
)

type envKind struct {
	gvr   schema.GroupVersionResource
	kind  string
	build func(context.Context, *utils.Config) (*Clickhouse, error)
}

var (
	envCHI = envKind{gvr: envCHIGVR, kind: "ClickHouseInstallation", build: NewInstallations}
	envCHK = envKind{gvr: envCHKGVR, kind: "ClickHouseKeeperInstallation", build: NewKeeperInstallations}
)

func envtestAssetsDir() string {
	if os.Getenv("KUBEBUILDER_ASSETS") != "" {
		return ""
	}
	pattern := filepath.Join("..", "..", "..", "..", "bin", "k8s", fmt.Sprintf("*-%s-%s", goruntime.GOOS, goruntime.GOARCH))
	matches, err := filepath.Glob(pattern)
	Expect(err).ToNot(HaveOccurred())
	Expect(matches).To(HaveLen(1), "expected one envtest binary directory matching %s, run make setup-envtest", pattern)
	return matches[0]
}

type envCluster struct {
	env    *envtest.Environment
	dyn    dynamic.Interface
	kube   kubernetes.Interface
	ctx    context.Context
	cancel context.CancelFunc
}

func startEnvCluster(crdDir string) *envCluster {
	c := &envCluster{env: &envtest.Environment{
		CRDDirectoryPaths:     []string{crdDir},
		ErrorIfCRDPathMissing: true,
		BinaryAssetsDirectory: envtestAssetsDir(),
	}}
	cfg, err := c.env.Start()
	Expect(err).ToNot(HaveOccurred())
	c.dyn, err = dynamic.NewForConfig(cfg)
	Expect(err).ToNot(HaveOccurred())
	c.kube, err = kubernetes.NewForConfig(cfg)
	Expect(err).ToNot(HaveOccurred())
	c.ctx, c.cancel = context.WithCancel(log.Logger.WithContext(context.Background()))
	return c
}

func (c *envCluster) stop() {
	if c == nil {
		return
	}
	c.cancel()
	Expect(c.env.Stop()).To(Succeed())
}

func (c *envCluster) namespace() string {
	ns, err := c.kube.CoreV1().Namespaces().Create(c.ctx, &corev1.Namespace{
		ObjectMeta: metaV1.ObjectMeta{GenerateName: "chstop-"},
	}, metaV1.CreateOptions{})
	Expect(err).ToNot(HaveOccurred())
	return ns.Name
}

func (c *envCluster) create(k envKind, ns, name string, annotations map[string]any, spec map[string]any) *unstructured.Unstructured {
	metadata := map[string]any{"name": name, "namespace": ns, "labels": map[string]any{"app": "clickhouse"}}
	if annotations != nil {
		metadata["annotations"] = annotations
	}
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": k.gvr.Group + "/" + k.gvr.Version,
		"kind":       k.kind,
		"metadata":   metadata,
		"spec":       spec,
	}}
	created, err := c.dyn.Resource(k.gvr).Namespace(ns).Create(c.ctx, obj, metaV1.CreateOptions{})
	Expect(err).ToNot(HaveOccurred())
	return created
}

func (c *envCluster) get(k envKind, ns, name string) *unstructured.Unstructured {
	obj, err := c.dyn.Resource(k.gvr).Namespace(ns).Get(c.ctx, name, metaV1.GetOptions{})
	Expect(err).ToNot(HaveOccurred())
	return obj
}

func (c *envCluster) setState(
	k envKind, ns string, p *periodPkg.Period,
) ([]common.ScalerStatusSuccess, []common.ScalerStatusFailed, error) {
	manager, err := k.build(c.ctx, &utils.Config{
		Client:        c.kube,
		DynamicClient: c.dyn,
		Namespaces:    []string{ns},
		Period:        p,
	})
	Expect(err).ToNot(HaveOccurred())
	return manager.SetState(c.ctx)
}

func envPeriod(periodType common.PeriodType) *periodPkg.Period {
	return &periodPkg.Period{
		Type:      periodType,
		IsActive:  true,
		StartTime: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		EndTime:   time.Date(2024, 1, 1, 8, 0, 0, 0, time.UTC),
		Spec:      &common.RecurringPeriod{Timezone: ptr.To("UTC")},
	}
}

func envNoaction() *periodPkg.Period {
	p, err := internalUtils.SetActivePeriod(&log.Logger, nil, &common.ScalerStatus{}, true)
	Expect(err).ToNot(HaveOccurred())
	return p
}

func envStop(obj *unstructured.Unstructured) (any, bool) {
	v, found, err := unstructured.NestedFieldNoCopy(obj.Object, "spec", "stop")
	Expect(err).ToNot(HaveOccurred())
	return v, found
}

func envScalerKeys(annotations map[string]string) []string {
	var keys []string
	for k := range annotations {
		if strings.HasPrefix(k, envScalerKeyPrefix) {
			keys = append(keys, k)
		}
	}
	return keys
}

func clusterSpec() map[string]any {
	return map[string]any{"configuration": map[string]any{"clusters": []any{map[string]any{"name": "c"}}}}
}

type staleLister struct{ item base.ResourceItem }

func (l *staleLister) List(_ context.Context, _ string, _ metaV1.ListOptions) ([]base.ResourceItem, error) {
	return []base.ResourceItem{l.item}, nil
}

type staleGetter struct{ item base.ResourceItem }

func (g *staleGetter) Get(_ context.Context, _, _ string, _ metaV1.GetOptions) (base.ResourceItem, error) {
	return g.item, nil
}

var _ = Describe("Altinity CRDs 0.27.4 [envtest]", Ordered, ContinueOnFailure, func() {
	var c *envCluster

	BeforeAll(func() {
		c = startEnvCluster(filepath.Join("testdata", "crds"))
	})

	AfterAll(func() {
		c.stop()
	})

	It("AC15 down then out of period leaves the object as before", func() {
		ns := c.namespace()
		created := c.create(envCHI, ns, "s1", map[string]any{"team": "data"}, clusterSpec())

		success, failed, err := c.setState(envCHI, ns, envPeriod(common.PeriodTypeDown))
		Expect(err).ToNot(HaveOccurred())
		Expect(failed).To(BeEmpty())
		Expect(success).To(HaveLen(1))
		stop, found := envStop(c.get(envCHI, ns, "s1"))
		Expect(found).To(BeTrue())
		Expect(stop).To(Equal("1"))

		success, failed, err = c.setState(envCHI, ns, envNoaction())
		Expect(err).ToNot(HaveOccurred())
		Expect(failed).To(BeEmpty())
		Expect(success).To(HaveLen(1))

		after := c.get(envCHI, ns, "s1")
		_, found = envStop(after)
		Expect(found).To(BeFalse())
		Expect(envScalerKeys(after.GetAnnotations())).To(BeEmpty())
		Expect(after.Object["spec"]).To(Equal(created.Object["spec"]))
		Expect(after.GetLabels()).To(Equal(created.GetLabels()))
		Expect(after.GetAnnotations()).To(Equal(created.GetAnnotations()))
	})

	DescribeTable("AC16 writing \"1\" is accepted",
		func(k envKind) {
			ns := c.namespace()
			c.create(k, ns, "write-one", nil, map[string]any{})

			success, failed, err := c.setState(k, ns, envPeriod(common.PeriodTypeDown))

			Expect(err).ToNot(HaveOccurred())
			Expect(failed).To(BeEmpty())
			Expect(success).To(HaveLen(1))
			stop, found := envStop(c.get(k, ns, "write-one"))
			Expect(found).To(BeTrue())
			Expect(stop).To(Equal("1"))
		},
		Entry("AC16 CHI", envCHI),
		Entry("AC16 CHK", envCHK),
	)

	DescribeTable("AC16 restoring the original value is accepted",
		func(k envKind, orig string, want any) {
			ns := c.namespace()
			c.create(k, ns, "restore", map[string]any{envOrigKey: orig}, map[string]any{"stop": "1"})

			success, failed, err := c.setState(k, ns, envNoaction())

			Expect(err).ToNot(HaveOccurred())
			Expect(failed).To(BeEmpty())
			Expect(success).To(HaveLen(1))
			after := c.get(k, ns, "restore")
			stop, found := envStop(after)
			Expect(found).To(BeTrue())
			Expect(stop).To(Equal(want))
			Expect(envScalerKeys(after.GetAnnotations())).To(BeEmpty())
		},
		Entry("AC16 CHI string no", envCHI, `"no"`, "no"),
		Entry("AC16 CHI bool true", envCHI, `true`, true),
		Entry("AC16 CHI int 1", envCHI, `1`, int64(1)),
		Entry("AC16 CHI float 1.5", envCHI, `1.5`, 1.5),
		Entry("AC16 CHK string no", envCHK, `"no"`, "no"),
		Entry("AC16 CHK bool true", envCHK, `true`, true),
		Entry("AC16 CHK int 1", envCHK, `1`, int64(1)),
		Entry("AC16 CHK float 1.5", envCHK, `1.5`, 1.5),
	)

	Context("AC17 the object changes between read and patch", func() {
		processStale := func(ns string, stale *unstructured.Unstructured) ([]common.ScalerStatusSuccess, []common.ScalerStatusFailed, error) {
			item := &stopItem{obj: stale.DeepCopy(), read: stale.DeepCopy()}
			processor := base.NewProcessor(
				&staleLister{item: item},
				&staleGetter{item: item},
				&stopUpdater{client: c.dyn.Resource(envCHIGVR)},
				base.NewAltinityStopStrategy("clickhouseinstallation", &log.Logger, utils.NewAnnotationManager()),
				&utils.K8sResource{NsList: []string{ns}, Period: envPeriod(common.PeriodTypeDown)},
				&log.Logger,
			)
			success, failed, err := processor.ProcessResources(c.ctx)
			return success, failed, err
		}

		rawPatch := func(ns, name, patch string) {
			_, err := c.dyn.Resource(envCHIGVR).Namespace(ns).Patch(c.ctx, name, types.MergePatchType, []byte(patch), metaV1.PatchOptions{})
			Expect(err).ToNot(HaveOccurred())
		}

		It("AC17 a label change is retried and the patch lands", func() {
			ns := c.namespace()
			c.create(envCHI, ns, "race-labels", nil, clusterSpec())
			stale := c.get(envCHI, ns, "race-labels")
			rawPatch(ns, "race-labels", `{"metadata":{"labels":{"changed":"by-someone"}}}`)

			success, failed, err := processStale(ns, stale)
			Expect(err).ToNot(HaveOccurred())

			Expect(failed).To(BeEmpty())
			Expect(success).To(ConsistOf(common.ScalerStatusSuccess{Kind: "clickhouseinstallation", Name: "race-labels", Namespace: ns}))
			after := c.get(envCHI, ns, "race-labels")
			stop, found := envStop(after)
			Expect(found).To(BeTrue())
			Expect(stop).To(Equal("1"))
			Expect(after.GetLabels()).To(HaveKeyWithValue("changed", "by-someone"))
			Expect(after.GetAnnotations()).To(HaveKeyWithValue(envOrigKey, "null"))
		})

		It("AC17 a spec.stop change is not retried and is reported as a conflict", func() {
			ns := c.namespace()
			c.create(envCHI, ns, "race-stop", nil, clusterSpec())
			stale := c.get(envCHI, ns, "race-stop")
			rawPatch(ns, "race-stop", `{"spec":{"stop":"no"}}`)

			success, failed, err := processStale(ns, stale)
			Expect(err).To(HaveOccurred())

			Expect(success).To(BeEmpty())
			Expect(failed).To(HaveLen(1))
			Expect(failed[0].Name).To(Equal("race-stop"))
			Expect(failed[0].Reason).To(ContainSubstring("Operation cannot be fulfilled"))
			after := c.get(envCHI, ns, "race-stop")
			stop, found := envStop(after)
			Expect(found).To(BeTrue())
			Expect(stop).To(Equal("no"))
			Expect(envScalerKeys(after.GetAnnotations())).To(BeEmpty())
		})
	})
})

var _ = Describe("Altinity CHI CRD 0.27.0 string enum [envtest]", Ordered, ContinueOnFailure, func() {
	var c *envCluster

	BeforeAll(func() {
		c = startEnvCluster(filepath.Join("testdata", "crds-0.27.0"))
	})

	AfterAll(func() {
		c.stop()
	})

	It("AC16 accepts \"1\" then the restored \"no\"", func() {
		ns := c.namespace()
		c.create(envCHI, ns, "was-no", nil, map[string]any{"stop": "no"})

		success, failed, err := c.setState(envCHI, ns, envPeriod(common.PeriodTypeDown))
		Expect(err).ToNot(HaveOccurred())
		Expect(failed).To(BeEmpty())
		Expect(success).To(HaveLen(1))
		stop, _ := envStop(c.get(envCHI, ns, "was-no"))
		Expect(stop).To(Equal("1"))

		success, failed, err = c.setState(envCHI, ns, envNoaction())
		Expect(err).ToNot(HaveOccurred())
		Expect(failed).To(BeEmpty())
		Expect(success).To(HaveLen(1))
		stop, _ = envStop(c.get(envCHI, ns, "was-no"))
		Expect(stop).To(Equal("no"))
	})

	It("AC16 accepts \"0\"", func() {
		ns := c.namespace()
		c.create(envCHI, ns, "was-yes", nil, map[string]any{"stop": "yes"})

		success, failed, err := c.setState(envCHI, ns, envPeriod(common.PeriodTypeUp))

		Expect(err).ToNot(HaveOccurred())
		Expect(failed).To(BeEmpty())
		Expect(success).To(HaveLen(1))
		stop, _ := envStop(c.get(envCHI, ns, "was-yes"))
		Expect(stop).To(Equal("0"))
	})
})
