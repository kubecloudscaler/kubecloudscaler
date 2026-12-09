package clickhouse_test

import (
	"context"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rs/zerolog/log"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	internalUtils "github.com/kubecloudscaler/kubecloudscaler/internal/utils"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/resources/clickhouse"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

const (
	testNs          = "test-ns"
	origKey         = "kubecloudscaler.cloud/original-value"
	periodTypeKey   = "kubecloudscaler.cloud/period-type"
	scalerKeyPrefix = "kubecloudscaler.cloud/"
	chiKindLabel    = "clickhouseinstallation"
	chkKindLabel    = "clickhousekeeperinstallation"
)

var (
	chiGVR = schema.GroupVersionResource{Group: "clickhouse.altinity.com", Version: "v1", Resource: "clickhouseinstallations"}
	chkGVR = schema.GroupVersionResource{
		Group:    "clickhouse-keeper.altinity.com",
		Version:  "v1",
		Resource: "clickhousekeeperinstallations",
	}
)

type constructor func(context.Context, *utils.Config) (*clickhouse.Clickhouse, error)

func newAltinityObject(
	gvr schema.GroupVersionResource, name string, annotations map[string]any, spec map[string]any,
) *unstructured.Unstructured {
	kind := "ClickHouseInstallation"
	if gvr == chkGVR {
		kind = "ClickHouseKeeperInstallation"
	}
	metadata := map[string]any{
		"name":            name,
		"namespace":       testNs,
		"resourceVersion": "7",
	}
	if annotations != nil {
		metadata["annotations"] = annotations
	}
	if spec == nil {
		spec = map[string]any{}
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": gvr.Group + "/" + gvr.Version,
		"kind":       kind,
		"metadata":   metadata,
		"spec":       spec,
	}}
}

func fixedPeriod(periodType common.PeriodType, shift time.Duration) *periodPkg.Period {
	return &periodPkg.Period{
		Type:      periodType,
		IsActive:  true,
		StartTime: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).Add(shift),
		EndTime:   time.Date(2024, 1, 1, 8, 0, 0, 0, time.UTC).Add(shift),
		Spec:      &common.RecurringPeriod{Timezone: ptr.To("UTC")},
	}
}

func forceRestorePeriod() *periodPkg.Period {
	p, err := internalUtils.SetActivePeriod(&log.Logger, nil, &common.ScalerStatus{}, true)
	Expect(err).ToNot(HaveOccurred())
	return p
}

func scalerKeys(annotations map[string]string) []string {
	var keys []string
	for k := range annotations {
		if strings.HasPrefix(k, scalerKeyPrefix) {
			keys = append(keys, k)
		}
	}
	return keys
}

func countVerb(actions []k8stesting.Action, verb string) int {
	n := 0
	for _, a := range actions {
		if a.GetVerb() == verb {
			n++
		}
	}
	return n
}

