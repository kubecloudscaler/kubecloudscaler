package service

import (
	"context"
	"errors"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/flow/service/testutil"
)

func flowOwnerReference(flow *kubecloudscalerv1alpha3.Flow) metav1.OwnerReference {
	return metav1.OwnerReference{
		APIVersion: "kubecloudscaler.cloud/v1alpha3",
		Kind:       "Flow",
		Name:       flow.Name,
		UID:        flow.UID,
		Controller: ptr.To(true),
	}
}

func TestDeleteOrphanedChildrenRequiresOwnershipAndSeparatesKinds(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, kubecloudscalerv1alpha3.AddToScheme(scheme))
	flow := &kubecloudscalerv1alpha3.Flow{
		ObjectMeta: metav1.ObjectMeta{Name: "flow-a", UID: "uid-flow-a"},
		Spec: kubecloudscalerv1alpha3.FlowSpec{Resources: kubecloudscalerv1alpha3.Resources{
			K8s: []kubecloudscalerv1alpha3.K8sResource{{Name: "keep"}},
			Gcp: []kubecloudscalerv1alpha3.GcpResource{{Name: "shared"}},
		}},
	}
	owner := flowOwnerReference(flow)
	foreignOwner := owner
	foreignOwner.UID = "uid-other"

	ownedKeep := &kubecloudscalerv1alpha3.K8s{ObjectMeta: metav1.ObjectMeta{
		Name: "flow-a-keep", Labels: map[string]string{"flow": "flow-a", "resource": "keep"}, OwnerReferences: []metav1.OwnerReference{owner},
	}}
	ownedOrphan := &kubecloudscalerv1alpha3.K8s{ObjectMeta: metav1.ObjectMeta{
		Name: "flow-a-gone", Labels: map[string]string{"flow": "flow-a", "resource": "gone"}, OwnerReferences: []metav1.OwnerReference{owner},
	}}
	unowned := &kubecloudscalerv1alpha3.K8s{ObjectMeta: metav1.ObjectMeta{
		Name: "unowned", Labels: map[string]string{"flow": "flow-a", "resource": "gone"},
	}}
	foreign := &kubecloudscalerv1alpha3.K8s{ObjectMeta: metav1.ObjectMeta{
		Name:            "foreign",
		Labels:          map[string]string{"flow": "flow-a", "resource": "gone"},
		OwnerReferences: []metav1.OwnerReference{foreignOwner},
	}}
	oldKind := &kubecloudscalerv1alpha3.K8s{ObjectMeta: metav1.ObjectMeta{
		Name:            "flow-a-shared",
		Labels:          map[string]string{"flow": "flow-a", "resource": "shared"},
		OwnerReferences: []metav1.OwnerReference{owner},
	}}
	currentKind := &kubecloudscalerv1alpha3.Gcp{ObjectMeta: metav1.ObjectMeta{
		Name:            "flow-a-shared",
		Labels:          map[string]string{"flow": "flow-a", "resource": "shared"},
		OwnerReferences: []metav1.OwnerReference{owner},
	}}

	client := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ownedKeep, ownedOrphan, unowned, foreign, oldKind, currentKind).Build()
	logger := zerolog.Nop()
	svc := NewResourceCreatorService(client, scheme, &logger)
	require.NoError(t, svc.DeleteOrphanedChildren(context.Background(), flow))

	for _, name := range []string{"flow-a-keep", "unowned", "foreign"} {
		assert.NoError(t, client.Get(context.Background(), types.NamespacedName{Name: name}, &kubecloudscalerv1alpha3.K8s{}), name)
	}
	assert.True(t, apierrors.IsNotFound(client.Get(
		context.Background(), types.NamespacedName{Name: "flow-a-gone"}, &kubecloudscalerv1alpha3.K8s{},
	)))
	assert.True(t, apierrors.IsNotFound(client.Get(
		context.Background(), types.NamespacedName{Name: "flow-a-shared"}, &kubecloudscalerv1alpha3.K8s{},
	)))
	assert.NoError(t, client.Get(context.Background(), types.NamespacedName{Name: "flow-a-shared"}, &kubecloudscalerv1alpha3.Gcp{}))
}

