package analysis

import (
	"testing"

	"github.com/faustbrian/glippy/internal/cache"
)

// TestLayersMatchListingChecksOnlyFullLoads covers the guard on root
// reuse: a full load whose effect layers differ from the listing's neither
// reuses nor stores root results, while a partial load, whose layers
// include the unchanged roots by design, is not held to the listing.
func TestLayersMatchListingChecksOnlyFullLoads(t *testing.T) {
	t.Parallel()

	listed := cache.DigestOf([]byte("listed"))
	other := cache.DigestOf([]byte("other"))
	for _, test := range
		[]struct {
			name string
			partial bool
			facts *nativeEffectFacts
			want bool
		}{
			{
				name: "full load with the listed layers",
				facts: &nativeEffectFacts{layers: listed},
				want: true,
			},
			{
				name: "full load with other layers",
				facts: &nativeEffectFacts{layers: other},
				want: false,
			},
			{name: "full load without effect facts", want: true},
			{
				name: "partial load with other layers",
				partial: true,
				facts: &nativeEffectFacts{layers: other},
				want: true,
			},
		} {
		if got := layersMatchListing(test.partial, test.facts, listed); got != test.want {
			t.Errorf(
				"%s: layersMatchListing() = %t, want %t",
				test.name,
				got,
				test.want,
			)
		}
	}
}
