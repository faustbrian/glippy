package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const aferoFixtureModule = "module example.com/aferotest\n\ngo 1.25.0\n\nrequire github.com/spf13/afero v1.0.0\n\nreplace github.com/spf13/afero => ./afero\n"

const aferoFixturePackage = `package afero

type Fs interface{ Name() string }

type osFs struct{}

func (osFs) Name() string { return "os" }

func NewOsFs() Fs { return osFs{} }

func NewMemMapFs() Fs { return osFs{} }
`

func TestOSFilesystemInTestReportsTheRealFileSystem(t *testing.T) {
	t.Parallel()

	findings := runToolingFixture(
		t,
		"os-filesystem-in-test",
		map[string]string{
			"go.mod": aferoFixtureModule,
			"afero/go.mod": "module github.com/spf13/afero\n\ngo 1.25.0\n",
			"afero/afero.go": aferoFixturePackage,
			"sample/sample.go": `package sample

import "github.com/spf13/afero"

func Default() afero.Fs { return afero.NewOsFs() }
`,
			"sample/sample_test.go": `package sample

import (
	"testing"

	"github.com/spf13/afero"
)

func TestFiles(t *testing.T) {
	disk := afero.NewOsFs() //@ diag
	memory := afero.NewMemMapFs()
	_, _ = disk, memory
	newFs := afero.NewOsFs
	_ = newFs
}
`,
		},
	)
	requireToolingFinding(
		t,
		findings,
		"sample/sample_test.go:10",
		"afero.NewOsFs in a test reads and writes the real file system; afero.NewMemMapFs keeps the test isolated",
		"afero.NewOsFs()",
	)
}

func TestOSFilesystemInTestRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewOSFilesystemInTestRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("os-filesystem-in-test accepted a missing context")
	}
}
