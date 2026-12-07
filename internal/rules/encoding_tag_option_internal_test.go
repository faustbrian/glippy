package rules

import "testing"

func TestEncodingJSONPackageSkipsOnlyTheEncoders(t *testing.T) {
	t.Parallel()

	for path, want := range
		map[string]bool{
			"encoding/json": true,
			"encoding/json_test": true,
			"encoding/json/v2": true,
			"encoding/json/v2_test": true,
			"example.com/json": false,
		} {
		if got := encodingJSONPackage(path); got != want {
			t.Fatalf("encodingJSONPackage(%q) = %t, want %t", path, got, want)
		}
	}
}
