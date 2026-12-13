package analysis

import "context"

// WithAfterRunListing returns ctx with a hook that runs between a run's
// listing and its package load.
func WithAfterRunListing(ctx context.Context, hook func()) context.Context {
	return context.WithValue(ctx, afterRunListingKey{}, hook)
}
