package rules

import "testing"

func TestVendorlessFullNameRemovesVendorDirectories(t *testing.T) {
	t.Parallel()

	for name, want := range
		map[string]string{
			"encoding/json.Marshal": "encoding/json.Marshal",
			"(*example.com/app/vendor/gopkg.in/yaml.v3.Encoder).Encode": "(*gopkg.in/yaml.v3.Encoder).Encode",
			"(example.com/app/vendor/example.org/codec.Value).Encode": "(example.org/codec.Value).Encode",
			"vendor/gopkg.in/yaml.v3.Marshal": "gopkg.in/yaml.v3.Marshal",
		} {
		if got := vendorlessFullName(name); got != want {
			t.Fatalf("vendorlessFullName(%q) = %q, want %q", name, got, want)
		}
	}
}
