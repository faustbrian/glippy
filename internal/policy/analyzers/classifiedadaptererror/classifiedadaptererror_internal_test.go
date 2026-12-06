package classifiedadaptererror

import "testing"

func TestOutcomePackageMatchesEveryMajorVersion(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			path string
			want bool
		}{
			{"github.com/faustbrian/go-retry/outcome", true},
			{"github.com/faustbrian/go-retry/v3/outcome", true},
			{"github.com/faustbrian/go-retry/v12/outcome", true},
			{"github.com/faustbrian/go-retry/v1/outcome", false},
			{"github.com/faustbrian/go-retry/v0/outcome", false},
			{"github.com/faustbrian/go-retry/v03/outcome", false},
			{"github.com/faustbrian/go-retry/v/outcome", false},
			{"github.com/faustbrian/go-retry/v3x/outcome", false},
			{"github.com/faustbrian/go-retry/v3", false},
			{"github.com/faustbrian/go-retry/v3/outcome/x", false},
			{"github.com/faustbrian/go-retryx/outcome", false},
			{"github.com/faustbrian/go-retry", false},
		} {
		if got := outcomePackage(test.path); got != test.want {
			t.Errorf("outcomePackage(%q) = %v, want %v", test.path, got, test.want)
		}
	}
}

func TestFormatVerbs(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			format string
			want string
			ok bool
		}{
			{"plain", "", true},
			{"%w", "w", true},
			{"%d%%: %-5.2v %w", "dvw", true},
			{"trailing %", "", true},
			{"%[1]w", "", false},
			{"%*d", "", false},
		} {
		verbs, ok := formatVerbs(test.format)
		if string(verbs) != test.want || ok != test.ok {
			t.Errorf("formatVerbs(%q) = %q, %v", test.format, verbs, ok)
		}
	}
}
