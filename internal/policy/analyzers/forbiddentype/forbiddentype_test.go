package forbiddentype_test

import (
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/analyzers/forbiddentype"
)

func TestAnalyzerReportsForbiddenTypesInMatchingPackages(t *testing.T) {
	t.Parallel()

	analyzer, err := forbiddentype.New(
		[]policy.ForbiddenTypePolicy{
			{
				Packages: []string{
					"example.com/app/{package}/model",
					"example.com/other/...",
				},
				Types: []string{"sync.Mutex", "sync.RWMutex"},
				Reason: " models are plain values ",
			},
			{
				Packages: []string{"example.com/app/*/model"},
				Types: []string{"sync.Mutex", "sync/atomic.Int64"},
				Reason: "counters belong to the service",
			},
			{
				Packages: []string{"example.com/app/shared/..."},
				Types: []string{"example.com/missing.Type"},
				Reason: "never used",
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(
		t,
		analysistest.TestData(),
		analyzer,
		"example.com/app/users/model",
		"example.com/app/users/service",
		"example.com/app/shared",
	)
}

func TestAnalyzerWithoutPolicyReportsNothing(t *testing.T) {
	t.Parallel()

	analyzer, err := forbiddentype.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(t, analysistest.TestData(), analyzer, "example.com/app/users/service")
}

func TestNewRejectsInvalidPolicy(t *testing.T) {
	t.Parallel()

	valid := policy.ForbiddenTypePolicy{
		Packages: []string{"example.com/a"},
		Types: []string{"sync.Mutex"},
		Reason: "reason",
	}
	tooMany := make([]string, 1025)
	for index := range tooMany {
		tooMany[index] = "example.com/a"
	}
	for _, test := range
		[]struct {
			name string
			mutate func(*policy.ForbiddenTypePolicy)
			want string
		}{
			{
				"no packages",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Packages = nil
				},
				"packages must list",
			},
			{
				"too many packages",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Packages = tooMany
				},
				"packages must list",
			},
			{
				"no types",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = nil
				},
				"types must list",
			},
			{
				"too many types",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = tooMany
				},
				"types must list",
			},
			{
				"blank reason",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Reason = " "
				},
				"reason is required",
			},
			{
				"bad pattern",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Packages = []string{"a/b*"}
				},
				`"a/b*": package pattern segments`,
			},
			{
				"no dot",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = []string{"Mutex"}
				},
				`type "Mutex" must be written`,
			},
			{
				"leading dot",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = []string{".Mutex"}
				},
				"must be written",
			},
			{
				"dot before slash",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = []string{"example.com/a"}
				},
				"must be written",
			},
			{
				"bad name",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = []string{"sync.1"}
				},
				"must be written",
			},
			{
				"unclean path",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = []string{"a//b.T"}
				},
				"must be written",
			},
			{
				"absolute path",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = []string{"/a.T"}
				},
				"must be written",
			},
			{
				"wildcard path",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = []string{"a/*/b.T"}
				},
				"must be written",
			},
			{
				"tree path",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = []string{"a/....T"}
				},
				"must be written",
			},
			{
				"unsafe pointer",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = []string{"unsafe.Pointer"}
				},
				`type "unsafe.Pointer" is not a named type; use security/no-unsafe`,
			},
			{
				"spaced path",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = []string{" sync.Mutex"}
				},
				"must be written",
			},
			{
				"backslash path",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = []string{`a\b.T`}
				},
				"must be written",
			},
			{
				"spaced name",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = []string{"sync.Mutex "}
				},
				"must be written",
			},
			{
				"duplicate",
				func(entry *policy.ForbiddenTypePolicy) {
					entry.Types = []string{"sync.Mutex", "sync.Mutex"}
				},
				`type "sync.Mutex" is listed twice`,
			},
		} {
		entry := valid
		test.mutate(&entry)
		_, err := forbiddentype.New([]policy.ForbiddenTypePolicy{valid, entry})
		if err == nil ||
			!strings.HasPrefix(err.Error(), "forbidden-types entry 1: ") ||
			!strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s: New() error = %v, want %q", test.name, err, test.want)
		}
	}
	entries := make([]policy.ForbiddenTypePolicy, 1025)
	if _, err := forbiddentype.New(entries);
		err == nil || err.Error() != "forbidden-types accepts at most 1024 entries" {
		t.Fatalf("New(1025 entries) error = %v", err)
	}
}

func TestRuleMetadataIsValid(t *testing.T) {
	t.Parallel()

	if err := forbiddentype.Rule.Validate(); err != nil {
		t.Fatal(err)
	}
}
