package idempotentconsumer

import "testing"

func TestModulePackageMatchesRootsAtEveryMajorVersion(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			path string
			want bool
		}{
			{"example.com/m", true},
			{"example.com/m/v2", true},
			{"example.com/m/v10", true},
			{"example.com/m/v1", false},
			{"example.com/m/v0", false},
			{"example.com/m/v", false},
			{"example.com/m/v2x", false},
			{"example.com/m/sub", false},
			{"example.com/mx", false},
			{"example.org/m", false},
		} {
		if got := modulePackage(test.path, "example.com/m"); got != test.want {
			t.Fatalf("modulePackage(%q) = %v, want %v", test.path, got, test.want)
		}
	}
}
