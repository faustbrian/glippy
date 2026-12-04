package policy_test

import (
	"bytes"
	"testing"

	"github.com/faustbrian/glippy/internal/policy"
)

func TestPolicyValidateMirrorsGoAnalysisDocumentChecks(t *testing.T) {
	t.Parallel()

	valid := policy.Policy{
		Packages: []policy.PackagePolicy{
			{Pattern: "example.com/a/...", Layer: "domain"},
			{Pattern: "example.com/b/...", Context: "orders"},
			{Pattern: "example.com/c/...", DenyImports: []string{"example.com/d"}},
			{Pattern: "example.com/e", BlockingFunctions: []string{"Load"}},
			{
				Pattern: "example.com/f/...",
				DenyImports: []string{"example.com/g/..."},
				AllowImports: []string{"example.com/g/approved"},
			},
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}

	tests := []struct {
		name string
		policy policy.Policy
		want string
	}{
		{
			name: "adapter roots",
			policy: policy.Policy{AdapterRoots: []string{}},
			want: "adapter-roots are unsupported without a typed backend client policy; use backend-clients",
		},
		{
			name: "allow without deny",
			policy: policy.Policy{
				Packages: []policy.PackagePolicy{
					{
						Pattern: "example.com/a",
						Layer: "domain",
						AllowImports: []string{"example.com/b"},
					},
				},
			},
			want: `package policy "example.com/a" allows imports without a deny policy`,
		},
		{
			name: "nothing enforceable",
			policy: policy.Policy{
				Packages: []policy.PackagePolicy{{Pattern: "example.com/a"}},
			},
			want: `package policy "example.com/a" has no enforceable policy`,
		},
		{
			name: "promotion without a semantic version",
			policy: policy.Policy{
				Promotions: map[string]policy.Promotion{
					"lifecycle/no-init": {Version: "v1", Evidence: "corpus"},
				},
			},
			want: `promotion for "lifecycle/no-init" requires a semantic version`,
		},
		{
			name: "promotion with blank evidence",
			policy: policy.Policy{
				Promotions: map[string]policy.Promotion{
					"lifecycle/no-init": {Version: "1.0.0", Evidence: " \t"},
				},
			},
			want: `promotion for "lifecycle/no-init" requires non-empty evidence`,
		},
	}
	for _, test := range tests {
		test := test
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				err := test.policy.Validate()
				if err == nil || err.Error() != test.want {
					t.Fatalf("Validate() = %v, want %q", err, test.want)
				}
			},
		)
	}
}

func TestPolicyIdentityIgnoresNothingConfigured(t *testing.T) {
	t.Parallel()

	if !(policy.Policy{}).IsZero() {
		t.Fatal("zero Policy is not IsZero")
	}
	three := 3
	configured := policy.Policy{
		SensitiveSinks: []policy.SensitiveSinkPolicy{
			{Package: "log/slog", Symbol: "Logger.Log", VariadicFrom: &three},
		},
	}
	if configured.IsZero() {
		t.Fatal("configured Policy is IsZero")
	}
	reordered := policy.Policy{Entrypoints: []string{"b", "a"}}
	ordered := policy.Policy{Entrypoints: []string{"a", "b"}}
	if bytes.Equal(reordered.CanonicalBytes(), ordered.CanonicalBytes()) {
		t.Fatal("CanonicalBytes() ignored list order")
	}
	if !bytes.Equal(configured.CanonicalBytes(), configured.CanonicalBytes()) {
		t.Fatal("CanonicalBytes() is not deterministic")
	}
	want := `{"sensitive_sinks":[{"package":"log/slog","symbol":"Logger.Log","variadic_from":3}]}`
	if got := string(configured.CanonicalBytes()); got != want {
		t.Fatalf("CanonicalBytes() = %s, want %s", got, want)
	}
}

func TestPolicyIsZeroTreatsEmptyListsAsUnconfigured(t *testing.T) {
	t.Parallel()

	empty := policy.Policy{Entrypoints: []string{}, Layers: []policy.DirectionPolicy{}}
	if !empty.IsZero() {
		t.Fatal("a policy of empty lists is not IsZero")
	}
}

func TestPolicyCloneIsIndependent(t *testing.T) {
	t.Parallel()

	variadic := 1
	original := policy.Policy{
		Entrypoints: []string{"example.com/cmd"},
		SensitiveSinks: []policy.SensitiveSinkPolicy{
			{
				Package: "fmt",
				Symbol: "Sprintf",
				Arguments: []int{0},
				VariadicFrom: &variadic,
			},
		},
		AdapterRoots: []string{"example.com/adapter"},
		Promotions: map[string]policy.Promotion{
			"lifecycle/no-init": {Version: "1.0.0", Evidence: "reviewed"},
		},
	}
	clone := original.Clone()
	if !bytes.Equal(clone.CanonicalBytes(), original.CanonicalBytes()) ||
		len(clone.AdapterRoots) != 1 {
		t.Fatalf("Clone() = %#v", clone)
	}
	clone.Entrypoints[0] = "changed"
	clone.SensitiveSinks[0].Arguments[0] = 9
	*clone.SensitiveSinks[0].VariadicFrom = 9
	clone.AdapterRoots[0] = "changed"
	clone.Promotions["lifecycle/no-init"] = policy.Promotion{
		Version: "2.0.0",
		Evidence: "changed",
	}
	if original.Entrypoints[0] != "example.com/cmd" ||
		original.SensitiveSinks[0].Arguments[0] != 0 ||
		variadic != 1 ||
		original.AdapterRoots[0] != "example.com/adapter" ||
		original.Promotions["lifecycle/no-init"].Version != "1.0.0" {
		t.Fatalf("Clone() shares state with the original: %#v", original)
	}
	if (policy.Policy{}).Clone().AdapterRoots != nil {
		t.Fatal("Clone() invented adapter roots")
	}
}
