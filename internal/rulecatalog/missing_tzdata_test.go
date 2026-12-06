package rulecatalog_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/source"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestMissingTZDataReportsProgramsThatLoadZonesWithoutTheDatabase(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"lib/lib.go": `package lib

import "time"

func Helsinki() *time.Location {
	location, err := time.LoadLocation("Europe/Helsinki")
	if err != nil {
		return time.UTC
	}
	return location
}

func Unused() { _, _ = time.LoadLocation("Europe/Oslo") }

func Fixed() []*time.Location {
	utc, _ := time.LoadLocation("UTC")
	local, _ := (time.LoadLocation)("Local")
	empty, _ := time.LoadLocation("")
	return []*time.Location{utc, local, empty}
}

func Loader() func(string) (*time.Location, error) {
	return time.LoadLocation
}

// Lazy has a signature no reached code calls dynamically, so rapid type
// analysis does not count it as reached.
var Lazy = func(name string, retries int, verbose bool) { _, _ = time.LoadLocation(name) }
`,
		"zones/zones.go": `package zones

import "time"

var Stockholm, _ = time.LoadLocation("Europe/Stockholm")
`,
		"embedded/embedded.go": `package embedded

import _ "time/tzdata"
`,
		"cmd/reached/main.go": `package main

import (
	"fmt"

	"example.com/annotated/lib"
)

func main() { fmt.Println(lib.Helsinki()) } //@ diag
`,
		"cmd/embedded/main.go": `package main

import (
	"fmt"
	_ "time/tzdata"

	"example.com/annotated/lib"
)

func main() { fmt.Println(lib.Helsinki()) }
`,
		"cmd/transitive/main.go": `package main

import (
	"fmt"

	_ "example.com/annotated/embedded"
	"example.com/annotated/lib"
)

func main() { fmt.Println(lib.Helsinki()) }
`,
		"cmd/fixed/main.go": `package main

import "example.com/annotated/lib"

func main() { _ = lib.Fixed() }
`,
		"cmd/initializer/main.go": `package main

import (
	"fmt"

	_ "example.com/annotated/zones"
)

func main() { fmt.Println("ready") } //@ diag package initializer
`,
		"cmd/value/main.go": `package main

import "example.com/annotated/lib"

func main() { _, _ = lib.Loader()("Europe/Tallinn") } //@ diag function value
`,
		"cmd/closure/main.go": `package main

import "example.com/annotated/lib"

func main() { _ = lib.Lazy } // the closure is never called
`,
		"cmd/local/main.go": `package main

import "time"

func main() { //@ diag
	_, _ = time.LoadLocation("Europe/Vilnius")
}
`,
		"values/values.go": `package values

import "time"

// Load passes time.LoadLocation as a value without calling it.
var Load = time.LoadLocation
`,
		"cmd/unusedvalue/main.go": `package main

import (
	"example.com/annotated/lib"
	"example.com/annotated/values"
)

func main() { _, _ = lib.Loader(), values.Load } // never called, and no reflection
`,
		"cmd/outer/main.go": `package main

import "time"

func main() {
	_ = func() { _, _ = time.LoadLocation("Europe/Warsaw") } // the closure is never called
}
`,
		"cmd/plain/main.go": `package main

func main() {}
`,
		"cmd/alias/main.go": `package main

import "time"

func main() { //@ diag local alias
	load := time.LoadLocation
	_, _ = load("Europe/Helsinki")
}
`,
		"cmd/aliasvar/main.go": `package main

import "time"

func main() { //@ diag local var alias
	var load = time.LoadLocation
	_, _ = load("Europe/Riga")
}
`,
		"cmd/deferred/main.go": `package main

import (
	"time"

	"example.com/annotated/lib"
	"example.com/annotated/values"
)

// The direct calls below are exempt; values.Load is never called, so no
// call reaches time.LoadLocation as a value.
func main() {
	_, _ = lib.Fixed(), values.Load
	defer time.LoadLocation("UTC")
	go time.LoadLocation("Local")
}
`,
		"cmd/nomain/nomain.go": `package main

import "example.com/annotated/zones"

