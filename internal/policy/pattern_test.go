package policy_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/policy"
)

func TestPackagePatternMatchesStructuralPatterns(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			pattern string
			path string
			captured string
			matched bool
		}{
			{"example.com/app", "example.com/app", "", true},
			{"example.com/app", "example.com/app/users", "", false},
			{"example.com/app", "example.com", "", false},
			{"example.com/app/...", "example.com/app", "", true},
			{"example.com/app/...", "example.com/app/users/model", "", true},
			{"example.com/app/...", "example.com/application", "", false},
			{"example.com/*/model", "example.com/users/model", "", true},
			{"example.com/*/model", "example.com/users/storage", "", false},
			{"example.com/*/model", "example.com/a/b/model", "", false},
			{"example.com/{package}/model", "example.com/users/model", "users", true},
			{"example.com/{package}/...", "example.com/users/model/v2", "users", true},
			{"example.com/{package}", "example.com", "", false},
		} {
		parsed, err := policy.ParsePackagePattern(test.pattern)
		if err != nil {
			t.Fatalf("ParsePackagePattern(%q) = %v", test.pattern, err)
		}
		captured, matched := parsed.Match(test.path)
		if captured != test.captured || matched != test.matched {
			t.Fatalf(
				"%q.Match(%q) = %q, %v; want %q, %v",
				test.pattern,
				test.path,
				captured,
				matched,
				test.captured,
				test.matched,
			)
		}
		if parsed.String() != test.pattern {
			t.Fatalf("String() = %q, want %q", parsed.String(), test.pattern)
		}
	}
	captures, _ := policy.ParsePackagePattern("example.com/{package}/model")
	plain, _ := policy.ParsePackagePattern("example.com/*/model")
	tree, _ := policy.ParsePackagePattern("example.com/app/...")
	if !tree.Tree() || plain.Tree() {
		t.Fatalf("Tree() = %v, %v", tree.Tree(), plain.Tree())
	}
	if !captures.Captures() || plain.Captures() {
		t.Fatalf("Captures() = %v, %v", captures.Captures(), plain.Captures())
	}
}

func TestParsePackagePatternRejectsInvalidPatterns(t *testing.T) {
	t.Parallel()

	for pattern, want := range
		map[string]string{
			"": "package pattern must be a clean import path",
			"/example.com": "package pattern must be a clean import path",
			"example.com/": "package pattern must be a clean import path",
			"example.com//a": "package pattern must be a clean import path",
			"example.com/../a": "package pattern must be a clean import path",
			"./a": "package pattern must be a clean import path",
			" example.com/a": "package pattern must be a clean import path",
			"example.com/a\tb": "package pattern must be a clean import path",
			`example.com\a`: "package pattern must be a clean import path",
			"..": "package pattern segments must be literal, *, or {package}, with /... only at the end",
			"...": "package pattern segments must be literal, *, or {package}, with /... only at the end",
			"example.com/.../a": "package pattern segments must be literal, *, or {package}, with /... only at the end",
			"example.com/a*": "package pattern segments must be literal, *, or {package}, with /... only at the end",
			"example.com/{name}": "package pattern segments must be literal, *, or {package}, with /... only at the end",
			"example.com/{package}/{package}": "package pattern may name {package} at most once",
		} {
		if _, err := policy.ParsePackagePattern(pattern);
			err == nil || err.Error() != want {
			t.Fatalf("ParsePackagePattern(%q) = %v, want %q", pattern, err, want)
		}
	}
}