type deleteOptionsRecorder struct {
	client.Client
	options []client.DeleteOptions
}

func (r *deleteOptionsRecorder) Delete(
	ctx context.Context,
	obj client.Object,
	opts ...client.DeleteOption,
) error {
	var options client.DeleteOptions
	for _, opt := range opts {
		opt.ApplyToDelete(&options)
	}
	r.options = append(r.options, options)
	return r.Client.Delete(ctx, obj, opts...)
}

func TestDeleteOrphanedChildrenUsesUIDPreconditions(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, kubecloudscalerv1alpha3.AddToScheme(scheme))
	flow := &kubecloudscalerv1alpha3.Flow{ObjectMeta: metav1.ObjectMeta{Name: "flow-a", UID: "uid-flow-a"}}
	child := &kubecloudscalerv1alpha3.K8s{ObjectMeta: metav1.ObjectMeta{
		Name: "child", UID: "child-uid", Labels: map[string]string{"flow": "flow-a", "resource": "gone"},
		OwnerReferences: []metav1.OwnerReference{flowOwnerReference(flow)},
	}}
	recorder := &deleteOptionsRecorder{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(child).Build()}
	logger := zerolog.Nop()
	svc := NewResourceCreatorService(recorder, scheme, &logger)

	require.NoError(t, svc.DeleteOrphanedChildren(context.Background(), flow))
	require.Len(t, recorder.options, 1)
	require.NotNil(t, recorder.options[0].Preconditions)
	require.NotNil(t, recorder.options[0].Preconditions.UID)
	assert.Equal(t, types.UID("child-uid"), *recorder.options[0].Preconditions.UID)
}

type replacementRaceClient struct {
	client.Client
	replacement *kubecloudscalerv1alpha3.K8s
	replaced    bool
}

func (c *replacementRaceClient) Delete(
	ctx context.Context,
	obj client.Object,
	opts ...client.DeleteOption,
) error {
	if !c.replaced && obj.GetName() == c.replacement.GetName() {
		if err := c.Client.Delete(ctx, obj); err != nil {
			return err
		}
		//nolint:staticcheck // Explicitly call the embedded client, not this Delete method.
		if err := c.Client.Create(ctx, c.replacement); err != nil {
			return err
		}
		c.replaced = true
	}

	var options client.DeleteOptions
	for _, opt := range opts {
		opt.ApplyToDelete(&options)
	}
	if options.Preconditions != nil {
		current := &kubecloudscalerv1alpha3.K8s{}
		//nolint:staticcheck // Explicitly call the embedded client for the precondition check.
		if err := c.Client.Get(ctx, client.ObjectKeyFromObject(obj), current); err != nil {
			return err
		}
		if options.Preconditions.UID != nil && current.UID != *options.Preconditions.UID {
			return apierrors.NewConflict(
				kubecloudscalerv1alpha3.GroupVersion.WithResource("k8s").GroupResource(),
				obj.GetName(),
				errors.New("UID precondition failed"),
			)
		}
		if options.Preconditions.ResourceVersion != nil && current.ResourceVersion != *options.Preconditions.ResourceVersion {
			return apierrors.NewConflict(
				kubecloudscalerv1alpha3.GroupVersion.WithResource("k8s").GroupResource(),
				obj.GetName(),
				errors.New("resource version precondition failed"),
			)
		}
	}
	return c.Client.Delete(ctx, obj, opts...)
}

