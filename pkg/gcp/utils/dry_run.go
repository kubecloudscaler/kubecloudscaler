package utils

import "context"

type dryRunContextKey struct{}

// WithDryRun returns a context carrying the dry-run option.
func WithDryRun(ctx context.Context, enabled bool) context.Context {
	return context.WithValue(ctx, dryRunContextKey{}, enabled)
}

// DryRunFromContext reports whether dry-run was requested for this operation.
func DryRunFromContext(ctx context.Context) bool {
	enabled, _ := ctx.Value(dryRunContextKey{}).(bool)
	return enabled
}
