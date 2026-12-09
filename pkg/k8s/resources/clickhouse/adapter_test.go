package clickhouse

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/resources/base"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
)

const (
	adapterNs      = "test-ns"
	adapterName    = "chi-a"
	adapterOrigKey = "kubecloudscaler.cloud/original-value"
	adapterTypeKey = "kubecloudscaler.cloud/period-type"
)

var adapterCHIGVR = schema.GroupVersionResource{
	Group:    "clickhouse.altinity.com",
	Version:  "v1",
	Resource: "clickhouseinstallations",
}

var _ base.StopFieldItem = (*stopItem)(nil)

func adapterCHI(resourceVersion string, annotations map[string]any, spec map[string]any) *unstructured.Unstructured {
	metadata := map[string]any{
		"name":            adapterName,
		"namespace":       adapterNs,
		"resourceVersion": resourceVersion,
		"labels":          map[string]any{"app": "clickhouse"},
	}
	if annotations != nil {
		metadata["annotations"] = annotations
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "clickhouse.altinity.com/v1",
		"kind":       "ClickHouseInstallation",
		"metadata":   metadata,
		"spec":       spec,
	}}
}

func adapterSpec(stop ...any) map[string]any {
	spec := map[string]any{
		"configuration": map[string]any{
			"clusters": []any{map[string]any{"name": "c"}},
		},
	}
	if len(stop) == 1 {
		spec["stop"] = stop[0]
	}
	return spec
}

func newAdapterClient(objs ...runtime.Object) *dynamicfake.FakeDynamicClient {
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{adapterCHIGVR: "ClickHouseInstallationList"},
		objs...,
	)
}

func decodePatch(t *testing.T, patch []byte) map[string]any {
	t.Helper()
	out := map[string]any{}
	require.NoError(t, json.Unmarshal(patch, &out))
	return out
}

func patchActions(actions []k8stesting.Action) []k8stesting.PatchActionImpl {
	var out []k8stesting.PatchActionImpl
	for _, a := range actions {
		if p, ok := a.(k8stesting.PatchActionImpl); ok {
			out = append(out, p)
		}
	}
	return out
}

func verbs(actions []k8stesting.Action) []string {
	out := make([]string, 0, len(actions))
	for _, a := range actions {
		out = append(out, a.GetVerb())
	}
	return out
}

func TestBuildStopPatch_AC14_ChangedStopAndAddedAnnotation(t *testing.T) {
	read := adapterCHI("7", nil, adapterSpec())
	cur := read.DeepCopy()
	cur.SetAnnotations(map[string]string{"k": "v"})
	require.NoError(t, unstructured.SetNestedField(cur.Object, "1", "spec", "stop"))

	patch, err := buildStopPatch(read, cur)

	require.NoError(t, err)
	assert.JSONEq(t, `{"metadata":{"annotations":{"k":"v"},"resourceVersion":"7"},"spec":{"stop":"1"}}`, string(patch))
}

func TestBuildStopPatch_AC14_RemovedAnnotationAndStopSentAsNull(t *testing.T) {
	read := adapterCHI("7", map[string]any{"team": "data", adapterOrigKey: "null"}, adapterSpec("1"))
	cur := read.DeepCopy()
	cur.SetAnnotations(map[string]string{"team": "data"})
	unstructured.RemoveNestedField(cur.Object, "spec", "stop")

	patch, err := buildStopPatch(read, cur)

	require.NoError(t, err)
	assert.JSONEq(t,
		`{"metadata":{"annotations":{"kubecloudscaler.cloud/original-value":null},"resourceVersion":"7"},"spec":{"stop":null}}`,
		string(patch))
}