func TestDeleteOrphanedChildrenDoesNotDeleteReplacement(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, kubecloudscalerv1alpha3.AddToScheme(scheme))
	flow := &kubecloudscalerv1alpha3.Flow{ObjectMeta: metav1.ObjectMeta{Name: "flow-a", UID: "uid-flow-a"}}
	child := &kubecloudscalerv1alpha3.K8s{ObjectMeta: metav1.ObjectMeta{
		Name: "child", UID: "old-uid", ResourceVersion: "1",
		Labels:          map[string]string{"flow": "flow-a", "resource": "gone"},
		OwnerReferences: []metav1.OwnerReference{flowOwnerReference(flow)},
	}}
	replacement := &kubecloudscalerv1alpha3.K8s{ObjectMeta: metav1.ObjectMeta{
		Name: "child", UID: "replacement-uid",
		Labels: map[string]string{"flow": "flow-a", "resource": "gone"},
	}}
	base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(child).Build()
	raceClient := &replacementRaceClient{Client: base, replacement: replacement}
	logger := zerolog.Nop()
	svc := NewResourceCreatorService(raceClient, scheme, &logger)

	err := svc.DeleteOrphanedChildren(context.Background(), flow)
	require.Error(t, err)
	assert.True(t, raceClient.replaced)
	current := &kubecloudscalerv1alpha3.K8s{}
	require.NoError(t, base.Get(context.Background(), types.NamespacedName{Name: "child"}, current))
	assert.Equal(t, types.UID("replacement-uid"), current.UID)
	assert.Empty(t, current.OwnerReferences)
}

func TestCreateOrUpdateRejectsMissingOwner(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, kubecloudscalerv1alpha3.AddToScheme(scheme))
	flow := &kubecloudscalerv1alpha3.Flow{ObjectMeta: metav1.ObjectMeta{Name: "flow-a", UID: "uid-flow-a"}}
	existing := &kubecloudscalerv1alpha3.K8s{ObjectMeta: metav1.ObjectMeta{Name: "child"}}
	client := fake.NewClientBuilder().WithScheme(scheme).WithObjects(existing).Build()
	logger := zerolog.Nop()
	svc := NewResourceCreatorService(client, scheme, &logger)
	desired := &kubecloudscalerv1alpha3.K8s{ObjectMeta: metav1.ObjectMeta{
		Name: "child", OwnerReferences: []metav1.OwnerReference{flowOwnerReference(flow)},
	}}

	err := svc.createOrUpdateResource(context.Background(), desired)
	require.Error(t, err)
	assert.True(t, apierrors.IsConflict(err))
	current := &kubecloudscalerv1alpha3.K8s{}
	require.NoError(t, client.Get(context.Background(), types.NamespacedName{Name: "child"}, current))
	assert.Empty(t, current.OwnerReferences)
}

func TestCreateOrUpdateRejectsForeignOwner(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, kubecloudscalerv1alpha3.AddToScheme(scheme))
	flow := &kubecloudscalerv1alpha3.Flow{ObjectMeta: metav1.ObjectMeta{Name: "flow-a", UID: "uid-flow-a"}}
	foreignOwner := flowOwnerReference(flow)
	foreignOwner.UID = "uid-other"
	existing := &kubecloudscalerv1alpha3.K8s{ObjectMeta: metav1.ObjectMeta{
		Name: "child", OwnerReferences: []metav1.OwnerReference{foreignOwner},
	}}
	client := fake.NewClientBuilder().WithScheme(scheme).WithObjects(existing).Build()
	logger := zerolog.Nop()
	svc := NewResourceCreatorService(client, scheme, &logger)
	desired := &kubecloudscalerv1alpha3.K8s{ObjectMeta: metav1.ObjectMeta{
		Name: "child", OwnerReferences: []metav1.OwnerReference{flowOwnerReference(flow)},
	}}

	err := svc.createOrUpdateResource(context.Background(), desired)
	require.Error(t, err)
	assert.True(t, apierrors.IsConflict(err))
	assert.Contains(t, err.Error(), "not controlled by flow")
}

func TestProcessFlowPropagatesOrphanCleanupError(t *testing.T) {
	expected := errors.New("cleanup failed")
	calls := 0
	creator := &testutil.MockResourceCreator{
		DeleteOrphanedChildrenFunc: func(context.Context, *kubecloudscalerv1alpha3.Flow) error {
			calls++
			return expected
		},
	}
	logger := zerolog.Nop()
	svc := NewFlowProcessorService(&testutil.MockFlowValidator{}, &testutil.MockResourceMapper{}, creator, &logger)

	err := svc.ProcessFlow(context.Background(), &kubecloudscalerv1alpha3.Flow{})
	require.ErrorIs(t, err, expected)
	assert.Equal(t, 1, calls)
}
