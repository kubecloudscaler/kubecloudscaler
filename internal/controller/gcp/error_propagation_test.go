package gcp

import (
	"context"
	"errors"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/kubecloudscaler/kubecloudscaler/internal/controller/gcp/service"
)

type errorHandler struct{ err error }

func (h *errorHandler) Execute(*service.ReconciliationContext) error { return h.err }
func (h *errorHandler) SetNext(service.Handler)                      {}

func TestReconcilePropagatesCancellation(t *testing.T) {
	logger := zerolog.Nop()
	reconciler := &ScalerReconciler{
		Logger: &logger,
		chain:  &errorHandler{err: service.NewRecoverableError(context.Canceled)},
	}

	_, err := reconciler.Reconcile(context.Background(), reconcile.Request{})
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, service.IsRecoverableError(err))
}

func TestReconcileReturnsUnexpectedError(t *testing.T) {
	expected := errors.New("boom")
	logger := zerolog.Nop()
	reconciler := &ScalerReconciler{Logger: &logger, chain: &errorHandler{err: expected}}

	_, err := reconciler.Reconcile(context.Background(), reconcile.Request{})
	require.ErrorIs(t, err, expected)
}