var _ = Describe("Clickhouse", func() {
	var (
		ctx       context.Context
		dynClient *dynamicfake.FakeDynamicClient
	)

	setupClient := func(objs ...runtime.Object) {
		dynClient = dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
			runtime.NewScheme(),
			map[schema.GroupVersionResource]string{
				chiGVR: "ClickHouseInstallationList",
				chkGVR: "ClickHouseKeeperInstallationList",
			},
			objs...,
		)
	}

	run := func(build constructor, p *periodPkg.Period) ([]common.ScalerStatusSuccess, []common.ScalerStatusFailed, error) {
		manager, err := build(ctx, &utils.Config{
			Client:        k8sfake.NewSimpleClientset(),
			DynamicClient: dynClient,
			Namespaces:    []string{testNs},
			Period:        p,
		})
		Expect(err).ToNot(HaveOccurred())
		Expect(manager).ToNot(BeNil())
		return manager.SetState(ctx)
	}

	get := func(gvr schema.GroupVersionResource, name string) *unstructured.Unstructured {
		obj, err := dynClient.Resource(gvr).Namespace(testNs).Get(ctx, name, metaV1.GetOptions{})
		Expect(err).ToNot(HaveOccurred())
		return obj
	}

	stopOf := func(obj *unstructured.Unstructured) (any, bool) {
		v, found, err := unstructured.NestedFieldNoCopy(obj.Object, "spec", "stop")
		Expect(err).ToNot(HaveOccurred())
		return v, found
	}

	BeforeEach(func() {
		ctx = log.Logger.WithContext(context.Background())
	})

	Context("SetState down on two CHIs, one with a corrupted orig (AC1, AC12)", func() {
		It("patches the valid CHI and reports the corrupted one as a failure", func() {
			setupClient(
				newAltinityObject(chiGVR, "good", map[string]any{"team": "data"}, nil),
				newAltinityObject(chiGVR, "bad", map[string]any{origKey: "abc"}, map[string]any{"stop": "1"}),
			)

			success, failed, err := run(clickhouse.NewInstallations, fixedPeriod(common.PeriodTypeDown, 0))

			Expect(err).ToNot(HaveOccurred())
			Expect(success).To(ConsistOf(common.ScalerStatusSuccess{Kind: chiKindLabel, Name: "good"}))
			Expect(failed).To(HaveLen(1))
			Expect(failed[0].Kind).To(Equal(chiKindLabel))
			Expect(failed[0].Name).To(Equal("bad"))
			Expect(failed[0].Reason).To(ContainSubstring("original-value"))

			good := get(chiGVR, "good")
			stop, found := stopOf(good)
			Expect(found).To(BeTrue())
			Expect(stop).To(Equal("1"))
			Expect(good.GetAnnotations()).To(HaveKeyWithValue(origKey, "null"))
			Expect(good.GetAnnotations()).To(HaveKeyWithValue(periodTypeKey, "down"))
			Expect(good.GetAnnotations()).To(HaveKeyWithValue("team", "data"))

			bad := get(chiGVR, "bad")
			Expect(bad.GetAnnotations()).To(Equal(map[string]string{origKey: "abc"}))
			stop, _ = stopOf(bad)
			Expect(stop).To(Equal("1"))

			for _, a := range dynClient.Actions() {
				if p, ok := a.(k8stesting.PatchActionImpl); ok {
					Expect(p.GetName()).To(Equal("good"))
				}
			}
		})
	})

	DescribeTable("AC3 a held CHI gets no write on a later reconcile",
		func(second *periodPkg.Period) {
			setupClient(newAltinityObject(chiGVR, "held", nil, nil))

			success, failed, err := run(clickhouse.NewInstallations, fixedPeriod(common.PeriodTypeDown, 0))
			Expect(err).ToNot(HaveOccurred())
			Expect(failed).To(BeEmpty())
			Expect(success).To(HaveLen(1))
			before := get(chiGVR, "held").GetAnnotations()

			dynClient.ClearActions()
			success, failed, err = run(clickhouse.NewInstallations, second)

			Expect(err).ToNot(HaveOccurred())
			Expect(success).To(BeEmpty())
			Expect(failed).To(BeEmpty())
			Expect(countVerb(dynClient.Actions(), "patch")).To(BeZero())
			Expect(countVerb(dynClient.Actions(), "update")).To(BeZero())
			Expect(get(chiGVR, "held").GetAnnotations()).To(Equal(before))
		},
		Entry("AC3 same period", fixedPeriod(common.PeriodTypeDown, 0)),
		Entry("AC3 next day", fixedPeriod(common.PeriodTypeDown, 24*time.Hour)),
	)

	Context("AC22 down, then the forced restore period of a deleted scaler", func() {
		It("ends with no spec.stop and no scaler annotation, as in AC8", func() {
			setupClient(newAltinityObject(chiGVR, "restored", map[string]any{"team": "data"},
				map[string]any{"configuration": map[string]any{"clusters": []any{map[string]any{"name": "c"}}}}))

			_, failed, err := run(clickhouse.NewInstallations, fixedPeriod(common.PeriodTypeDown, 0))
			Expect(err).ToNot(HaveOccurred())
			Expect(failed).To(BeEmpty())
			_, found := stopOf(get(chiGVR, "restored"))
			Expect(found).To(BeTrue())

			success, failed, err := run(clickhouse.NewInstallations, forceRestorePeriod())

			Expect(err).ToNot(HaveOccurred())
			Expect(failed).To(BeEmpty())
			Expect(success).To(ConsistOf(common.ScalerStatusSuccess{Kind: chiKindLabel, Name: "restored"}))
			obj := get(chiGVR, "restored")
			_, found = stopOf(obj)
			Expect(found).To(BeFalse())
			Expect(scalerKeys(obj.GetAnnotations())).To(BeEmpty())
			Expect(obj.GetAnnotations()).To(HaveKeyWithValue("team", "data"))
			Expect(obj.Object["spec"]).To(Equal(map[string]any{
				"configuration": map[string]any{"clusters": []any{map[string]any{"name": "c"}}},
			}))
		})
	})

	Context("AC18 constructors target their own GVR", func() {
		It("the keeper constructor patches clickhousekeeperinstallations only", func() {
			setupClient(
				newAltinityObject(chkGVR, "same-name", nil, nil),
				newAltinityObject(chiGVR, "same-name", nil, nil),
			)

			success, failed, err := run(clickhouse.NewKeeperInstallations, fixedPeriod(common.PeriodTypeDown, 0))

			Expect(err).ToNot(HaveOccurred())
			Expect(failed).To(BeEmpty())
			Expect(success).To(ConsistOf(common.ScalerStatusSuccess{Kind: chkKindLabel, Name: "same-name"}))
			for _, a := range dynClient.Actions() {
				Expect(a.GetResource()).To(Equal(chkGVR))
			}
			stop, found := stopOf(get(chkGVR, "same-name"))
			Expect(found).To(BeTrue())
			Expect(stop).To(Equal("1"))
			_, found = stopOf(get(chiGVR, "same-name"))
			Expect(found).To(BeFalse())
		})

		It("the installations constructor patches clickhouseinstallations only", func() {
			setupClient(
				newAltinityObject(chkGVR, "same-name", nil, nil),
				newAltinityObject(chiGVR, "same-name", nil, nil),
			)

			success, failed, err := run(clickhouse.NewInstallations, fixedPeriod(common.PeriodTypeDown, 0))

			Expect(err).ToNot(HaveOccurred())
			Expect(failed).To(BeEmpty())
			Expect(success).To(ConsistOf(common.ScalerStatusSuccess{Kind: chiKindLabel, Name: "same-name"}))
			for _, a := range dynClient.Actions() {
				Expect(a.GetResource()).To(Equal(chiGVR))
			}
			_, found := stopOf(get(chkGVR, "same-name"))
			Expect(found).To(BeFalse())
		})
	})

	Context("AC20 the CRD is not installed", func() {
		It("returns an error from SetState", func() {
			setupClient()
			dynClient.PrependReactor("list", "clickhouseinstallations", func(_ k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, apierrors.NewNotFound(chiGVR.GroupResource(), "")
			})

			success, failed, err := run(clickhouse.NewInstallations, fixedPeriod(common.PeriodTypeDown, 0))

			Expect(err).To(HaveOccurred())
			Expect(success).To(BeEmpty())
			Expect(failed).To(BeEmpty())
		})
	})
})
