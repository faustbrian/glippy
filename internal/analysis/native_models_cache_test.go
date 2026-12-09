package analysis

import (
	"testing"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/nilability/models"
)

func TestNativeCacheDigestsBindNilabilityModels(t *testing.T) {
	t.Parallel()

	want := cache.Digest(models.EmbeddedDigest())
	for name, facts := range
		map[string]*nativeEffectFacts{"without facts": nil, "with facts": {}} {
		digests := nativeEffectCacheDigests(facts)
		if digests["nilability-models-v1"] != want {
			t.Errorf(
				"%s: nilability-models-v1 = %x, want the embedded model digest",
				name,
				digests["nilability-models-v1"],
			)
		}
	}
}
