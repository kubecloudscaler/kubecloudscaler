package clickhouse

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/util/retry"

	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/resources/base"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
)

const conflictAttempts = 3

var conflictBackoff = wait.Backoff{Steps: conflictAttempts, Duration: 10 * time.Millisecond, Factor: 1.0, Jitter: 0.1}

// stopItem wraps an Altinity installation; read is the object as the getter returned it, nil for listed items.
type stopItem struct {
	obj  *unstructured.Unstructured
	read *unstructured.Unstructured
}

func (s *stopItem) GetName() string {
	return s.obj.GetName()
}

func (s *stopItem) GetNamespace() string {
	return s.obj.GetNamespace()
}

func (s *stopItem) GetAnnotations() map[string]string {
	return s.obj.GetAnnotations()
}

func (s *stopItem) SetAnnotations(annotations map[string]string) {
	s.obj.SetAnnotations(annotations)
}

func (s *stopItem) Stop() (any, bool) {
	return stopOf(s.obj)
}

// SetStop ignores the error raised when spec is not an object: both CRDs require spec to be one.
func (s *stopItem) SetStop(value any) {
	_ = unstructured.SetNestedField(s.obj.Object, value, "spec", "stop")
}

func (s *stopItem) RemoveStop() {
	unstructured.RemoveNestedField(s.obj.Object, "spec", "stop")
}

func stopOf(obj *unstructured.Unstructured) (any, bool) {
	value, found, err := unstructured.NestedFieldNoCopy(obj.Object, "spec", "stop")
	if err != nil {
		return nil, false
	}
	return value, found
}

type stopLister struct {
	client dynamic.NamespaceableResourceInterface
}

func (l *stopLister) List(ctx context.Context, namespace string, opts metaV1.ListOptions) ([]base.ResourceItem, error) {
	list, err := l.client.Namespace(namespace).List(ctx, opts)
	if err != nil {
		return nil, err
	}

	items := make([]base.ResourceItem, 0, len(list.Items))
	for i := range list.Items {
		items = append(items, &stopItem{obj: &list.Items[i]})
	}

	return items, nil
}

type stopGetter struct {
	client dynamic.NamespaceableResourceInterface
}

func (g *stopGetter) Get(ctx context.Context, namespace, name string, opts metaV1.GetOptions) (base.ResourceItem, error) {
	obj, err := g.client.Namespace(namespace).Get(ctx, name, opts)
	if err != nil {
		return nil, err
	}

	return &stopItem{obj: obj, read: obj.DeepCopy()}, nil
}

type stopUpdater struct {
	client dynamic.NamespaceableResourceInterface
}

func (u *stopUpdater) Update(
	ctx context.Context,
	namespace string,
	resource base.ResourceItem,
	opts metaV1.UpdateOptions,
) (base.ResourceItem, error) {
	item, ok := resource.(*stopItem)
	if !ok {
		return nil, base.NewTypeAssertionError("*stopItem", resource)
	}

	patch, err := buildStopPatch(item.read, item.obj)
	if err != nil || patch == nil {
		return item, err
	}

	client := u.client.Namespace(namespace)
	name := item.GetName()
	var (
		updated  *unstructured.Unstructured
		patchErr error
		drifted  bool
	)
	err = retry.OnError(conflictBackoff, func(err error) bool { return !drifted && apierrors.IsConflict(err) }, func() error {
		if patchErr != nil {
			fresh, err := client.Get(ctx, name, metaV1.GetOptions{})
			if err != nil {
				return fmt.Errorf("error re-reading %s/%s after a conflict: %w", namespace, name, err)
			}
			if !sameStopState(item.read, fresh) {
				drifted = true
				return patchErr
			}
			if patch, err = stopPatch(item.read, item.obj, fresh.GetResourceVersion()); err != nil {
				return err
			}
		}
		updated, patchErr = client.Patch(ctx, name, types.MergePatchType, patch, metaV1.PatchOptions{FieldManager: opts.FieldManager})
		return patchErr
	})
	if err != nil {
		return nil, fmt.Errorf("error patching %s/%s: %w", namespace, name, err)
	}

	return &stopItem{obj: updated}, nil
}

func sameStopState(read, fresh *unstructured.Unstructured) bool {
	readStop, readFound := stopOf(read)
	freshStop, freshFound := stopOf(fresh)
	if readFound != freshFound || !equality.Semantic.DeepEqual(readStop, freshStop) {
		return false
	}
	return maps.Equal(scalerAnnotations(read.GetAnnotations()), scalerAnnotations(fresh.GetAnnotations()))
}

func scalerAnnotations(annotations map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range annotations {
		if strings.HasPrefix(k, utils.AnnotationsPrefix+"/") {
			out[k] = v
		}
	}
	return out
}

// buildStopPatch returns the merge patch from read to cur, or nil when spec.stop and the annotations are unchanged.
func buildStopPatch(read, cur *unstructured.Unstructured) ([]byte, error) {
	return stopPatch(read, cur, read.GetResourceVersion())
}

func stopPatch(read, cur *unstructured.Unstructured, resourceVersion string) ([]byte, error) {
	annotations := changedAnnotations(read.GetAnnotations(), cur.GetAnnotations())
	readStop, readFound := stopOf(read)
	curStop, curFound := stopOf(cur)
	stopChanged := readFound != curFound || !equality.Semantic.DeepEqual(readStop, curStop)
	if len(annotations) == 0 && !stopChanged {
		return nil, nil
	}

	metadata := map[string]any{"resourceVersion": resourceVersion}
	if len(annotations) > 0 {
		metadata["annotations"] = annotations
	}
	patch := map[string]any{"metadata": metadata}
	if stopChanged {
		patch["spec"] = map[string]any{"stop": curStop}
	}

	out, err := json.Marshal(patch)
	if err != nil {
		return nil, fmt.Errorf("error encoding spec.stop patch: %w", err)
	}
	return out, nil
}

func changedAnnotations(read, cur map[string]string) map[string]any {
	out := map[string]any{}
	for k, v := range cur {
		if old, ok := read[k]; !ok || old != v {
			out[k] = v
		}
	}
	for k := range read {
		if _, ok := cur[k]; !ok {
			out[k] = nil
		}
	}
	return out
}
