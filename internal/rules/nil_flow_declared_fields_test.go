package rules_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rules"
)

const declaredFieldsSource = `package app

import "example.com/app/dep"

type T struct {
	Next *T
	Name *string
	F int
}

func readNext(t *T) int {
	return t.Next.F /* nilable */
}

func readName(t *T) int {
	return len(*t.Name)
}

func clearName(t *T) {
	t.Name = nil /* non-nil */
}

func setName(t *T, name *string) {
	t.Name = name
}

func callSetName(t *T) {
	setName(t, nil) /* demanded */
}

func setFresh(t *T) {
	name := "x"
	t.Name = &name
}

func viaCall(get func() *T) int {
	return get().Next.F /* call */
}

func viaDependency(d *dep.D) int {
	return *d.Value /* dependency */
}

func setDependency(d *dep.D) {
	d.Set(nil) /* dependency demand */
}
`

const declaredFieldsTestSource = `package app

func readInTest(t *T) int {
	return t.Next.F /* test copy */
}
`

const declaredFieldsDependency = `package dep

type D struct {
	Value *int
	Name *string
}

func (d *D) Set(name *string) {
	d.Name = name
}
`

const declaredFieldsContract = `version = 1

[[fields]]
symbol = "example.com/app.T.Next"
state = "nilable"

[[fields]]
symbol = "example.com/app.T.Name"
state = "non-nil"

[[fields]]
symbol = "example.com/app/dep.D.Value"
state = "nilable"

[[fields]]
symbol = "example.com/app/dep.D.Name"
state = "non-nil"
`

// TestNilFlowDeclaredFields checks that project contracts declare struct
// fields nilable or non-nil (DEVELOP-7093): a read of a nilable field may
// be nil, also through a call result, in a test copy of the package and
// for a dependency's field; a value that may be nil stored into a non-nil
// field is reported; and a parameter stored there is demanded of callers,
// across packages too.
func TestNilFlowDeclaredFields(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	sources := map[string]string{
		"app.go": declaredFieldsSource,
		"app_test.go": declaredFieldsTestSource,
		"dep/dep.go": declaredFieldsDependency,
	}
	files := map[string]string{"go.mod": "module example.com/app\n\ngo 1.26.0\n"}
	for name, content := range sources {
		files[name] = content
	}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	contractSet, err := contracts.ParseFiles(
		[]contracts.File{{Path: "contracts.toml", Bytes: []byte(declaredFieldsContract)}},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(rules.NewNilFlowRule())
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{rules.PresetNursery, rules.PresetSuspicious},
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: true,
			Contracts: contractSet,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var reported []string
	for _, file := range result.Files {
		text := sources[strings.TrimPrefix(
			filepath.ToSlash(file.Path),
			filepath.ToSlash(root) + "/",
		)]
		for _, diagnostic := range file.Diagnostics {
			line := strings.Count(text[:diagnostic.Range.Start], "\n")
			reported = append(
				reported,
				strings.TrimSpace(strings.Split(text, "\n")[line]),
			)
		}
	}
	slices.Sort(reported)
	want := []string{
		"d.Set(nil) /* dependency demand */",
		"return *d.Value /* dependency */",
		"return get().Next.F /* call */",
		"return t.Next.F /* nilable */",
		"return t.Next.F /* test copy */",
		"setName(t, nil) /* demanded */",
		"t.Name = nil /* non-nil */",
	}
	if !slices.Equal(reported, want) {
		t.Fatalf("diagnostics on %q, want %q", reported, want)
	}
}
