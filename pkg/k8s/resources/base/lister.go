package base

import (
	"context"

	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ItemFailure describes a resource item that could not be converted or processed.
type ItemFailure struct {
	Namespace string
	Name      string
	Err       error
}

// ResourceListerWithFailures optionally returns valid items and item-level failures.
type ResourceListerWithFailures interface {
	ListWithFailures(ctx context.Context, namespace string, opts metaV1.ListOptions) ([]ResourceItem, []ItemFailure, error)
}
