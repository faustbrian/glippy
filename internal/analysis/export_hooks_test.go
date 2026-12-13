package analysis

import "context"

// WithAfterRunListing returns ctx with a hook that runs between a run's
// listing and its package load, on every attempt, a restart's included,
// and also when the run has no listing.
func WithAfterRunListing(ctx context.Context, hook func()) context.Context {
	return context.WithValue(ctx, afterRunListingKey{}, hook)
}
