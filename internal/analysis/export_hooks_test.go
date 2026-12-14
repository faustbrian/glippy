package analysis

import "context"

// WithAfterRunListing returns ctx with a hook that runs between a run's
// listing and its package load, on every attempt, a restart's included,
// and also when the run has no listing.
func WithAfterRunListing(ctx context.Context, hook func()) context.Context {
	return context.WithValue(ctx, afterRunListingKey{}, hook)
}

// SetSummaryWalkSteps makes every effect summary walk report its graph's
// block count and the steps it took to hook until restore is called.
func SetSummaryWalkSteps(hook func(blocks, steps int)) (restore func()) {
	previous := summaryWalkSteps
	summaryWalkSteps = hook
	return func() {
		summaryWalkSteps = previous
	}
}
