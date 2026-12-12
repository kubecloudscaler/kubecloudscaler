package utils

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWaitForZoneOperation_NilGuards(t *testing.T) {
	t.Parallel()

	t.Run("nil clients", func(t *testing.T) {
		t.Parallel()
		err := WaitForZoneOperation(t.Context(), nil, "proj", "op-1", "europe-west1-b")
		require.Error(t, err)
		require.Contains(t, err.Error(), "clients cannot be nil")
	})

	t.Run("nil ZoneOperations client", func(t *testing.T) {
		t.Parallel()
		err := WaitForZoneOperation(t.Context(), &ClientSet{}, "proj", "op-1", "europe-west1-b")
		require.Error(t, err)
		require.Contains(t, err.Error(), "ZoneOperations client cannot be nil")
	})
}