func TestBuildStopPatch_AC14_RestoredValueKeepsItsJSONType(t *testing.T) {
	tests := []struct {
		name     string
		restored any
		want     string
	}{
		{name: "AC10 bool", restored: true, want: `true`},
		{name: "AC13 int64", restored: int64(1), want: `1`},
		{name: "AC9 string", restored: "no", want: `"no"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			read := adapterCHI("7", map[string]any{"team": "data"}, adapterSpec("1"))
			cur := read.DeepCopy()
			require.NoError(t, unstructured.SetNestedField(cur.Object, tt.restored, "spec", "stop"))

			patch, err := buildStopPatch(read, cur)

			require.NoError(t, err)
			assert.JSONEq(t, `{"metadata":{"resourceVersion":"7"},"spec":{"stop":`+tt.want+`}}`, string(patch))
		})
	}
}

func TestBuildStopPatch_AC14_NoChangeReturnsNil(t *testing.T) {
	read := adapterCHI("7", map[string]any{"team": "data"}, adapterSpec("no"))

	patch, err := buildStopPatch(read, read.DeepCopy())

	require.NoError(t, err)
	assert.Nil(t, patch)
}

func TestBuildStopPatch_AC14_NeverCarriesLabelsOrConfiguration(t *testing.T) {
	read := adapterCHI("7", map[string]any{"team": "data"}, adapterSpec())
	cur := read.DeepCopy()
	cur.SetAnnotations(map[string]string{"team": "data", adapterOrigKey: "null", adapterTypeKey: "down"})
	require.NoError(t, unstructured.SetNestedField(cur.Object, "1", "spec", "stop"))

	patch, err := buildStopPatch(read, cur)
	require.NoError(t, err)

	decoded := decodePatch(t, patch)
	assert.ElementsMatch(t, []string{"metadata", "spec"}, keysOf(decoded))
	metadata, ok := decoded["metadata"].(map[string]any)
	require.True(t, ok)
	assert.ElementsMatch(t, []string{"annotations", "resourceVersion"}, keysOf(metadata))
	assert.NotContains(t, metadata, "labels")
	annotations, ok := metadata["annotations"].(map[string]any)
	require.True(t, ok)
	assert.ElementsMatch(t, []string{adapterOrigKey, adapterTypeKey}, keysOf(annotations))
	spec, ok := decoded["spec"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, map[string]any{"stop": "1"}, spec)
	assert.NotContains(t, spec, "configuration")
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func downItem(read *unstructured.Unstructured) *stopItem {
	cur := read.DeepCopy()
	annotations := cur.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[adapterOrigKey] = "null"
	annotations[adapterTypeKey] = "down"
	cur.SetAnnotations(annotations)
	_ = unstructured.SetNestedField(cur.Object, "1", "spec", "stop")
	return &stopItem{obj: cur, read: read}
}

func updateOpts() metaV1.UpdateOptions {
	return metaV1.UpdateOptions{FieldManager: utils.FieldManager}
}

func TestStopUpdater_AC14_NilPatchMakesNoClientAction(t *testing.T) {
	live := adapterCHI("7", map[string]any{"team": "data"}, adapterSpec("no"))
	dyn := newAdapterClient(live.DeepCopy())
	updater := &stopUpdater{client: dyn.Resource(adapterCHIGVR)}

	_, err := updater.Update(context.Background(), adapterNs, &stopItem{obj: live.DeepCopy(), read: live.DeepCopy()}, updateOpts())

	require.NoError(t, err)
	assert.Empty(t, dyn.Actions())
}

func TestStopUpdater_AC14_OneMergePatchWithFieldManager(t *testing.T) {
	read := adapterCHI("7", map[string]any{"team": "data"}, adapterSpec())
	dyn := newAdapterClient(read.DeepCopy())
	updater := &stopUpdater{client: dyn.Resource(adapterCHIGVR)}
	item := downItem(read.DeepCopy())

	_, err := updater.Update(context.Background(), adapterNs, item, updateOpts())
	require.NoError(t, err)

	actions := dyn.Actions()
	require.Len(t, actions, 1)
	patches := patchActions(actions)
	require.Len(t, patches, 1)
	p := patches[0]
	assert.Equal(t, adapterCHIGVR, p.GetResource())
	assert.Equal(t, adapterNs, p.GetNamespace())
	assert.Equal(t, adapterName, p.GetName())
	assert.Equal(t, types.MergePatchType, p.GetPatchType())
	assert.Equal(t, utils.FieldManager, p.PatchOptions.FieldManager)
	assert.JSONEq(t,
		`{"metadata":{"annotations":{"kubecloudscaler.cloud/original-value":"null","kubecloudscaler.cloud/period-type":"down"},`+
			`"resourceVersion":"7"},"spec":{"stop":"1"}}`,
		string(p.GetPatch()))

	live, err := dyn.Resource(adapterCHIGVR).Namespace(adapterNs).Get(context.Background(), adapterName, metaV1.GetOptions{})
	require.NoError(t, err)
	stop, found, err := unstructured.NestedFieldNoCopy(live.Object, "spec", "stop")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "1", stop)
	assert.Equal(t, map[string]string{"app": "clickhouse"}, live.GetLabels())
}

func conflictOnPatch(dyn *dynamicfake.FakeDynamicClient, times int) {
	calls := 0
	dyn.PrependReactor("patch", "clickhouseinstallations", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		calls++
		if calls <= times {
			return true, nil, apierrors.NewConflict(adapterCHIGVR.GroupResource(), adapterName, errors.New("object was modified"))
		}
		return false, nil, nil
	})
}

func TestStopUpdater_AC17_ConflictOnOtherFieldRetriesWithFreshResourceVersion(t *testing.T) {
	read := adapterCHI("7", map[string]any{"team": "data"}, adapterSpec())
	fresh := read.DeepCopy()
	fresh.SetResourceVersion("8")
	fresh.SetLabels(map[string]string{"app": "clickhouse", "changed": "by-someone"})
	dyn := newAdapterClient(fresh)
	conflictOnPatch(dyn, 1)
	updater := &stopUpdater{client: dyn.Resource(adapterCHIGVR)}

	_, err := updater.Update(context.Background(), adapterNs, downItem(read.DeepCopy()), updateOpts())
	require.NoError(t, err)

	assert.Equal(t, []string{"patch", "get", "patch"}, verbs(dyn.Actions()))
	patches := patchActions(dyn.Actions())
	require.Len(t, patches, 2)
	first := decodePatch(t, patches[0].GetPatch())
	second := decodePatch(t, patches[1].GetPatch())
	assert.Equal(t, "7", first["metadata"].(map[string]any)["resourceVersion"])
	assert.Equal(t, "8", second["metadata"].(map[string]any)["resourceVersion"])
	assert.Equal(t, first["spec"], second["spec"])
	assert.Equal(t, first["metadata"].(map[string]any)["annotations"], second["metadata"].(map[string]any)["annotations"])
	assert.Equal(t, types.MergePatchType, patches[1].GetPatchType())
	assert.Equal(t, utils.FieldManager, patches[1].PatchOptions.FieldManager)

	live, err := dyn.Resource(adapterCHIGVR).Namespace(adapterNs).Get(context.Background(), adapterName, metaV1.GetOptions{})
	require.NoError(t, err)
	stop, _, _ := unstructured.NestedFieldNoCopy(live.Object, "spec", "stop")
	assert.Equal(t, "1", stop)
	assert.Equal(t, "by-someone", live.GetLabels()["changed"])
}

func TestStopUpdater_AC17_PersistentConflictStopsAfterThreeAttempts(t *testing.T) {
	read := adapterCHI("7", map[string]any{"team": "data"}, adapterSpec())
	fresh := read.DeepCopy()
	fresh.SetResourceVersion("8")
	dyn := newAdapterClient(fresh)
	conflictOnPatch(dyn, 100)
	updater := &stopUpdater{client: dyn.Resource(adapterCHIGVR)}

	_, err := updater.Update(context.Background(), adapterNs, downItem(read.DeepCopy()), updateOpts())

	require.Error(t, err)
	assert.True(t, apierrors.IsConflict(err), "expected a conflict error, got: %v", err)
	assert.Len(t, patchActions(dyn.Actions()), 3)
}

func TestStopUpdater_AC17_ConflictOnManagedFieldsIsNotRetried(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*unstructured.Unstructured)
	}{
		{
			name: "AC17 spec.stop changed",
			mutate: func(u *unstructured.Unstructured) {
				_ = unstructured.SetNestedField(u.Object, "no", "spec", "stop")
			},
		},
		{
			name: "AC17 scaler annotation changed",
			mutate: func(u *unstructured.Unstructured) {
				u.SetAnnotations(map[string]string{"team": "data", adapterOrigKey: `"no"`})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			read := adapterCHI("7", map[string]any{"team": "data"}, adapterSpec())
			fresh := read.DeepCopy()
			fresh.SetResourceVersion("8")
			tt.mutate(fresh)
			dyn := newAdapterClient(fresh.DeepCopy())
			conflictOnPatch(dyn, 1)
			updater := &stopUpdater{client: dyn.Resource(adapterCHIGVR)}

			_, err := updater.Update(context.Background(), adapterNs, downItem(read.DeepCopy()), updateOpts())

			require.Error(t, err)
			assert.True(t, apierrors.IsConflict(err), "expected a conflict error, got: %v", err)
			assert.Len(t, patchActions(dyn.Actions()), 1)

			live, err := dyn.Resource(adapterCHIGVR).Namespace(adapterNs).Get(context.Background(), adapterName, metaV1.GetOptions{})
			require.NoError(t, err)
			assert.Equal(t, fresh.Object["spec"], live.Object["spec"])
			assert.Equal(t, fresh.GetAnnotations(), live.GetAnnotations())
		})
	}
}

func TestStopItem_RemoveStopKeepsSpec(t *testing.T) {
	obj := adapterCHI("7", nil, map[string]any{"stop": "1"})
	item := &stopItem{obj: obj}

	item.RemoveStop()

	_, found := item.Stop()
	assert.False(t, found)
	spec, found, err := unstructured.NestedMap(obj.Object, "spec")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Empty(t, spec)
}

func TestStopItem_StopReadsRawValue(t *testing.T) {
	tests := []struct {
		name  string
		spec  map[string]any
		want  any
		found bool
	}{
		{name: "S1 absent", spec: map[string]any{}, want: nil, found: false},
		{name: "S3 string", spec: map[string]any{"stop": "Yes"}, want: "Yes", found: true},
		{name: "S6 bool", spec: map[string]any{"stop": true}, want: true, found: true},
		{name: "S7 int64", spec: map[string]any{"stop": int64(-1)}, want: int64(-1), found: true},
		{name: "S8 float", spec: map[string]any{"stop": 1.5}, want: 1.5, found: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			item := &stopItem{obj: adapterCHI("7", nil, tt.spec)}

			got, found := item.Stop()

			assert.Equal(t, tt.found, found)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestStopItem_SetStopAndMetadata(t *testing.T) {
	item := &stopItem{obj: adapterCHI("7", map[string]any{"team": "data"}, map[string]any{})}

	item.SetStop("0")
	item.SetAnnotations(map[string]string{"team": "data", adapterTypeKey: "up"})

	got, found := item.Stop()
	assert.True(t, found)
	assert.Equal(t, "0", got)
	assert.Equal(t, adapterName, item.GetName())
	assert.Equal(t, adapterNs, item.GetNamespace())
	assert.Equal(t, map[string]string{"team": "data", adapterTypeKey: "up"}, item.GetAnnotations())
}

func TestStopUpdater_AC17_ReReadFailureIsReturnedWithoutRetry(t *testing.T) {
	read := adapterCHI("7", map[string]any{"team": "data"}, adapterSpec())
	dyn := newAdapterClient(read.DeepCopy())
	conflictOnPatch(dyn, 100)
	dyn.PrependReactor("get", "clickhouseinstallations", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewNotFound(adapterCHIGVR.GroupResource(), adapterName)
	})
	updater := &stopUpdater{client: dyn.Resource(adapterCHIGVR)}

	_, err := updater.Update(context.Background(), adapterNs, downItem(read.DeepCopy()), updateOpts())

	require.Error(t, err)
	assert.True(t, apierrors.IsNotFound(err), "expected a NotFound error, got: %v", err)
	assert.Equal(t, []string{"patch", "get"}, verbs(dyn.Actions()))
}

func TestStopUpdater_AC17_StopPresenceChangeIsNotRetried(t *testing.T) {
	tests := []struct {
		name      string
		readStop  []any
		freshStop []any
		item      func(read *unstructured.Unstructured) *stopItem
	}{
		{
			name:      "AC17 spec.stop added on the fresh object",
			readStop:  nil,
			freshStop: []any{"1"},
			item:      downItem,
		},
		{
			name:      "AC17 spec.stop removed on the fresh object",
			readStop:  []any{"1"},
			freshStop: nil,
			item: func(read *unstructured.Unstructured) *stopItem {
				cur := read.DeepCopy()
				unstructured.RemoveNestedField(cur.Object, "spec", "stop")
				return &stopItem{obj: cur, read: read}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			read := adapterCHI("7", map[string]any{"team": "data"}, adapterSpec(tt.readStop...))
			fresh := adapterCHI("8", map[string]any{"team": "data"}, adapterSpec(tt.freshStop...))
			dyn := newAdapterClient(fresh.DeepCopy())
			conflictOnPatch(dyn, 1)
			updater := &stopUpdater{client: dyn.Resource(adapterCHIGVR)}

			_, err := updater.Update(context.Background(), adapterNs, tt.item(read.DeepCopy()), updateOpts())

			require.Error(t, err)
			assert.True(t, apierrors.IsConflict(err), "expected a conflict error, got: %v", err)
			assert.Equal(t, []string{"patch", "get"}, verbs(dyn.Actions()))
			assert.Len(t, patchActions(dyn.Actions()), 1)
		})
	}
}

func TestStopUpdater_AC17_ConflictOnNonScalerAnnotationRetriesWithoutIt(t *testing.T) {
	read := adapterCHI("7", map[string]any{"team": "data"}, adapterSpec())
	fresh := adapterCHI("8", map[string]any{"team": "platform"}, adapterSpec())
	dyn := newAdapterClient(fresh.DeepCopy())
	conflictOnPatch(dyn, 1)
	updater := &stopUpdater{client: dyn.Resource(adapterCHIGVR)}

	_, err := updater.Update(context.Background(), adapterNs, downItem(read.DeepCopy()), updateOpts())
	require.NoError(t, err)

	assert.Equal(t, []string{"patch", "get", "patch"}, verbs(dyn.Actions()))
	patches := patchActions(dyn.Actions())
	require.Len(t, patches, 2)
	second := decodePatch(t, patches[1].GetPatch())
	metadata, ok := second["metadata"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "8", metadata["resourceVersion"])
	annotations, ok := metadata["annotations"].(map[string]any)
	require.True(t, ok)
	assert.NotContains(t, annotations, "team")
	assert.ElementsMatch(t, []string{adapterOrigKey, adapterTypeKey}, keysOf(annotations))

	live, err := dyn.Resource(adapterCHIGVR).Namespace(adapterNs).Get(context.Background(), adapterName, metaV1.GetOptions{})
	require.NoError(t, err)
	stop, _, _ := unstructured.NestedFieldNoCopy(live.Object, "spec", "stop")
	assert.Equal(t, "1", stop)
	assert.Equal(t, "platform", live.GetAnnotations()["team"])
}
