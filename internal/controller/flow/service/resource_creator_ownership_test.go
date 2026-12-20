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
		Name:            "flow-a-shared-gcp",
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
	assert.NoError(t, client.Get(context.Background(), types.NamespacedName{Name: "flow-a-shared-gcp"}, &kubecloudscalerv1alpha3.Gcp{}))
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
