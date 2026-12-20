package ars

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

var runnerSetTestGVR = schema.GroupVersionResource{Group: "actions.github.com", Version: "v1alpha1", Resource: "autoscalingrunnersets"}

func runnerSetUnstructured(name string, minRunners interface{}) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "actions.github.com/v1alpha1",
		"kind":       "AutoscalingRunnerSet",
		"metadata":   map[string]interface{}{"name": name, "namespace": "test-ns"},
		"spec": map[string]interface{}{
			"minRunners": minRunners,
			"maxRunners": int64(5),
		},
	}}
}

func TestRunnerSetListerListWithFailures(t *testing.T) {
	scheme := runtime.NewScheme()
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		scheme,
		map[schema.GroupVersionResource]string{runnerSetTestGVR: "AutoscalingRunnerSetList"},
		runnerSetUnstructured("good", int64(1)),
		runnerSetUnstructured("bad", "not-a-number"),
	)
	lister := &runnerSetLister{client: client.Resource(runnerSetTestGVR)}

	items, failures, err := lister.ListWithFailures(context.Background(), "test-ns", metaV1.ListOptions{})
	require.NoError(t, err)
	assert.Len(t, items, 1)
	require.Len(t, failures, 1)
	assert.Equal(t, "bad", failures[0].Name)
}