var _ = zones.Stockholm
`,
	}
	got, want, messages := runAnnotatedRule(t, "missing-tzdata", files)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("missing-tzdata lines = %v, want %v (%v)", got, want, messages)
	}
	for key, message := range
		map[string]string{
			"cmd/reached/main.go:9": "this program reaches time.LoadLocation at example.com/annotated/lib/lib.go:6 without embedding time/tzdata, so it fails where the host has no zoneinfo database | main",
			"cmd/initializer/main.go:9": "this program reaches time.LoadLocation at example.com/annotated/zones/zones.go:5 without embedding time/tzdata, so it fails where the host has no zoneinfo database | main",
		} {
		if messages[key] != message {
			t.Fatalf("missing-tzdata %s = %q, want %q", key, messages[key], message)
		}
	}
}

func TestMissingTZDataSkipsProgramsWithTypeErrors(t *testing.T) {
	t.Parallel()

	got, _, messages := runIllTypedAnnotatedRule(
		t,
		"missing-tzdata",
		map[string]string{
			"broken/broken.go": "package broken\n\nvar Value int = \"text\"\n",
			"cmd/app/main.go": "package main\n\nimport (\n\t\"time\"\n\n\t_ \"example.com/annotated/broken\"\n)\n\nfunc main() { _, _ = time.LoadLocation(\"Europe/Helsinki\") }\n",
		},
	)
	if len(got) != 0 {
		t.Fatalf("missing-tzdata with type errors = %v (%v)", got, messages)
	}
}

func TestMissingTZDataIgnoresTestFilesAndTestPackages(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/tests\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "cmd", "app", "main.go"),
		"package main\n\nfunc main() {}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "cmd", "app", "main_test.go"),
		"package main\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestZone(t *testing.T) { _, _ = time.LoadLocation(\"Europe/Helsinki\") }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		t.Context(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{"missing-tzdata": rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 {
		t.Fatalf("missing-tzdata test load = %#v", result.LoadDiagnostics)
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("missing-tzdata with tests = %#v", file)
		}
	}
}

func TestMissingTZDataSeesTheTimetzdataBuildTag(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/tags\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "main.go"),
		"package main\n\nimport \"time\"\n\nfunc main() { _, _ = time.LoadLocation(\"Europe/Helsinki\") }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			tags []string
			want int
		}{{tags: nil, want: 1}, {tags: []string{"timetzdata"}, want: 0}} {
		result, err := analysis.RunPackages(
			t.Context(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"missing-tzdata": rules.SeverityWarn,
				},
				SourceGoVersion: "go1.25",
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				BuildTags: test.tags,
				ModuleMode: analysis.ModuleReadonly,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		got := 0
		for _, file := range result.Files {
			got += len(file.Diagnostics)
		}
		if got != test.want {
			t.Fatalf(
				"missing-tzdata with tags %v = %d findings, want %d",
				test.tags,
				got,
				test.want,
			)
		}
	}
}

func TestMissingTZDataGuardsItsProgramView(t *testing.T) {
	t.Parallel()

	const input = "package main\n\nfunc main() {}\n"
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "main.go", input, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
	}
	package_, err := (&types.Config{
		Importer: importer.Default(),
	}).Check("example.com/app", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("main.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.NewPackageContext(
		fileSet,
		"example.com/app",
		package_,
		info,
		nil,
		false,
		[]rules.PackageFile{rules.NewPackageFile(file, syntax, fileSet, true)},
		nil,
		rules.OptionSet{},
		rules.PackageTests{},
	)
	rule := rules.NewMissingTZDataRule().(rules.PackageRule)
	// Without a program view the rule cannot judge the program.
	if findings, err := rule.RunPackage(ctx); err == nil || findings != nil {
		t.Fatalf("RunPackage without program = %v, %v", findings, err)
	}
	self := rules.NewPackageDependency(
		fileSet,
		"example.com/app",
		package_,
		info,
		nil,
		false,
		nil,
	)
	broken := rules.NewPackageDependency(
		fileSet,
		"example.com/broken",
		types.NewPackage("example.com/broken", "broken"),
		&types.Info{},
		nil,
		true,
		nil,
	)
	findings, err := rule.RunPackage(
		ctx.WithProgram([]rules.PackageDependency{self, broken}, rules.NewProgramValues()),
	)
	if err != nil || len(findings) != 0 {
		t.Fatalf("RunPackage with an ill-typed program = %v, %v", findings, err)
	}
	other := rules.NewPackageDependency(
		token.NewFileSet(),
		"example.com/other",
		types.NewPackage("example.com/other", "other"),
		&types.Info{},
		nil,
		false,
		nil,
	)
	findings, err = rule.RunPackage(
		ctx.WithProgram([]rules.PackageDependency{self, other}, rules.NewProgramValues()),
	)
	if err == nil || findings != nil || !strings.Contains(err.Error(), "one file set") {
		t.Fatalf("RunPackage with two file sets = %v, %v", findings, err)
	}
	missing := rules.NewPackageDependency(
		fileSet,
		"example.com/missing",
		nil,
		nil,
		nil,
		false,
		nil,
	)
	findings, err = rule.RunPackage(
		ctx.WithProgram([]rules.PackageDependency{self, missing}, rules.NewProgramValues()),
	)
	if err == nil ||
		findings != nil ||
		!strings.Contains(err.Error(), "missing type information") {
		t.Fatalf("RunPackage with a view missing types = %v, %v", findings, err)
	}
}

func TestMissingTZDataMetadataAndContracts(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("missing-tzdata")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		metadata.Requirement != rules.RequireTypes ||
		!metadata.RequiresDependencySyntax ||
		len(metadata.NodeInterests) != 0 ||
		metadata.RunOnGenerated ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("missing-tzdata metadata = %#v, found = %v", metadata, found)
	}
	rule := rules.NewMissingTZDataRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %v, %v", findings, err)
	}
}
