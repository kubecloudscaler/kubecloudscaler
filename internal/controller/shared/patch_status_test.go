package shared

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
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	kubecloudscalerv1alpha3 "github.com/kubecloudscaler/kubecloudscaler/api/v1alpha3"
)

func newK8sScaler() *kubecloudscalerv1alpha3.K8s {
	return &kubecloudscalerv1alpha3.K8s{
		ObjectMeta: metav1.ObjectMeta{Name: "scaler", Generation: 2},
	}
}

func newPatchTestClient(t *testing.T, funcs interceptor.Funcs, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, kubecloudscalerv1alpha3.AddToScheme(scheme))
	return fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(objs...).
		WithStatusSubresource(objs...).
		WithInterceptorFuncs(funcs).
		Build()
}

func newK8s() *kubecloudscalerv1alpha3.K8s { return &kubecloudscalerv1alpha3.K8s{} }

func TestPatchScalerStatus(t *testing.T) {
	t.Parallel()

	key := client.ObjectKey{Name: "scaler"}

	t.Run("patches the mutated status", func(t *testing.T) {
		t.Parallel()
		c := newPatchTestClient(t, interceptor.Funcs{}, newK8sScaler())

		err := PatchScalerStatus(context.Background(), c, key, newK8s, 2, func(status *common.ScalerStatus) {
			status.Comments = ptr.To("done")
		})
		require.NoError(t, err)

		got := newK8s()
		require.NoError(t, c.Get(context.Background(), key, got))
		assert.Equal(t, "done", ptr.Deref(got.Status.Comments, ""))
	})

	t.Run("skips the patch when the status is unchanged", func(t *testing.T) {
		t.Parallel()
		patches := 0
		c := newPatchTestClient(t, interceptor.Funcs{
			SubResourcePatch: func(ctx context.Context, cl client.Client, sub string, obj client.Object,
				patch client.Patch, opts ...client.SubResourcePatchOption) error {
				patches++
				return cl.SubResource(sub).Patch(ctx, obj, patch, opts...)
			},
		}, newK8sScaler())

		require.NoError(t, PatchScalerStatus(context.Background(), c, key, newK8s, 2, func(*common.ScalerStatus) {}))
		assert.Zero(t, patches)
	})

	t.Run("abandons the write when the stored generation is newer", func(t *testing.T) {
		t.Parallel()
		c := newPatchTestClient(t, interceptor.Funcs{}, newK8sScaler())

		err := PatchScalerStatus(context.Background(), c, key, newK8s, 1, func(status *common.ScalerStatus) {
			status.Comments = ptr.To("stale")
		})
		require.ErrorIs(t, err, ErrStaleGeneration)
	})

	t.Run("returns NotFound unchanged", func(t *testing.T) {
		t.Parallel()
		c := newPatchTestClient(t, interceptor.Funcs{})

		err := PatchScalerStatus(context.Background(), c, key, newK8s, 2, func(*common.ScalerStatus) {})
		assert.True(t, apierrors.IsNotFound(err))
	})
}

func TestSkipStaleGeneration(t *testing.T) {
	t.Parallel()

	logger := zerolog.Nop()
	assert.True(t, SkipStaleGeneration(&logger, NewStaleGenerationError(1, 2)))
	assert.False(t, SkipStaleGeneration(&logger, errors.New("other")))
	assert.False(t, SkipStaleGeneration(&logger, nil))
}
